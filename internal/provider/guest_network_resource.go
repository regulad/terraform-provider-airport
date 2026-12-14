// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // WPA's pre-shared key is defined over SHA-1
	"errors"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type guestNetworkModel struct {
	ID                types.String `tfsdk:"id"`
	Enabled           types.Bool   `tfsdk:"enabled"`
	Name              types.String `tfsdk:"name"`
	Security          types.String `tfsdk:"security"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	Address           types.String `tfsdk:"ipv4_address"`
	SubnetMask        types.String `tfsdk:"ipv4_subnet_mask"`
	DHCPRangeStart    types.String `tfsdk:"dhcp_range_start"`
	DHCPRangeEnd      types.String `tfsdk:"dhcp_range_end"`
}

// guestSecurities are the securities AirPort Utility's guest network offers,
// with their raWM: its Security menu lists None, WPA/WPA2 Personal and WPA2
// Personal for it (bsSM 1, 5 and 7), and the guest network stores its
// security in raWM as the main network does.
var guestSecurities = map[string]int64{"none": 0, "wpa-wpa2-personal": 4, "wpa2-personal": 5}

// newGuestNetwork is the guest network AirPort Utility 6.3.9 added to each
// radio's vaps on the 802.11ac AirPort Extreme, without its name, security
// and password: the fields this resource doesn't set keep these values.
func newGuestNetwork() *acp.Dict {
	return acp.NewDict().
		Set("Enabled", true).
		Set("Mode", acp.Int{Value: 6, Width: 1}).
		Set("rTSN", false).
		Set("raCl", false).
		Set("raEA", false).
		Set("raKT", acp.Int{Value: 3600, Width: 2}).
		Set("raSk", true)
}

// NewGuestNetworkResource returns airport_guest_network: AirPort Utility's
// Enable Guest Network and its settings.
func NewGuestNetworkResource() resource.Resource {
	return &singleton[guestNetworkModel]{
		name: "guest_network",
		what: "the guest network",
		schema: schema.Schema{
			MarkdownDescription: "The guest network the base station creates beside its own on both radios (each radio's `vaps`), " +
				"AirPort Utility's Enable Guest Network, and the addresses it leases its clients (`gnRo`, `gnSN`, `gnBg`, `gnEn`). " +
				"A base station has one; import it with any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"enabled": schema.BoolAttribute{
					MarkdownDescription: "Enable Guest Network. Turning it off removes the guest network from both radios.",
					Required:            true,
				},
				"name": schema.StringAttribute{
					MarkdownDescription: "Guest Network Name, its SSID (`raNm`). Set it with `enabled`, and only then.",
					Optional:            true,
					Validators:          []validator.String{stringvalidator.LengthBetween(1, 32)},
				},
				"security": schema.StringAttribute{
					MarkdownDescription: "Guest Network Security (`raWM`): `none`, `wpa-wpa2-personal` or `wpa2-personal`. " +
						"Set it with `enabled`, and only then.",
					Optional:   true,
					Validators: []validator.String{stringvalidator.OneOf("none", "wpa-wpa2-personal", "wpa2-personal")},
				},
				"password_wo": schema.StringAttribute{
					MarkdownDescription: "Guest Network Password (`raCr`), 8 to 63 characters, from which each radio's WPA pre-shared " +
						"key (`raWE`) is derived. Write-only: it never reaches state. It is written when `password_wo_version` " +
						"changes, and when the guest network is enabled or its name or security changes.",
					Optional:   true,
					WriteOnly:  true,
					Sensitive:  true,
					Validators: []validator.String{stringvalidator.LengthBetween(8, 63)},
				},
				"password_wo_version": versionAttribute("password_wo"),
				"ipv4_address":        storedString("The base station's IPv4 address on the guest network (`gnRo`); left as it is when unset."),
				"ipv4_subnet_mask":    storedString("The guest network's subnet mask (`gnSN`); left as it is when unset."),
				"dhcp_range_start":    storedString("The first address leased to guests (`gnBg`); left as it is when unset."),
				"dhcp_range_end":      storedString("The last address leased to guests (`gnEn`); left as it is when unset."),
			},
		},
		read:     readGuestNetwork,
		changes:  guestNetworkChanges,
		validate: validateGuestNetwork,
	}
}

func validateGuestNetwork(config *guestNetworkModel, diags *diag.Diagnostics) {
	if config.Enabled.IsUnknown() {
		return
	}
	enabled := config.Enabled.ValueBool()
	onlyWhen(diags, enabled, "with enabled = true", map[string]attr.Value{"name": config.Name, "security": config.Security})
	if enabled {
		for name, v := range map[string]types.String{"name": config.Name, "security": config.Security} {
			if v.IsNull() {
				diags.AddAttributeError(path.Root(name), "Missing setting", name+" is required with enabled = true.")
			}
		}
	}
}

// guestOf returns a radio's guest network, the first entry of its vaps.
func guestOf(r *acp.Dict) *acp.Dict {
	v, _ := r.Get("vaps")
	list, _ := v.([]any)
	if len(list) == 0 {
		return nil
	}
	g, _ := list[0].(*acp.Dict)
	return g
}

func readGuestNetwork(cfg *acp.Config, prior *guestNetworkModel) (*guestNetworkModel, error) {
	i24, _, err := bands(cfg)
	if err != nil {
		return nil, err
	}
	stored, err := cfg.Radios()
	if err != nil {
		return nil, err
	}
	m := &guestNetworkModel{
		ID:                types.StringValue("guest_network"),
		Enabled:           types.BoolValue(false),
		PasswordWOVersion: prior.PasswordWOVersion,
		Address:           types.StringValue(profString(cfg, "gnRo")),
		SubnetMask:        types.StringValue(profString(cfg, "gnSN")),
		DHCPRangeStart:    types.StringValue(profString(cfg, "gnBg")),
		DHCPRangeEnd:      types.StringValue(profString(cfg, "gnEn")),
	}
	if g := guestOf(stored[i24]); g != nil && dictBool(g, "Enabled") {
		m.Enabled = types.BoolValue(true)
		m.Name = types.StringValue(dictString(g, "raNm"))
		m.Security = types.StringValue(security(g))
	}
	return m, nil
}

func guestNetworkChanges(cfg *acp.Config, plan, state, config *guestNetworkModel) (*acp.Changes, error) {
	ch := acp.NewChanges()
	for key, pair := range map[string][2]types.String{
		"gnRo": {plan.Address, state.Address},
		"gnSN": {plan.SubnetMask, state.SubnetMask},
		"gnBg": {plan.DHCPRangeStart, state.DHCPRangeStart},
		"gnEn": {plan.DHCPRangeEnd, state.DHCPRangeEnd},
	} {
		if err := setStoredIPv4(ch, key, pair[0], pair[1], false); err != nil {
			return nil, err
		}
	}
	i24, i5, err := bands(cfg)
	if err != nil {
		return nil, err
	}
	both := []int{i24, i5}
	if !plan.Enabled.ValueBool() {
		if state.Enabled.ValueBool() {
			for _, i := range both {
				ch.SetRadio(i, "vaps", []any{})
			}
		}
		return ch, nil
	}
	turnedOn := !state.Enabled.ValueBool()
	nameChanged, securityChanged := !plan.Name.Equal(state.Name), !plan.Security.Equal(state.Security)
	versionChanged := !plan.PasswordWOVersion.IsNull() && !plan.PasswordWOVersion.Equal(state.PasswordWOVersion)
	if !turnedOn && !nameChanged && !securityChanged && !versionChanged {
		return ch, nil
	}
	name, sec := plan.Name.ValueString(), plan.Security.ValueString()
	var password string
	if sec != "none" {
		password = config.PasswordWO.ValueString()
		if password == "" {
			return nil, errors.New("set password_wo to enable the guest network or change its name, its security or " +
				"password_wo_version: the pre-shared key is derived from the password and the name")
		}
	}
	stored, err := cfg.Radios()
	if err != nil {
		return nil, err
	}
	for _, i := range both {
		g := newGuestNetwork()
		if old := guestOf(stored[i]); old != nil {
			g = old.Clone()
		}
		g.Set("Enabled", true).
			Set("raNm", name).
			Set("raWM", acp.Int{Value: uint64(guestSecurities[sec]), Width: 1}). //nolint:gosec // small constants
			Set("raEA", false).
			Set("rTSN", false)
		if password != "" {
			// The pre-shared key as the main network's is derived.
			psk, err := pbkdf2.Key(sha1.New, password, []byte(name), 4096, 32)
			if err != nil {
				return nil, err
			}
			g.Set("raCr", []byte(password)).Set("raWE", psk)
		}
		ch.SetRadio(i, "vaps", []any{g})
	}
	return ch, nil
}
