// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"bytes"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // WPA's pre-shared key is defined over SHA-1
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

// testConfig is a configuration shaped as the homelab's AirPort Extreme
// (A1521, 7.9.1) stores its own in bridge mode, with lists as AirPort
// Utility 6.3.9 wrote them: the 5 GHz radio first, empty guest networks, and
// the base station's own default timed access entry.
func testConfig(t *testing.T) *acp.Config {
	t.Helper()
	radio := func(channel uint64) *acp.Dict {
		return acp.NewDict().
			Set("raCh", acp.Int{Value: channel, Width: 1}).
			Set("raCA", true).
			Set("raNm", "WahleNet").
			Set("raWM", acp.Int{Value: 5, Width: 1}).
			Set("raEA", false).
			Set("rTSN", false).
			Set("acEn", false).
			Set("vaps", []any{})
	}
	settings := acp.NewDict().
		Set("syNm", "Parker's AirPort Extreme").
		Set("raDS", false).
		Set("raNA", false).
		Set("gnBg", "172.16.42.2").
		Set("gnEn", "172.16.42.200").
		Set("gnRo", "172.16.42.1").
		Set("gnSN", "255.255.255.0").
		Set("6fwl", acp.NewDict().Set("entries", []any{})).
		Set("tACL", acp.NewDict().Set("entries", []any{acp.NewDict().
			Set("description", "FullAccess").
			Set("expiryTime", acp.Int{Value: 18446744073709551615, Width: 8}).
			Set("macAddress", defaultClient).
			Set("wirelessAccessTimes", []any{"days=mtwtfss;t=0-0"})})).
		Set("WiFi", acp.NewDict().Set("radios", []any{radio(132), radio(6)}))
	prof, err := acp.Marshal(acp.NewDict().Set("restoreProfile", settings))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := acp.NewConfig(acp.Properties{"Prof": prof})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// roundTrip reads a resource, writes plan over what it read as a base
// station would store it, and checks that reading again gives plan.
func roundTrip[M any](t *testing.T, cfg *acp.Config, r *singleton[M], plan, config *M) *M {
	t.Helper()
	state, err := r.read(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.changes(cfg, plan, state, config)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Apply(ch); err != nil {
		t.Fatal(err)
	}
	back, err := r.read(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, plan) {
		t.Errorf("read back %+v, want %+v", back, plan)
	}
	return back
}

func storedEntries(t *testing.T, cfg *acp.Config, key, field string) []*acp.Dict {
	t.Helper()
	_, entries, err := storedList(cfg, key, field)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestIPv6FirewallRoundTrip(t *testing.T) {
	cfg := testConfig(t)
	r := NewIPv6FirewallResource().(*singleton[ipv6FirewallModel]) //nolint:forcetypeassert // the constructor's type
	plan := &ipv6FirewallModel{ID: types.StringValue("ipv6_firewall"), Rules: []ipv6FirewallRule{{
		Description: types.StringValue("probe-ipv6"),
		Host:        types.StringValue("fd83:b84c:aa57:1::1234"),
		AllowAll:    types.BoolValue(false),
		TCPPorts:    types.StringValue("8443"),
		UDPPorts:    types.StringValue("60000-60001"),
	}}}
	roundTrip(t, cfg, r, plan, plan)
	roundTrip(t, cfg, r, &ipv6FirewallModel{ID: plan.ID, Rules: []ipv6FirewallRule{}}, plan)
}

func TestTimedAccessRoundTrip(t *testing.T) {
	cfg := testConfig(t)
	r := NewTimedAccessResource().(*singleton[timedAccessModel]) //nolint:forcetypeassert // the constructor's type
	state, err := r.read(cfg, &timedAccessModel{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state.DefaultAccessTimes, []string{"days=mtwtfss;t=0-0"}) || len(state.Clients) != 0 {
		t.Fatalf("read %+v", state)
	}
	plan := &timedAccessModel{ID: types.StringValue("timed_access"), DefaultAccessTimes: []string{"t=0-0"}, Clients: []timedAccessClient{
		{MACAddress: types.StringValue("00:11:22:33:44:66"), Description: types.StringValue("probe-client"), AccessTimes: []string{"t=0-0"}},
	}}
	roundTrip(t, cfg, r, plan, plan)
	def := storedEntries(t, cfg, "tACL", "entries")[0]
	if d, _ := def.Get("description"); d != "FullAccess" {
		t.Errorf("the default entry's description became %v", d)
	}
	if e, _ := def.Get("expiryTime"); e != (acp.Int{Value: 18446744073709551615, Width: 8}) {
		t.Errorf("the default entry's expiry became %v", e)
	}
	roundTrip(t, cfg, r, &timedAccessModel{ID: plan.ID, DefaultAccessTimes: []string{"days=mtwtfss;t=0-0"}, Clients: []timedAccessClient{}}, plan)
	if n := len(storedEntries(t, cfg, "tACL", "entries")); n != 1 {
		t.Errorf("%d entries remain, want the default alone", n)
	}
}

func TestGuestNetworkRoundTrip(t *testing.T) {
	cfg := testConfig(t)
	r := NewGuestNetworkResource().(*singleton[guestNetworkModel]) //nolint:forcetypeassert // the constructor's type
	state, err := r.read(cfg, &guestNetworkModel{})
	if err != nil {
		t.Fatal(err)
	}
	if state.Enabled.ValueBool() || !state.Name.IsNull() || state.DHCPRangeEnd.ValueString() != "172.16.42.200" {
		t.Fatalf("read %+v", state)
	}
	plan := *state
	plan.Enabled = types.BoolValue(true)
	plan.Name = types.StringValue("Parker's Guest Network")
	plan.Security = types.StringValue("wpa2-personal")
	plan.PasswordWOVersion = types.Int64Value(1)
	config := plan
	config.PasswordWO = types.StringValue("correct horse battery")
	roundTrip(t, cfg, r, &plan, &config)
	want, err := pbkdf2.Key(sha1.New, "correct horse battery", []byte("Parker's Guest Network"), 4096, 32)
	if err != nil {
		t.Fatal(err)
	}
	radios, err := cfg.Radios()
	if err != nil {
		t.Fatal(err)
	}
	for i, radio := range radios {
		g := guestOf(radio)
		if g == nil {
			t.Fatalf("radio %d has no guest network", i)
		}
		if psk, _ := g.Get("raWE"); !bytes.Equal(psk.([]byte), want) { //nolint:forcetypeassert // set above
			t.Errorf("radio %d's pre-shared key isn't derived from the password and the name", i)
		}
		if m, _ := g.Get("Mode"); m != (acp.Int{Value: 6, Width: 1}) {
			t.Errorf("radio %d's Mode is %v, want 6 as AirPort Utility writes it", i, m)
		}
	}
	off := plan
	off.Enabled, off.Name, off.Security = types.BoolValue(false), types.StringNull(), types.StringNull()
	roundTrip(t, cfg, r, &off, &off)
	for i, radio := range radios {
		if guestOf(radio) != nil {
			t.Errorf("radio %d keeps a guest network", i)
		}
	}
}

func TestGuestNetworkValidation(t *testing.T) {
	var diags diag.Diagnostics
	validateGuestNetwork(&guestNetworkModel{Enabled: types.BoolValue(true)}, &diags)
	if diags.ErrorsCount() != 2 {
		t.Errorf("enabled without name and security: %v", diags)
	}
	diags = nil
	validateGuestNetwork(&guestNetworkModel{Enabled: types.BoolValue(false), Name: types.StringValue("guests")}, &diags)
	if diags.ErrorsCount() != 1 {
		t.Errorf("a name while disabled: %v", diags)
	}
}

func TestInternetModeBoundSettings(t *testing.T) {
	var diags diag.Diagnostics
	validateInternet(&internetModel{
		ConnectUsing:   types.StringValue("dhcp"),
		IPv4Address:    types.StringValue("192.0.2.2"),
		IPv6Configure:  types.StringValue("automatically"),
		IPv6WANAddress: types.StringValue("2001:db8::2"),
	}, &diags)
	if diags.ErrorsCount() != 2 {
		t.Errorf("a static address with DHCP and a manual one with automatic IPv6: %v", diags)
	}
	plan := &internetModel{ConnectUsing: types.StringValue("dhcp"), IPv6Configure: types.StringValue("automatically"), IPv4Address: types.StringUnknown()}
	internetPlan(plan, nil)
	if !plan.IPv4Address.IsNull() {
		t.Errorf("a static address with DHCP planned %v", plan.IPv4Address)
	}
}
