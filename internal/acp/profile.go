// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"errors"
	"fmt"
)

// Config is a base station's configuration: its stored profile, which holds
// the settings as AirPort Utility last saved them, and live properties, which
// hold runtime state such as leased addresses and the channels automatic
// selection picked.
//
// The profile is the Prof property, a dictionary with a "restoreProfile"
// and, on some base stations, "profiles" and "currentProfile". Its settings
// are keyed by property name, and its radios are its "WiFi" dictionary's
// "radios" list, in the order of the live WiFi property's.
type Config struct {
	prof    *Dict
	targets []*Dict // every stored profile, the current one first
	Live    Properties
}

// ReadConfig reads the profile, the live WiFi property, and the live
// properties names, in one session. A live property the base station doesn't
// have is left out of Live.
func (cl *Client) ReadConfig(ctx context.Context, names ...string) (*Config, error) {
	s, err := cl.Open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	values, failures, err := s.ReadProperties(ctx, append([]string{"Prof", "WiFi"}, names...)...)
	if err != nil {
		return nil, err
	}
	if err := failures["Prof"]; err != nil {
		return nil, fmt.Errorf("acp: reading the profile: %w", err)
	}
	return NewConfig(values)
}

// NewConfig makes a Config from properties already read, which must hold the
// profile ("Prof") and may hold the live WiFi property and others.
func NewConfig(values Properties) (*Config, error) {
	prof, err := values.Dict("Prof")
	if err != nil {
		return nil, err
	}
	c := &Config{prof: prof, Live: values}
	// The current profile first, as AirPort Utility reads it, then the rest,
	// which a write updates too, as airport-utility's
	// add_profile_backed_dirty_settings does.
	if list, ok := prof.Get("profiles"); ok {
		if profiles, ok := list.([]any); ok {
			current := 0
			if v, ok := prof.Get("currentProfile"); ok {
				if n, ok := v.(Int); ok {
					current = int(n.Value) //nolint:gosec // an index
				}
			}
			for i, p := range profiles {
				if d, ok := p.(*Dict); ok {
					if i == current {
						c.targets = append([]*Dict{d}, c.targets...)
					} else {
						c.targets = append(c.targets, d)
					}
				}
			}
		}
	}
	if v, ok := prof.Get("restoreProfile"); ok {
		if d, ok := v.(*Dict); ok {
			c.targets = append(c.targets, d)
		}
	}
	if len(c.targets) == 0 {
		return nil, errors.New("acp: the profile holds no settings")
	}
	return c, nil
}

// Setting returns a stored setting from the current profile.
func (c *Config) Setting(key string) (any, bool) {
	return c.targets[0].Get(key)
}

// SettingDict returns a stored setting that is a dictionary.
func (c *Config) SettingDict(key string) (*Dict, error) {
	v, ok := c.Setting(key)
	if !ok {
		return nil, fmt.Errorf("acp: the profile has no %s", key)
	}
	d, ok := v.(*Dict)
	if !ok {
		return nil, fmt.Errorf("acp: the profile's %s is a %T", key, v)
	}
	return d, nil
}

func radiosOf(d *Dict) ([]*Dict, error) {
	wifi, ok := d.Get("WiFi")
	if !ok {
		return nil, errors.New("acp: no WiFi dictionary")
	}
	w, ok := wifi.(*Dict)
	if !ok {
		return nil, fmt.Errorf("acp: WiFi is a %T", wifi)
	}
	list, _ := w.Get("radios")
	items, ok := list.([]any)
	if !ok {
		return nil, errors.New("acp: WiFi has no radios")
	}
	out := make([]*Dict, 0, len(items))
	for _, it := range items {
		r, ok := it.(*Dict)
		if !ok {
			return nil, fmt.Errorf("acp: a radio is a %T", it)
		}
		out = append(out, r)
	}
	return out, nil
}

// Radios returns the stored radios, from the current profile.
func (c *Config) Radios() ([]*Dict, error) {
	return radiosOf(c.targets[0])
}

// LiveRadios returns the live WiFi property's radios, whose values are the
// ones in effect.
func (c *Config) LiveRadios() ([]*Dict, error) {
	w, err := c.Live.Dict("WiFi")
	if err != nil {
		return nil, err
	}
	return radiosOf(NewDict().Set("WiFi", w))
}

// Changes are settings to write. Set takes a top-level setting; SetRadio a
// setting of one radio, by its index.
type Changes struct {
	top   *Dict
	radio map[int]*Dict
}

// NewChanges returns an empty set of changes.
func NewChanges() *Changes { return &Changes{top: NewDict(), radio: map[int]*Dict{}} }

// Set changes a top-level setting.
func (ch *Changes) Set(key string, v any) *Changes { ch.top.Set(key, v); return ch }

// SetRadio changes one radio's setting.
func (ch *Changes) SetRadio(index int, key string, v any) *Changes {
	if ch.radio[index] == nil {
		ch.radio[index] = NewDict()
	}
	ch.radio[index].Set(key, v)
	return ch
}

// Has reports whether ch changes the top-level setting key.
func (ch *Changes) Has(key string) bool { _, ok := ch.top.Get(key); return ok }

// Empty reports whether there is nothing to write.
func (ch *Changes) Empty() bool { return ch.top.Len() == 0 && len(ch.radio) == 0 }

// dirty builds the dirty plist for ch, as airport-utility's
// write_dirty_settings and add_profile_backed_dirty_settings do: each changed
// top-level setting under its own name, and the profile with every stored
// copy updated. Radio settings go into the radios of each stored profile,
// which is where AirPort Utility writes them ("WiFi.radios.[*].<key>").
// Integers keep the width the stored value has.
func (c *Config) dirty(ch *Changes) (*Dict, error) {
	d := NewDict()
	for _, k := range ch.top.Keys() {
		v, _ := ch.top.Get(k)
		for _, t := range c.targets {
			t.Set(k, widen(t, k, v))
		}
		d.Set(k, widen(c.targets[0], k, v))
	}
	for index, settings := range ch.radio {
		for _, t := range c.targets {
			radios, err := radiosOf(t)
			if err != nil {
				return nil, err
			}
			if index < 0 || index >= len(radios) {
				return nil, fmt.Errorf("acp: there is no radio %d", index)
			}
			for _, k := range settings.Keys() {
				v, _ := settings.Get(k)
				radios[index].Set(k, widen(radios[index], k, v))
			}
		}
	}
	if len(ch.radio) > 0 {
		// A radio setting stored only in the profile isn't applied: the
		// radios run from the WiFi property. It is sent as the current
		// profile's WiFi, which holds the configured values; the live one
		// holds those the base station resolved (the channel automatic
		// selection picked, the radio mode in effect).
		wifi, ok := c.targets[0].Get("WiFi")
		if !ok {
			return nil, errors.New("acp: the profile has no WiFi")
		}
		d.Set("WiFi", wifi)
	}
	d.Set("Prof", c.prof)
	return d, nil
}

// widen gives an integer the width the setting it replaces has.
func widen(d *Dict, key string, v any) any {
	n, ok := v.(Int)
	if !ok {
		return v
	}
	if old, ok := d.Get(key); ok {
		if o, ok := old.(Int); ok && (o.Width == 8 || n.Value < 1<<(8*o.Width)) {
			return Int{Value: n.Value, Width: o.Width}
		}
	}
	return n
}

// Apply makes ch in c's stored profile, as a write stores it there, without
// sending anything: what reading the profile back after the write would give.
func (c *Config) Apply(ch *Changes) error {
	_, err := c.dirty(ch)
	return err
}

// Write applies ch, or with dryRun only has the base station validate it.
func (cl *Client) Write(ctx context.Context, c *Config, ch *Changes, dryRun bool) error {
	if ch.Empty() {
		return nil
	}
	d, err := c.dirty(ch)
	if err != nil {
		return err
	}
	return cl.SetDirty(ctx, d, dryRun)
}
