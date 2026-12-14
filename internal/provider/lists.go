// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/netip"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

// storedList returns a list setting, a dictionary such as DRes holding its
// entries under field, as a copy to write the entries back into, and the
// entries. A setting the profile lacks is an empty one.
func storedList(cfg *acp.Config, key, field string) (*acp.Dict, []*acp.Dict, error) {
	v, ok := cfg.Setting(key)
	if !ok {
		return acp.NewDict(), nil, nil
	}
	d, ok := v.(*acp.Dict)
	if !ok {
		return nil, nil, fmt.Errorf("the profile's %s is a %T", key, v)
	}
	items, _ := d.Get(field)
	list, _ := items.([]any)
	entries := make([]*acp.Dict, 0, len(list))
	for _, it := range list {
		e, ok := it.(*acp.Dict)
		if !ok {
			return nil, nil, fmt.Errorf("an entry of the profile's %s is a %T", key, it)
		}
		entries = append(entries, e)
	}
	return d.Clone(), entries, nil
}

// entryFor returns a copy of the first stored entry that match accepts and
// that no earlier call took, so that a rewritten entry keeps the fields the
// resource doesn't model; or an empty entry.
func entryFor(stored []*acp.Dict, taken map[int]bool, match func(*acp.Dict) bool) *acp.Dict {
	for i, e := range stored {
		if !taken[i] && match(e) {
			taken[i] = true
			return e.Clone()
		}
	}
	return acp.NewDict()
}

// anyStrings returns a list of strings as the []any a profile holds.
func anyStrings(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// dictStrings returns an entry's list of strings.
func dictStrings(d *acp.Dict, key string) []string {
	v, _ := d.Get(key)
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, it := range list {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// orEmpty is a string setting's value for an optional attribute: empty when
// it is null.
func orEmpty(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

// macAddress accepts a MAC address as the base station stores one: six
// lowercase hexadecimal pairs separated by colons.
func macAddress() validator.String {
	return stringvalidator.RegexMatches(regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`),
		"must be a MAC address written as six lowercase hexadecimal pairs separated by colons")
}

// addressValidator accepts an IPv4 or IPv6 address, by v6.
type addressValidator struct{ v6 bool }

func (a addressValidator) family() string {
	if a.v6 {
		return "IPv6"
	}
	return "IPv4"
}

func (a addressValidator) Description(_ context.Context) string {
	return "an " + a.family() + " address"
}

func (a addressValidator) MarkdownDescription(ctx context.Context) string { return a.Description(ctx) }

func (a addressValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	p, err := netip.ParseAddr(req.ConfigValue.ValueString())
	if err != nil || p.Is6() != a.v6 || p.Is4In6() || p.Zone() != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid address",
			fmt.Sprintf("%q isn't an %s address.", req.ConfigValue.ValueString(), a.family()))
	}
}
