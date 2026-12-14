// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // WPA's pre-shared key is defined over SHA-1
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type wirelessModel struct {
	ID                types.String `tfsdk:"id"`
	NetworkMode       types.String `tfsdk:"network_mode"`
	NetworkName       types.String `tfsdk:"network_name"`
	NetworkName5GHz   types.String `tfsdk:"network_name_5ghz"`
	Security          types.String `tfsdk:"security"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	Hidden            types.Bool   `tfsdk:"hidden"`
	Region            types.Int64  `tfsdk:"region"`
	Channel24GHz      types.String `tfsdk:"channel_2_4ghz"`
	Channel5GHz       types.String `tfsdk:"channel_5ghz"`
	Current24GHz      types.Int64  `tfsdk:"current_channel_2_4ghz"`
	Current5GHz       types.Int64  `tfsdk:"current_channel_5ghz"`
	BSSID24GHz        types.String `tfsdk:"bssid_2_4ghz"`
	BSSID5GHz         types.String `tfsdk:"bssid_5ghz"`
}

// raSt is a radio's Network Mode, by AirPort Utility's labels (raSt.<n>).
var networkModes = map[int64]string{0: "create", 1: "join", 3: "off"}

// security is AirPort Utility's Security for a radio. Its function at
// 0x100089284 (arm64e) reads raWM, raEA (Enterprise) and rTSN (transitional
// WEP): raWM 0 None, 1 WEP 40 bit, 2 WEP 128 bit, 3 WPA, 4 WPA/WPA2, 5 WPA2,
// Personal unless raEA; rTSN turns 3 and 4 into WEP (Transitional Security
// Network). jackhumphries/airport-utility's table is AirPort Utility's
// Security menu's own numbering, which reads raWM 5 as WPA/WPA2.
func security(r *acp.Dict) string {
	enterprise, transitional := dictBool(r, "raEA"), dictBool(r, "rTSN")
	kind := map[bool]string{false: "personal", true: "enterprise"}[enterprise]
	switch dictInt(r, "raWM") {
	case 0:
		return "none"
	case 1:
		return "wep-40"
	case 2:
		return "wep-128"
	case 3:
		if transitional {
			return "wep-transitional"
		}
		return "wpa-" + kind
	case 4:
		if transitional {
			return "wep-transitional"
		}
		return "wpa-wpa2-" + kind
	case 5:
		return "wpa2-" + kind
	}
	return "unknown-" + strconv.FormatInt(dictInt(r, "raWM"), 10)
}

// writableSecurities are those the resource writes, with their raWM; all are
// Personal and leave transitional WEP off.
var writableSecurities = map[string]int64{"none": 0, "wpa-personal": 3, "wpa-wpa2-personal": 4, "wpa2-personal": 5}

var wirelessLive = []string{}

// bands returns the radios' indexes on 2.4 GHz and 5 GHz, told apart by the
// channel each is on (the live WiFi radios' raCh), else by the stored one.
func bands(cfg *acp.Config) (i24, i5 int, err error) {
	stored, err := cfg.Radios()
	if err != nil {
		return 0, 0, err
	}
	live, _ := cfg.LiveRadios()
	i24, i5 = -1, -1
	for i, r := range stored {
		ch := dictInt(r, "raCh")
		if i < len(live) {
			if c := dictInt(live[i], "raCh"); c > 0 {
				ch = c
			}
		}
		if ch > 14 && i5 < 0 {
			i5 = i
		} else if ch > 0 && ch <= 14 && i24 < 0 {
			i24 = i
		}
	}
	if i24 < 0 || i5 < 0 {
		return 0, 0, errors.New("couldn't tell the base station's 2.4 GHz and 5 GHz radios apart")
	}
	return i24, i5, nil
}

func channelSetting(r *acp.Dict) string {
	if dictBool(r, "raCA") {
		return "automatic"
	}
	return strconv.FormatInt(dictInt(r, "raCh"), 10)
}

func channelAttribute(band string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: "The " + band + " radio's channel, AirPort Utility's " + band + " Channel: `automatic` (`raCA`), " +
			"or a channel number (`raCh`).",
		Required:   true,
		Validators: []validator.String{channelValidator{}},
	}
}

// NewWirelessResource returns airport_wireless: AirPort Utility's Wireless tab
// and its Wireless Options, across both radios.
func NewWirelessResource() resource.Resource {
	return &singleton[wirelessModel]{
		name:      "wireless",
		what:      "the Wi-Fi network",
		liveNames: wirelessLive,
		schema: schema.Schema{
			MarkdownDescription: "The Wi-Fi network the base station creates on both its radios, AirPort Utility's Wireless tab and " +
				"its Wireless Options. A base station has one; import it with any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"network_mode": schema.StringAttribute{
					MarkdownDescription: "Network Mode (`raSt`): `create` a wireless network, or `off`.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.OneOf("create", "off")},
				},
				"network_name": schema.StringAttribute{
					MarkdownDescription: "Wireless Network Name, the SSID (`raNm`).",
					Required:            true,
					Validators:          []validator.String{stringvalidator.LengthBetween(1, 32)},
				},
				"network_name_5ghz": schema.StringAttribute{
					MarkdownDescription: "A separate name for the 5 GHz radio's network, AirPort Utility's 5GHz network name; " +
						"unset for the same name on both.",
					Optional:   true,
					Validators: []validator.String{stringvalidator.LengthBetween(1, 32)},
				},
				"security": schema.StringAttribute{
					MarkdownDescription: "Wireless Security (`raWM`, `raEA`, `rTSN`): `none`, `wpa-personal`, `wpa-wpa2-personal` or `wpa2-personal`.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.OneOf("none", "wpa-personal", "wpa-wpa2-personal", "wpa2-personal")},
				},
				"password_wo": schema.StringAttribute{
					MarkdownDescription: "Wireless Password (`raCr`), 8 to 63 characters, from which each radio's WPA pre-shared key " +
						"(`raWE`) is derived. Write-only: it never reaches state. It is written when `password_wo_version` changes, " +
						"and when a network name or the security does.",
					Optional:   true,
					WriteOnly:  true,
					Sensitive:  true,
					Validators: []validator.String{stringvalidator.LengthBetween(8, 63)},
				},
				"password_wo_version": versionAttribute("password_wo"),
				"hidden":              requiredBool("Create hidden network (`raCl`)."),
				"region": schema.Int64Attribute{
					MarkdownDescription: "Region (`syRe`), by AirPort Utility's numbering: 0 is United States.",
					Required:            true,
					Validators:          []validator.Int64{int64validator.Between(0, 255)},
				},
				"channel_2_4ghz": channelAttribute("2.4GHz"),
				"channel_5ghz":   channelAttribute("5GHz"),
				"current_channel_2_4ghz": schema.Int64Attribute{
					MarkdownDescription: "The channel the 2.4 GHz radio is on.", Computed: true,
				},
				"current_channel_5ghz": schema.Int64Attribute{
					MarkdownDescription: "The channel the 5 GHz radio is on.", Computed: true,
				},
				"bssid_2_4ghz": computedString("The 2.4 GHz radio's MAC address (`raMA`), its network's BSSID."),
				"bssid_5ghz":   computedString("The 5 GHz radio's MAC address (`raMA`), its network's BSSID."),
			},
		},
		read:    readWireless,
		changes: wirelessChanges,
	}
}

func readWireless(cfg *acp.Config, prior *wirelessModel) (*wirelessModel, error) {
	i24, i5, err := bands(cfg)
	if err != nil {
		return nil, err
	}
	stored, err := cfg.Radios()
	if err != nil {
		return nil, err
	}
	live, err := cfg.LiveRadios()
	if err != nil {
		return nil, err
	}
	r24, r5 := stored[i24], stored[i5]
	m := &wirelessModel{
		ID:                types.StringValue("wireless"),
		NetworkMode:       types.StringValue(nameFor(networkModes, dictInt(r24, "raSt"))),
		NetworkName:       types.StringValue(dictString(r24, "raNm")),
		NetworkName5GHz:   types.StringNull(),
		Security:          types.StringValue(security(r24)),
		PasswordWO:        types.StringNull(),
		PasswordWOVersion: prior.PasswordWOVersion,
		Hidden:            types.BoolValue(dictBool(r24, "raCl")),
		Region:            types.Int64Value(profInt(cfg, "syRe")),
		Channel24GHz:      types.StringValue(channelSetting(r24)),
		Channel5GHz:       types.StringValue(channelSetting(r5)),
		Current24GHz:      types.Int64Value(dictInt(live[i24], "raCh")),
		Current5GHz:       types.Int64Value(dictInt(live[i5], "raCh")),
		BSSID24GHz:        types.StringValue(mac(r24)),
		BSSID5GHz:         types.StringValue(mac(r5)),
	}
	if n := dictString(r5, "raNm"); n != m.NetworkName.ValueString() {
		m.NetworkName5GHz = types.StringValue(n)
	}
	return m, nil
}

func mac(r *acp.Dict) string {
	v, _ := r.Get("raMA")
	b, _ := v.([]byte)
	return net.HardwareAddr(b).String()
}

func wirelessChanges(cfg *acp.Config, plan, state, config *wirelessModel) (*acp.Changes, error) {
	i24, i5, err := bands(cfg)
	if err != nil {
		return nil, err
	}
	ch := acp.NewChanges()
	both := []int{i24, i5}
	name24 := plan.NetworkName.ValueString()
	name5 := name24
	if !plan.NetworkName5GHz.IsNull() {
		name5 = plan.NetworkName5GHz.ValueString()
	}
	names := map[int]string{i24: name24, i5: name5}
	stateName5 := state.NetworkName.ValueString()
	if !state.NetworkName5GHz.IsNull() {
		stateName5 = state.NetworkName5GHz.ValueString()
	}
	namesChanged := !plan.NetworkName.Equal(state.NetworkName) || name5 != stateName5
	if !plan.NetworkMode.Equal(state.NetworkMode) {
		v := keyFor(networkModes, plan.NetworkMode.ValueString())
		for _, i := range both {
			ch.SetRadio(i, "raSt", acp.NewInt(uint64(v))) //nolint:gosec // small constants
		}
	}
	if namesChanged {
		for _, i := range both {
			ch.SetRadio(i, "raNm", names[i])
		}
	}
	securityChanged := !plan.Security.Equal(state.Security)
	if securityChanged {
		wm := writableSecurities[plan.Security.ValueString()]
		for _, i := range both {
			ch.SetRadio(i, "raWM", acp.NewInt(uint64(wm))).SetRadio(i, "raEA", false).SetRadio(i, "rTSN", false) //nolint:gosec // small constants
		}
	}
	// Each radio's pre-shared key is derived from the password and that
	// radio's network name (IEEE 802.11i's PBKDF2-HMAC-SHA1, 4096 rounds, 32
	// bytes), as airport-utility's settings.py wpa_preshared_key derives it.
	versionChanged := !plan.PasswordWOVersion.IsNull() && !plan.PasswordWOVersion.Equal(state.PasswordWOVersion)
	if plan.Security.ValueString() != "none" && (versionChanged || namesChanged || securityChanged) {
		password := config.PasswordWO.ValueString()
		if password == "" {
			return nil, errors.New("set password_wo to change a network name, the security or password_wo_version: " +
				"the pre-shared key is derived from the password and the name")
		}
		for _, i := range both {
			psk, err := pbkdf2.Key(sha1.New, password, []byte(names[i]), 4096, 32)
			if err != nil {
				return nil, err
			}
			ch.SetRadio(i, "raCr", []byte(password)).SetRadio(i, "raWE", psk)
		}
	}
	if !plan.Hidden.Equal(state.Hidden) {
		for _, i := range both {
			ch.SetRadio(i, "raCl", plan.Hidden.ValueBool())
		}
	}
	if !plan.Region.Equal(state.Region) {
		ch.Set("syRe", acp.NewInt(uint64(plan.Region.ValueInt64()))) //nolint:gosec // validated 0-255
	}
	for i, pair := range map[int][2]types.String{i24: {plan.Channel24GHz, state.Channel24GHz}, i5: {plan.Channel5GHz, state.Channel5GHz}} {
		if pair[0].Equal(pair[1]) {
			continue
		}
		if pair[0].ValueString() == "automatic" {
			ch.SetRadio(i, "raCA", true)
			continue
		}
		n, _ := strconv.ParseInt(pair[0].ValueString(), 10, 64)
		ch.SetRadio(i, "raCA", false).SetRadio(i, "raCh", acp.NewInt(uint64(n))) //nolint:gosec // validated
	}
	return ch, nil
}

// channelValidator accepts `automatic` or a channel number.
type channelValidator struct{}

func (channelValidator) Description(_ context.Context) string { return "automatic or a channel number" }
func (channelValidator) MarkdownDescription(_ context.Context) string {
	return "`automatic` or a channel number"
}

func (channelValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || req.ConfigValue.ValueString() == "automatic" {
		return
	}
	if n, err := strconv.Atoi(req.ConfigValue.ValueString()); err != nil || n < 1 || n > 196 {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid channel",
			fmt.Sprintf("%q is neither automatic nor a channel number.", req.ConfigValue.ValueString()))
	}
}
