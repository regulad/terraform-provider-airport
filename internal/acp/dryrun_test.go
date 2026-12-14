// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"os"
	"testing"
)

// TestLiveDryRun sends writes of the base station's own current settings,
// unchanged, to acpd.parseDirtyPlist, which validates a write without applying
// it: the shapes the provider writes, a setting by name with the updated
// profile beside it, and a radio's setting inside the profile. It changes
// nothing. It runs only with AIRPORT_LIVE=1, AIRPORT_HOST and
// AIRPORT_PASSWORD set.
func TestLiveDryRun(t *testing.T) {
	if os.Getenv("AIRPORT_LIVE") != "1" {
		t.Skip("set AIRPORT_LIVE=1, AIRPORT_HOST and AIRPORT_PASSWORD to validate against a real base station")
	}
	ctx := context.Background()
	cl := &Client{Host: os.Getenv("AIRPORT_HOST"), Password: os.Getenv("AIRPORT_PASSWORD")}
	cfg, err := cl.ReadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	radios, err := cfg.Radios()
	if err != nil {
		t.Fatal(err)
	}
	current := func(key string) any { v, _ := cfg.Setting(key); return v }
	hidden, _ := radios[0].Get("raCl")
	for label, ch := range map[string]*Changes{
		"name":             NewChanges().Set("syNm", current("syNm")),
		"WAN port":         NewChanges().Set("waSD", current("waSD")),
		"IPv6 option":      NewChanges().Set("6sfw", current("6sfw")),
		"router mode":      NewChanges().Set("raDS", current("raDS")).Set("raNA", current("raNA")),
		"radio in profile": NewChanges().SetRadio(0, "raCl", hidden),
	} {
		if err := cl.Write(ctx, cfg, ch, true); err != nil {
			t.Errorf("%s: %v", label, err)
		} else {
			t.Logf("%s: accepted", label)
		}
	}
}
