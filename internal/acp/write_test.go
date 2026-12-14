// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"os"
	"testing"
	"time"
)

// The live write tests change a real base station and put it back. Each
// write may restart it, dropping its Wi-Fi for a while. They run only with
// AIRPORT_LIVE_WRITE=1, AIRPORT_HOST and AIRPORT_PASSWORD set.

func liveWriteClient(t *testing.T) *Client {
	t.Helper()
	if os.Getenv("AIRPORT_LIVE_WRITE") != "1" {
		t.Skip("set AIRPORT_LIVE_WRITE=1, AIRPORT_HOST and AIRPORT_PASSWORD to write to a real base station")
	}
	return &Client{Host: os.Getenv("AIRPORT_HOST"), Password: os.Getenv("AIRPORT_PASSWORD")}
}

// writeAndWait writes ch, then reads the configuration until done reports
// true, logging how long it took and every failed read on the way.
func writeAndWait(t *testing.T, cl *Client, ch *Changes, what string, done func(*Config) bool) {
	t.Helper()
	ctx := context.Background()
	cfg, err := cl.ReadConfig(ctx, "syNm")
	if err != nil {
		t.Fatalf("%s: reading before the write: %v", what, err)
	}
	start := time.Now()
	if err := cl.Write(ctx, cfg, ch, false); err != nil {
		t.Fatalf("%s: writing: %v", what, err)
	}
	t.Logf("%s: written in %s", what, time.Since(start).Round(time.Millisecond))
	failures := 0
	for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(3 * time.Second) {
		back, err := cl.ReadConfig(ctx, "syNm")
		if err != nil {
			failures++
			t.Logf("%s: read %s after the write failed: %v", what, time.Since(start).Round(time.Second), err)
			continue
		}
		if done(back) {
			t.Logf("%s: read back after %s, %d failed reads on the way", what, time.Since(start).Round(time.Second), failures)
			return
		}
	}
	t.Errorf("%s: never read back within 3 minutes", what)
}

func TestLiveWriteName(t *testing.T) {
	cl := liveWriteClient(t)
	cfg, err := cl.ReadConfig(context.Background(), "syNm")
	if err != nil {
		t.Fatal(err)
	}
	original, _ := cfg.Setting("syNm")
	name, _ := original.(string)
	test := name + " (test)"
	defer writeAndWait(t, cl, NewChanges().Set("syNm", name), "restoring the name", func(c *Config) bool {
		v, _ := c.Setting("syNm")
		live, _ := c.Live.String("syNm")
		return v == name && live == name
	})
	writeAndWait(t, cl, NewChanges().Set("syNm", test), "renaming", func(c *Config) bool {
		v, _ := c.Setting("syNm")
		live, _ := c.Live.String("syNm")
		t.Logf("renaming: profile %q, live %q", v, live)
		return v == test && live == test
	})
}

// fiveGHz returns the 5 GHz radio's index, by the channel it is on.
func fiveGHz(t *testing.T, c *Config) int {
	t.Helper()
	live, err := c.LiveRadios()
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range live {
		if v, _ := r.Get("raCh"); v != nil {
			if n, ok := v.(Int); ok && n.Value > 14 {
				return i
			}
		}
	}
	t.Fatal("no radio is on a 5 GHz channel")
	return -1
}

func radioState(c *Config, i int) (automatic bool, stored, live uint64) {
	radios, _ := c.Radios()
	lr, _ := c.LiveRadios()
	a, _ := radios[i].Get("raCA")
	automatic, _ = a.(bool)
	s, _ := radios[i].Get("raCh")
	n, _ := s.(Int)
	l, _ := lr[i].Get("raCh")
	m, _ := l.(Int)
	return automatic, n.Value, m.Value
}

func TestLiveWriteChannel(t *testing.T) {
	cl := liveWriteClient(t)
	cfg, err := cl.ReadConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	i := fiveGHz(t, cfg)
	automatic, stored, live := radioState(cfg, i)
	t.Logf("5 GHz radio %d: automatic %v, stored channel %d, live channel %d", i, automatic, stored, live)
	defer writeAndWait(t, cl, NewChanges().SetRadio(i, "raCA", automatic).SetRadio(i, "raCh", NewInt(stored)), "restoring the channel", func(c *Config) bool {
		a, s, l := radioState(c, i)
		t.Logf("restoring: automatic %v, stored %d, live %d", a, s, l)
		return a == automatic && s == stored
	})
	writeAndWait(t, cl, NewChanges().SetRadio(i, "raCA", false).SetRadio(i, "raCh", NewInt(149)), "setting channel 149", func(c *Config) bool {
		a, s, l := radioState(c, i)
		t.Logf("channel 149: automatic %v, stored %d, live %d", a, s, l)
		return !a && s == 149 && l == 149
	})
}
