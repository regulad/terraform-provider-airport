// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type internetModel struct {
	ID                    types.String `tfsdk:"id"`
	ConnectUsing          types.String `tfsdk:"connect_using"`
	IPv4Address           types.String `tfsdk:"ipv4_address"`
	IPv4SubnetMask        types.String `tfsdk:"ipv4_subnet_mask"`
	IPv4Router            types.String `tfsdk:"ipv4_router"`
	DNSServers            types.List   `tfsdk:"dns_servers"`
	DomainName            types.String `tfsdk:"domain_name"`
	DHCPClientID          types.String `tfsdk:"dhcp_client_id"`
	EthernetWANPort       types.String `tfsdk:"ethernet_wan_port"`
	IPv6Configure         types.String `tfsdk:"ipv6_configure"`
	IPv6Mode              types.String `tfsdk:"ipv6_mode"`
	IPv6WANAddress        types.String `tfsdk:"ipv6_wan_address"`
	IPv6DefaultRoute      types.String `tfsdk:"ipv6_default_route"`
	IPv6Prefix            types.String `tfsdk:"ipv6_delegated_prefix"`
	IPv6LANAddress        types.String `tfsdk:"ipv6_lan_address"`
	IPv6DNSServers        types.List   `tfsdk:"ipv6_dns_servers"`
	PPPoEAccount          types.String `tfsdk:"pppoe_account_name"`
	PPPoEPassword         types.String `tfsdk:"pppoe_password_wo"`
	PPPoEPasswordVer      types.Int64  `tfsdk:"pppoe_password_wo_version"`
	PPPoEServiceName      types.String `tfsdk:"pppoe_service_name"`
	PPPoEConnection       types.String `tfsdk:"pppoe_connection"`
	GlobalHostEnabled     types.Bool   `tfsdk:"global_hostname_enabled"`
	GlobalHostname        types.String `tfsdk:"global_hostname"`
	GlobalHostUser        types.String `tfsdk:"global_hostname_user"`
	GlobalHostPassword    types.String `tfsdk:"global_hostname_password_wo"`
	GlobalHostPasswordVer types.Int64  `tfsdk:"global_hostname_password_wo_version"`
	CurrentIPv4           types.String `tfsdk:"current_ipv4_address"`
	CurrentMask           types.String `tfsdk:"current_ipv4_subnet_mask"`
	CurrentRouter         types.String `tfsdk:"current_ipv4_router"`
	CurrentIPv6           types.String `tfsdk:"current_ipv6_address"`
}

// waCV is how the WAN port connects (airport-utility's CONNECT_USING_VALUES),
// which AirPort Utility shows as Connect Using.
var connections = map[int64]string{0x8300: "dhcp", 0x8400: "static", 0x8900: "pppoe"}

// waSD is the Ethernet WAN port's speed and duplex; the names follow AirPort
// Utility's labels (waSD.<n>).
var wanPortModes = map[int64]string{
	0: "automatic", 2: "10-half", 3: "10-full", 5: "100-half", 6: "100-full", 8: "1000-half", 9: "1000-full", 15: "disabled",
}

// 6cfg is the IPv6 mode, by AirPort Utility's labels (6cfg.<n>). Its Internet
// Options show 5 as IPv6 Mode Native with IPv6 Connection Sharing on.
var ipv6Modes = map[int64]string{0: "link-local-only", 1: "host", 3: "tunnel", 5: "router"}

// PPPoE's Connection, as airport-utility's PPPOE_CONNECTION_VALUES sets it.
var pppoeConnections = []string{"always-on", "automatic", "manual"}

var internetLive = []string{"waIP", "waSM", "waRA", "6Wad"}

// keyFor returns the setting's value for a name; validators keep names to
// those the table holds.
func keyFor(m map[int64]string, want string) int64 {
	for k, v := range m {
		if v == want {
			return k
		}
	}
	return 0
}

func nameFor(m map[int64]string, k int64) string {
	if v, ok := m[k]; ok {
		return v
	}
	return "unknown-" + strconv.FormatInt(k, 10)
}

func optionalString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Optional: true}
}

func computedString(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Computed: true}
}

func addressList(description string) schema.ListAttribute {
	return schema.ListAttribute{
		MarkdownDescription: description,
		ElementType:         types.StringType,
		Optional:            true,
		Validators:          []validator.List{listvalidator.SizeBetween(1, 2)},
	}
}

func writeOnlyPassword(description string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description, Optional: true, WriteOnly: true, Sensitive: true}
}

func versionAttribute(of string) schema.Int64Attribute {
	return schema.Int64Attribute{MarkdownDescription: "Change it to write `" + of + "`.", Optional: true}
}

// NewInternetResource returns airport_internet: AirPort Utility's Internet
// tab and its Internet Options.
func NewInternetResource() resource.Resource {
	return &singleton[internetModel]{
		name:      "internet",
		what:      "the Internet connection",
		liveNames: internetLive,
		schema: schema.Schema{
			MarkdownDescription: "How the base station's WAN port connects, AirPort Utility's Internet tab and its Internet Options. " +
				"A base station has one; import it with any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"connect_using": schema.StringAttribute{
					MarkdownDescription: "How it connects (`waCV`): `dhcp`, `static` or `pppoe`.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.OneOf("dhcp", "static", "pppoe")},
				},
				"ipv4_address":     modeBoundString("Its static IPv4 address (`waIP`).", "static"),
				"ipv4_subnet_mask": modeBoundString("Its static subnet mask (`waSM`).", "static"),
				"ipv4_router":      modeBoundString("Its static router (`waRA`).", "static"),
				"dns_servers":      addressList("One or two IPv4 DNS servers (`waD1`, `waD2`), in place of those DHCP or PPPoE gives."),
				"domain_name":      optionalString("Its domain name (`waDN`)."),
				"dhcp_client_id":   optionalString("The client ID its DHCP requests send (`waDC`)."),
				"ethernet_wan_port": schema.StringAttribute{
					MarkdownDescription: "The Ethernet WAN port's speed and duplex (`waSD`): `automatic`, `10-half`, `10-full`, `100-half`, " +
						"`100-full`, `1000-half`, `1000-full` or `disabled`.",
					Required:   true,
					Validators: []validator.String{stringvalidator.OneOf("automatic", "10-half", "10-full", "100-half", "100-full", "1000-half", "1000-full", "disabled")},
				},
				"ipv6_configure": schema.StringAttribute{
					MarkdownDescription: "Configure IPv6 (`6aut`): `automatically` or `manually`.",
					Required:            true,
					Validators:          []validator.String{stringvalidator.OneOf("automatically", "manually")},
				},
				"ipv6_mode": schema.StringAttribute{
					MarkdownDescription: "The IPv6 mode (`6cfg`), by AirPort Utility's labels: `link-local-only`, `host`, `tunnel` or `router`. " +
						"Its Internet Options show `router` as IPv6 Mode Native with IPv6 Connection Sharing on.",
					Required:   true,
					Validators: []validator.String{stringvalidator.OneOf("link-local-only", "host", "tunnel", "router")},
				},
				"ipv6_wan_address":          modeBoundString("Its IPv6 WAN address (`6Wad`).", "manually"),
				"ipv6_default_route":        modeBoundString("Its IPv6 default route (`6Wgw`).", "manually"),
				"ipv6_delegated_prefix":     modeBoundString("Its delegated IPv6 prefix as `address/length` (`6PDa`, `6PDl`).", "manually"),
				"ipv6_lan_address":          modeBoundString("Its IPv6 LAN address (`6Lad`).", "manually"),
				"ipv6_dns_servers":          addressList("One or two IPv6 DNS servers (`6NS1`, `6NS2`)."),
				"pppoe_account_name":        optionalString("The PPPoE account name (`peUN`)."),
				"pppoe_password_wo":         writeOnlyPassword("The PPPoE password (`pePW`). Write-only: written when `pppoe_password_wo_version` changes."),
				"pppoe_password_wo_version": versionAttribute("pppoe_password_wo"),
				"pppoe_service_name":        optionalString("The PPPoE service name (`peSN`)."),
				"pppoe_connection": schema.StringAttribute{
					MarkdownDescription: "When PPPoE connects (`peAC`, `peSC`): `always-on`, `automatic` or `manual`." + modeBound("pppoe"),
					Optional:            true,
					Computed:            true,
					Validators:          []validator.String{stringvalidator.OneOf(pppoeConnections...)},
				},
				"global_hostname_enabled": schema.BoolAttribute{
					MarkdownDescription: "Use dynamic global hostname (`wbEn`).",
					Required:            true,
				},
				"global_hostname":                     optionalString("The dynamic global hostname (`wbHN`)."),
				"global_hostname_user":                optionalString("The dynamic global hostname's user (`wbHU`)."),
				"global_hostname_password_wo":         writeOnlyPassword("The dynamic global hostname's password (`wbHP`). Write-only."),
				"global_hostname_password_wo_version": versionAttribute("global_hostname_password_wo"),
				"current_ipv4_address":                computedString("Its WAN IPv4 address in use (`waIP`)."),
				"current_ipv4_subnet_mask":            computedString("Its WAN subnet mask in use (`waSM`)."),
				"current_ipv4_router":                 computedString("Its WAN router in use (`waRA`)."),
				"current_ipv6_address":                computedString("Its WAN IPv6 address in use (`6Wad`)."),
			},
		},
		read:       readInternet,
		changes:    internetChanges,
		validate:   validateInternet,
		modifyPlan: internetPlan,
	}
}

// modeBound ends the description of a setting that applies in one mode.
func modeBound(mode string) string {
	return " Only with `" + mode + "`: null otherwise, when it can't be set. Left as it is when unset."
}

func modeBoundString(description, mode string) schema.StringAttribute {
	return schema.StringAttribute{MarkdownDescription: description + modeBound(mode), Optional: true, Computed: true}
}

func validateInternet(config *internetModel, diags *diag.Diagnostics) {
	if !config.ConnectUsing.IsUnknown() {
		onlyWhen(diags, config.ConnectUsing.ValueString() == "static", "with connect_using = \"static\"", map[string]attr.Value{
			"ipv4_address": config.IPv4Address, "ipv4_subnet_mask": config.IPv4SubnetMask, "ipv4_router": config.IPv4Router,
		})
		onlyWhen(diags, config.ConnectUsing.ValueString() == "pppoe", "with connect_using = \"pppoe\"", map[string]attr.Value{
			"pppoe_connection": config.PPPoEConnection,
		})
	}
	if !config.IPv6Configure.IsUnknown() {
		onlyWhen(diags, config.IPv6Configure.ValueString() == "manually", "with ipv6_configure = \"manually\"", map[string]attr.Value{
			"ipv6_wan_address": config.IPv6WANAddress, "ipv6_default_route": config.IPv6DefaultRoute,
			"ipv6_delegated_prefix": config.IPv6Prefix, "ipv6_lan_address": config.IPv6LANAddress,
		})
	}
}

// internetPlan plans the settings that apply with one way of connecting or
// configuring IPv6, as networkPlan does the router-only ones.
func internetPlan(plan, state *internetModel) {
	if state == nil {
		state = &internetModel{}
	}
	sn := types.StringNull()
	if !plan.ConnectUsing.IsUnknown() {
		static := plan.ConnectUsing.ValueString() == "static"
		planModeBound(&plan.IPv4Address, state.IPv4Address, sn, static)
		planModeBound(&plan.IPv4SubnetMask, state.IPv4SubnetMask, sn, static)
		planModeBound(&plan.IPv4Router, state.IPv4Router, sn, static)
		planModeBound(&plan.PPPoEConnection, state.PPPoEConnection, sn, plan.ConnectUsing.ValueString() == "pppoe")
	}
	if !plan.IPv6Configure.IsUnknown() {
		manual := plan.IPv6Configure.ValueString() == "manually"
		planModeBound(&plan.IPv6WANAddress, state.IPv6WANAddress, sn, manual)
		planModeBound(&plan.IPv6DefaultRoute, state.IPv6DefaultRoute, sn, manual)
		planModeBound(&plan.IPv6Prefix, state.IPv6Prefix, sn, manual)
		planModeBound(&plan.IPv6LANAddress, state.IPv6LANAddress, sn, manual)
	}
}

func addrList(addrs ...string) types.List {
	var vals []attr.Value
	for _, a := range addrs {
		if v := addrOrNull(a); !v.IsNull() {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return types.ListNull(types.StringType)
	}
	return types.ListValueMust(types.StringType, vals)
}

func nonEmpty(s string) types.String {
	if s == "" {
		return types.StringNull()
	}
	return types.StringValue(s)
}

func readInternet(cfg *acp.Config, prior *internetModel) (*internetModel, error) {
	conn := nameFor(connections, profInt(cfg, "waCV"))
	m := &internetModel{
		ID:                    types.StringValue("internet"),
		ConnectUsing:          types.StringValue(conn),
		IPv4Address:           types.StringNull(),
		IPv4SubnetMask:        types.StringNull(),
		IPv4Router:            types.StringNull(),
		DNSServers:            addrList(profString(cfg, "waD1"), profString(cfg, "waD2")),
		DomainName:            nonEmpty(profString(cfg, "waDN")),
		DHCPClientID:          nonEmpty(profString(cfg, "waDC")),
		EthernetWANPort:       types.StringValue(nameFor(wanPortModes, profInt(cfg, "waSD"))),
		IPv6Mode:              types.StringValue(nameFor(ipv6Modes, profInt(cfg, "6cfg"))),
		IPv6WANAddress:        types.StringNull(),
		IPv6DefaultRoute:      types.StringNull(),
		IPv6Prefix:            types.StringNull(),
		IPv6LANAddress:        types.StringNull(),
		IPv6DNSServers:        addrList(profString(cfg, "6NS1"), profString(cfg, "6NS2")),
		PPPoEAccount:          nonEmpty(profString(cfg, "peUN")),
		PPPoEPassword:         types.StringNull(),
		PPPoEPasswordVer:      prior.PPPoEPasswordVer,
		PPPoEServiceName:      nonEmpty(profString(cfg, "peSN")),
		PPPoEConnection:       types.StringNull(),
		GlobalHostEnabled:     types.BoolValue(profBool(cfg, "wbEn")),
		GlobalHostname:        nonEmpty(profString(cfg, "wbHN")),
		GlobalHostUser:        nonEmpty(profString(cfg, "wbHU")),
		GlobalHostPassword:    types.StringNull(),
		GlobalHostPasswordVer: prior.GlobalHostPasswordVer,
		CurrentIPv4:           liveAddr(cfg, "waIP"),
		CurrentMask:           liveAddr(cfg, "waSM"),
		CurrentRouter:         liveAddr(cfg, "waRA"),
		CurrentIPv6:           liveAddr(cfg, "6Wad"),
	}
	if conn == "static" {
		m.IPv4Address = addrOrNull(profString(cfg, "waIP"))
		m.IPv4SubnetMask = addrOrNull(profString(cfg, "waSM"))
		m.IPv4Router = addrOrNull(profString(cfg, "waRA"))
	}
	if conn == "pppoe" {
		ac, sc := profBool(cfg, "peAC"), profBool(cfg, "peSC")
		switch {
		case ac && sc:
			m.PPPoEConnection = types.StringValue("always-on")
		case ac:
			m.PPPoEConnection = types.StringValue("automatic")
		default:
			m.PPPoEConnection = types.StringValue("manual")
		}
	}
	if profBool(cfg, "6aut") {
		m.IPv6Configure = types.StringValue("automatically")
	} else {
		m.IPv6Configure = types.StringValue("manually")
		m.IPv6WANAddress = addrOrNull(profString(cfg, "6Wad"))
		m.IPv6DefaultRoute = addrOrNull(profString(cfg, "6Wgw"))
		m.IPv6LANAddress = addrOrNull(profString(cfg, "6Lad"))
		if p := addrOrNull(profString(cfg, "6PDa")); !p.IsNull() {
			m.IPv6Prefix = types.StringValue(fmt.Sprintf("%s/%d", p.ValueString(), profInt(cfg, "6PDl")))
		}
	}
	return m, nil
}

// listAddrs returns a list attribute's addresses, padded with unset ones to n.
func listAddrs(l types.List, n int, v6 bool) ([]string, error) {
	var out []string
	if !l.IsNull() && !l.IsUnknown() {
		if d := l.ElementsAs(context.Background(), &out, false); d.HasError() {
			return nil, errors.New("reading an address list")
		}
	}
	for i, a := range out {
		p, err := netip.ParseAddr(a)
		if err != nil || p.Is6() != v6 {
			return nil, fmt.Errorf("%q isn't an address of the right family", a)
		}
		out[i] = p.String()
	}
	for len(out) < n {
		out = append(out, unsetAddr(v6))
	}
	return out, nil
}

// setAddr writes an address setting the plan changes; unknown, which an
// unset mode-bound setting is, leaves it as stored.
func setAddr(ch *acp.Changes, key string, plan, state types.String, v6 bool) {
	if plan.IsUnknown() || plan.Equal(state) {
		return
	}
	v := unsetAddr(v6)
	if !plan.IsNull() {
		v = plan.ValueString()
	}
	ch.Set(key, v)
}

func setString(ch *acp.Changes, key string, plan, state types.String) {
	if !plan.Equal(state) {
		ch.Set(key, plan.ValueString())
	}
}

func setPassword(ch *acp.Changes, key string, version, stateVersion types.Int64, value types.String) error {
	if version.IsNull() || version.Equal(stateVersion) {
		return nil
	}
	if value.ValueString() == "" {
		return fmt.Errorf("set the password to write %s", key)
	}
	ch.Set(key, value.ValueString())
	return nil
}

func setChoice(ch *acp.Changes, key string, table map[int64]string, plan, state types.String) {
	if !plan.Equal(state) {
		v := keyFor(table, plan.ValueString())
		ch.Set(key, acp.NewInt(uint64(v))) //nolint:gosec // small constants
	}
}

func internetChanges(_ *acp.Config, plan, state, config *internetModel) (*acp.Changes, error) {
	ch := acp.NewChanges()
	setChoice(ch, "waCV", connections, plan.ConnectUsing, state.ConnectUsing)
	if plan.ConnectUsing.ValueString() == "static" {
		setAddr(ch, "waIP", plan.IPv4Address, state.IPv4Address, false)
		setAddr(ch, "waSM", plan.IPv4SubnetMask, state.IPv4SubnetMask, false)
		setAddr(ch, "waRA", plan.IPv4Router, state.IPv4Router, false)
	}
	if !plan.DNSServers.Equal(state.DNSServers) {
		dns, err := listAddrs(plan.DNSServers, 2, false)
		if err != nil {
			return nil, err
		}
		ch.Set("waD1", dns[0]).Set("waD2", dns[1])
	}
	setString(ch, "waDN", plan.DomainName, state.DomainName)
	setString(ch, "waDC", plan.DHCPClientID, state.DHCPClientID)
	setChoice(ch, "waSD", wanPortModes, plan.EthernetWANPort, state.EthernetWANPort)
	if !plan.IPv6Configure.Equal(state.IPv6Configure) {
		ch.Set("6aut", plan.IPv6Configure.ValueString() == "automatically")
	}
	setChoice(ch, "6cfg", ipv6Modes, plan.IPv6Mode, state.IPv6Mode)
	if plan.IPv6Configure.ValueString() == "manually" {
		setAddr(ch, "6Wad", plan.IPv6WANAddress, state.IPv6WANAddress, true)
		setAddr(ch, "6Wgw", plan.IPv6DefaultRoute, state.IPv6DefaultRoute, true)
		setAddr(ch, "6Lad", plan.IPv6LANAddress, state.IPv6LANAddress, true)
		if !plan.IPv6Prefix.IsUnknown() && !plan.IPv6Prefix.Equal(state.IPv6Prefix) {
			addr, length := "::", 0
			if !plan.IPv6Prefix.IsNull() {
				p, err := netip.ParsePrefix(plan.IPv6Prefix.ValueString())
				if err != nil || !p.Addr().Is6() {
					return nil, fmt.Errorf("ipv6_delegated_prefix %q isn't an IPv6 prefix", plan.IPv6Prefix.ValueString())
				}
				addr, length = p.Addr().String(), p.Bits()
			}
			ch.Set("6PDa", addr).Set("6PDl", acp.NewInt(uint64(length))) //nolint:gosec // 0-128
		}
	}
	if !plan.IPv6DNSServers.Equal(state.IPv6DNSServers) {
		dns, err := listAddrs(plan.IPv6DNSServers, 2, true)
		if err != nil {
			return nil, err
		}
		ch.Set("6NS1", dns[0]).Set("6NS2", dns[1])
	}
	setString(ch, "peUN", plan.PPPoEAccount, state.PPPoEAccount)
	setString(ch, "peSN", plan.PPPoEServiceName, state.PPPoEServiceName)
	if err := setPassword(ch, "pePW", plan.PPPoEPasswordVer, state.PPPoEPasswordVer, config.PPPoEPassword); err != nil {
		return nil, err
	}
	if !plan.PPPoEConnection.IsNull() && !plan.PPPoEConnection.IsUnknown() && !plan.PPPoEConnection.Equal(state.PPPoEConnection) {
		switch plan.PPPoEConnection.ValueString() {
		case "always-on":
			ch.Set("peAC", true).Set("peSC", true).Set("peID", acp.NewInt(0))
		case "automatic":
			ch.Set("peAC", true).Set("peSC", false)
		default:
			ch.Set("peAC", false).Set("peSC", false)
		}
	}
	if !plan.GlobalHostEnabled.Equal(state.GlobalHostEnabled) {
		ch.Set("wbEn", plan.GlobalHostEnabled.ValueBool())
	}
	setString(ch, "wbHN", plan.GlobalHostname, state.GlobalHostname)
	setString(ch, "wbHU", plan.GlobalHostUser, state.GlobalHostUser)
	if err := setPassword(ch, "wbHP", plan.GlobalHostPasswordVer, state.GlobalHostPasswordVer, config.GlobalHostPassword); err != nil {
		return nil, err
	}
	return ch, nil
}
