// SPDX-License-Identifier: MPL-2.0

package acp

import (
	"context"
	"os"
	"testing"
)

// TestLiveDryRun sends the base station's own current settings, unchanged,
// to acpd.parseDirtyPlist, which validates a write without applying it. It
// shows which forms of a write the base station accepts, and changes
// nothing. It runs only with AIRPORT_LIVE=1, AIRPORT_HOST and
// AIRPORT_PASSWORD set.
func TestLiveDryRun(t *testing.T) {
	if os.Getenv("AIRPORT_LIVE") != "1" {
		t.Skip("set AIRPORT_LIVE=1, AIRPORT_HOST and AIRPORT_PASSWORD to validate against a real base station")
	}
	ctx := context.Background()
	cl := &Client{Host: os.Getenv("AIRPORT_HOST"), Password: os.Getenv("AIRPORT_PASSWORD")}
	props, err := cl.Read(ctx, "syNm", "slvl", "raDS", "raNA", "WiFi")
	if err != nil {
		t.Fatal(err)
	}
	name, _ := props.String("syNm")
	level, _ := props.Uint32("slvl")
	ds, _ := props.Bool("raDS")
	na, _ := props.Bool("raNA")
	wifi, err := props.Dict("WiFi")
	if err != nil {
		t.Fatal(err)
	}
	for label, dirty := range map[string]*Dict{
		"flat text and integer": NewDict().Set("syNm", name).Set("slvl", NewInt(uint64(level))),
		"router mode booleans":  NewDict().Set("raDS", ds).Set("raNA", na),
		"WiFi dictionary":       NewDict().Set("WiFi", wifi),
	} {
		if err := cl.SetDirty(ctx, dirty, true); err != nil {
			t.Errorf("%s: %v", label, err)
		} else {
			t.Logf("%s: accepted", label)
		}
	}
}
