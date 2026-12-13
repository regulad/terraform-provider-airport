// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // WPA's pre-shared key is defined over SHA-1
	"fmt"
	"net"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

var (
	_ resource.Resource                = &wifiRadioResource{}
	_ resource.ResourceWithImportState = &wifiRadioResource{}
)

// NewWiFiRadioResource returns airport_wifi_radio.
func NewWiFiRadioResource() resource.Resource { return &wifiRadioResource{} }

type wifiRadioResource struct{ client *acp.Client }

type wifiRadioModel struct {
	ID                types.String `tfsdk:"id"`
	Radio             types.Int64  `tfsdk:"radio"`
	MACAddress        types.String `tfsdk:"mac_address"`
	NetworkName       types.String `tfsdk:"network_name"`
	Security          types.String `tfsdk:"security"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	AutomaticChannel  types.Bool   `tfsdk:"automatic_channel"`
	Channel           types.Int64  `tfsdk:"channel"`
	RadioMode         types.Int64  `tfsdk:"radio_mode"`
	Hidden            types.Bool   `tfsdk:"hidden"`
}

// The radios are the WiFi property's "radios" list, a dictionary each, which
// AirPort Utility 6.3.9 itself writes a radio's settings into, by the path
// "WiFi.radios.[*].<key>". Its keys are those airport-utility's settings.py
// writes, and AirPort Utility's labels (AirPortSettings.loctable) name their
// values: raNm the network name,
// raWM the security (WIRELESS_SECURITY_VALUES), raCr the password, raWE the
// WPA pre-shared key, raCh the channel, raMd the radio
// mode, raCl a hidden network; raMA is the radio's MAC address. raCA is
// automatic channel selection: with it on, the base station picks the
// channel itself and raCh keeps the last one set by hand, as the
// homelab's 5 GHz radio showed (raCh 132 while it ran on 149). airport-utility
// writes automatic as raCh 1000 instead, which this base station doesn't
// read that way.
// securities are AirPort Utility's Security values (bsSM.<n> in its labels),
// which raWM holds; 6, 8 and 11, which it also labels, aren't modeled.
var securities = map[uint64]string{
	1:  "none",
	2:  "wep-40",
	3:  "wep-128",
	4:  "wpa-personal",
	5:  "wpa-wpa2-personal",
	7:  "wpa2-personal",
	9:  "wpa-enterprise",
	10: "wpa-wpa2-enterprise",
	12: "wpa2-enterprise",
}

var personalSecurities = []string{"wpa-personal", "wpa-wpa2-personal", "wpa2-personal"}

func (r *wifiRadioResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_wifi_radio"
}

func (r *wifiRadioResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "One of the base station's radios and the Wi-Fi network it creates. " +
			"Import it by its index, as `radio`. Destroying it only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"radio": schema.Int64Attribute{
				MarkdownDescription: "The radio's index in the base station's list of radios, from 0.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:          []validator.Int64{int64validator.AtLeast(0)},
			},
			"mac_address": schema.StringAttribute{
				MarkdownDescription: "The radio's MAC address (`raMA`), which is the network's BSSID.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"network_name": schema.StringAttribute{
				MarkdownDescription: "The network's name, its SSID (`raNm`).",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthBetween(1, 32)},
			},
			"security": schema.StringAttribute{
				MarkdownDescription: "The network's security (`raWM`): `wpa-personal`, `wpa-wpa2-personal` or `wpa2-personal`, " +
					"which AirPort Utility labels WPA Personal (4), WPA/WPA2 Personal (5) and WPA2 Personal (7).",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf(personalSecurities...)},
			},
			"password_wo": schema.StringAttribute{
				MarkdownDescription: "The network's password (`raCr`), 8 to 63 characters, from which the WPA pre-shared key (`raWE`) is derived. " +
					"Write-only: it never reaches state. It is written when `password_wo_version` changes, and when `network_name` does, " +
					"since the pre-shared key depends on both.",
				Optional:   true,
				WriteOnly:  true,
				Sensitive:  true,
				Validators: []validator.String{stringvalidator.LengthBetween(8, 63)},
			},
			"password_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Change it to write `password_wo`.",
				Optional:            true,
			},
			"automatic_channel": schema.BoolAttribute{
				MarkdownDescription: "Whether the base station picks the radio's channel itself (`raCA`), which AirPort Utility calls " +
					"Radio Channel Selection: Automatic.",
				Required: true,
			},
			"channel": schema.Int64Attribute{
				MarkdownDescription: "The channel the radio uses when `automatic_channel` is off (`raCh`). With it on, the base station " +
					"keeps this as the last channel set by hand, and uses another. Left as it is when unset.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:    []validator.Int64{int64validator.Between(1, 196)},
			},
			"radio_mode": schema.Int64Attribute{
				MarkdownDescription: "The radio's mode (`raMd`), as AirPort Utility 6.3.9 labels it: 1 802.11b only, 2 802.11b/g, " +
					"3 802.11g only, 4 802.11a only, 5 802.11n (802.11a), 6 802.11n (802.11b/g), 7 802.11n only (2.4GHz), " +
					"8 802.11n only (5GHz), and 10 802.11a/n/ac (5GHz).",
				Required: true,
			},
			"hidden": schema.BoolAttribute{
				MarkdownDescription: "Whether the network is hidden (`raCl`), AirPort Utility's Hidden Network.",
				Required:            true,
			},
		},
	}
}

func (r *wifiRadioResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// radios returns the WiFi property's radio dictionaries.
func radios(wifi *acp.Dict) ([]*acp.Dict, error) {
	v, ok := wifi.Get("radios")
	if !ok {
		return nil, fmt.Errorf("WiFi has no radios")
	}
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("WiFi's radios are a %T", v)
	}
	out := make([]*acp.Dict, 0, len(list))
	for _, item := range list {
		d, ok := item.(*acp.Dict)
		if !ok {
			return nil, fmt.Errorf("a radio is a %T", item)
		}
		out = append(out, d)
	}
	return out, nil
}

func radioAt(wifi *acp.Dict, index int64) (*acp.Dict, error) {
	rs, err := radios(wifi)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= int64(len(rs)) {
		return nil, fmt.Errorf("the base station has %d radios; there is no radio %d", len(rs), index)
	}
	return rs[index], nil
}

func intField(d *acp.Dict, key string) (acp.Int, error) {
	v, _ := d.Get(key)
	n, ok := v.(acp.Int)
	if !ok {
		return acp.Int{}, fmt.Errorf("radio's %s is a %T", key, v)
	}
	return n, nil
}

// fill reads the radio's settings; the write-only password and its version
// keep the values they have.
func (m *wifiRadioModel) fill(radio *acp.Dict, index int64) error {
	name, _ := radio.Get("raNm")
	nameText, ok := name.(string)
	if !ok {
		return fmt.Errorf("radio's raNm is a %T", name)
	}
	wm, err := intField(radio, "raWM")
	if err != nil {
		return err
	}
	ch, err := intField(radio, "raCh")
	if err != nil {
		return err
	}
	ca, _ := radio.Get("raCA")
	automatic, ok := ca.(bool)
	if !ok {
		return fmt.Errorf("radio's raCA is a %T", ca)
	}
	md, err := intField(radio, "raMd")
	if err != nil {
		return err
	}
	cl, _ := radio.Get("raCl")
	hidden, ok := cl.(bool)
	if !ok {
		return fmt.Errorf("radio's raCl is a %T", cl)
	}
	mac, _ := radio.Get("raMA")
	macBytes, _ := mac.([]byte)
	security, ok := securities[wm.Value]
	if !ok {
		security = "unknown-" + strconv.FormatUint(wm.Value, 10)
	}
	m.ID = types.StringValue(strconv.FormatInt(index, 10))
	m.Radio = types.Int64Value(index)
	m.MACAddress = types.StringValue(net.HardwareAddr(macBytes).String())
	m.NetworkName = types.StringValue(nameText)
	m.Security = types.StringValue(security)
	m.AutomaticChannel = types.BoolValue(automatic)
	m.Channel = types.Int64Value(int64(ch.Value))   //nolint:gosec // a channel number
	m.RadioMode = types.Int64Value(int64(md.Value)) //nolint:gosec // a mode number
	m.Hidden = types.BoolValue(hidden)
	return nil
}

func setInt(d *acp.Dict, key string, v int64) {
	width := 4
	if old, err := intField(d, key); err == nil {
		width = old.Width
	}
	d.Set(key, acp.Int{Value: uint64(v), Width: width}) //nolint:gosec // validated non-negative
}

// edit applies plan to radio, and reports whether anything changed. password
// is the configured write-only password, or "" when it isn't set.
func (m *wifiRadioModel) edit(radio *acp.Dict, state *wifiRadioModel, password string) (bool, error) {
	changed := false
	nameChanged := state == nil || !m.NetworkName.Equal(state.NetworkName)
	versionChanged := state == nil || !m.PasswordWOVersion.Equal(state.PasswordWOVersion)
	if nameChanged {
		radio.Set("raNm", m.NetworkName.ValueString())
		changed = true
	}
	if state == nil || !m.Security.Equal(state.Security) {
		for v, name := range securities {
			if name == m.Security.ValueString() {
				setInt(radio, "raWM", int64(v)) //nolint:gosec // small constants
			}
		}
		changed = true
	}
	if state == nil || !m.AutomaticChannel.Equal(state.AutomaticChannel) {
		radio.Set("raCA", m.AutomaticChannel.ValueBool())
		changed = true
	}
	if !m.Channel.IsUnknown() && (state == nil || !m.Channel.Equal(state.Channel)) {
		setInt(radio, "raCh", m.Channel.ValueInt64())
		changed = true
	}
	if state == nil || !m.RadioMode.Equal(state.RadioMode) {
		setInt(radio, "raMd", m.RadioMode.ValueInt64())
		changed = true
	}
	if state == nil || !m.Hidden.Equal(state.Hidden) {
		radio.Set("raCl", m.Hidden.ValueBool())
		changed = true
	}
	// The pre-shared key is derived from the password and the network name,
	// so either change writes both, as settings.py's wpa_preshared_key does
	// (IEEE 802.11i's PBKDF2-HMAC-SHA1, 4096 rounds, 32 bytes).
	if (nameChanged && state != nil) || (versionChanged && !m.PasswordWOVersion.IsNull()) {
		if password == "" {
			return false, fmt.Errorf("set password_wo to change network_name or password_wo_version: the pre-shared key is derived from both")
		}
		preSharedKey, err := pbkdf2.Key(sha1.New, password, []byte(m.NetworkName.ValueString()), 4096, 32)
		if err != nil {
			return false, err
		}
		radio.Set("raCr", []byte(password))
		radio.Set("raWE", preSharedKey)
		changed = true
	}
	return changed, nil
}

func (r *wifiRadioResource) readRadio(ctx context.Context, index int64) (*acp.Dict, *acp.Dict, error) {
	props, err := r.client.Read(ctx, "WiFi")
	if err != nil {
		return nil, nil, err
	}
	wifi, err := props.Dict("WiFi")
	if err != nil {
		return nil, nil, err
	}
	radio, err := radioAt(wifi, index)
	return wifi, radio, err
}

func (r *wifiRadioResource) apply(ctx context.Context, plan, state *wifiRadioModel, password string) (*wifiRadioModel, error) {
	index := plan.Radio.ValueInt64()
	wifi, radio, err := r.readRadio(ctx, index)
	if err != nil {
		return nil, err
	}
	changed, err := plan.edit(radio, state, password)
	if err != nil {
		return nil, err
	}
	if changed {
		props, err := write(ctx, r.client, acp.NewDict().Set("WiFi", wifi), []string{"WiFi"})
		if err != nil {
			return nil, err
		}
		wifi, err = props.Dict("WiFi")
		if err != nil {
			return nil, err
		}
		if radio, err = radioAt(wifi, index); err != nil {
			return nil, err
		}
	}
	out := wifiRadioModel{PasswordWOVersion: plan.PasswordWOVersion}
	return &out, out.fill(radio, index)
}

func (r *wifiRadioResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config wifiRadioModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The radio exists already: creating it writes the settings that differ
	// from those it has, and the password when one is configured.
	_, radio, err := r.readRadio(ctx, plan.Radio.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Reading the radio", err.Error())
		return
	}
	var current wifiRadioModel
	if err := current.fill(radio, plan.Radio.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Reading the radio", err.Error())
		return
	}
	if plan.PasswordWOVersion.IsNull() {
		current.PasswordWOVersion = types.Int64Null()
	}
	out, err := r.apply(ctx, &plan, &current, config.PasswordWO.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Configuring the radio", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *wifiRadioResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state wifiRadioModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	index := state.Radio.ValueInt64()
	if state.Radio.IsNull() {
		// After import, the ID is the index.
		n, err := strconv.ParseInt(state.ID.ValueString(), 10, 64)
		if err != nil {
			resp.Diagnostics.AddError("Invalid import ID", "Import airport_wifi_radio by the radio's index, such as 0.")
			return
		}
		index = n
	}
	_, radio, err := r.readRadio(ctx, index)
	if err != nil {
		resp.Diagnostics.AddError("Reading the radio", err.Error())
		return
	}
	out := wifiRadioModel{PasswordWOVersion: state.PasswordWOVersion}
	if err := out.fill(radio, index); err != nil {
		resp.Diagnostics.AddError("Reading the radio", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}

func (r *wifiRadioResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config wifiRadioModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.apply(ctx, &plan, &state, config.PasswordWO.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Configuring the radio", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *wifiRadioResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The radio's settings are kept",
		"Destroying airport_wifi_radio removes it from state and changes nothing on the base station.")
}

func (r *wifiRadioResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
