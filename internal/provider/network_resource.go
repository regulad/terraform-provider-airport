// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type networkModel struct {
	ID                types.String `tfsdk:"id"`
	RouterMode        types.String `tfsdk:"router_mode"`
	AccessControl     types.Bool   `tfsdk:"access_control_enabled"`
	BlockIncomingIPv6 types.Bool   `tfsdk:"block_incoming_ipv6"`
	AllowTeredo       types.Bool   `tfsdk:"allow_teredo"`
	AllowIPSec        types.Bool   `tfsdk:"allow_incoming_ipsec"`
	IGMPSnooping      types.Bool   `tfsdk:"igmp_snooping"`
}

// Router mode is two settings, raDS (AirPort Utility's Provide Addresses) and
// raNA (NAT Service). AirPort Utility 6.3.9 derives its Router Mode (bsRM)
// from them the same way: its handler at 0x1000c2adc (arm64e) reads both and
// sets bsRM to 0 for both on, 1 for DHCP alone, 2 for NAT alone and 3, Off
// (Bridge Mode), for neither.
var routerModes = map[[2]bool]string{
	{true, true}:   "dhcp-and-nat",
	{true, false}:  "dhcp-only",
	{false, true}:  "nat-only",
	{false, false}: "bridge",
}

// NewNetworkResource returns airport_network: AirPort Utility's Network tab
// and its Network Options, as it shows them in bridge mode.
func NewNetworkResource() resource.Resource {
	return &singleton[networkModel]{
		name: "network",
		what: "the network",
		schema: schema.Schema{
			MarkdownDescription: "How the base station shares its connection, AirPort Utility's Network tab and its Network Options " +
				"in bridge mode. A base station has one; import it with any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"router_mode": schema.StringAttribute{
					MarkdownDescription: "`dhcp-and-nat`, `dhcp-only`, `nat-only` or `bridge`, AirPort Utility's Off (Bridge Mode). " +
						"Its two settings are Provide Addresses (`raDS`) and NAT Service (`raNA`). Only `bridge` is supported: " +
						"functionality outside bridge mode is not implemented.",
					Required:   true,
					Validators: []validator.String{stringvalidator.OneOf("dhcp-and-nat", "dhcp-only", "nat-only", "bridge")},
				},
				"access_control_enabled": requiredBool("Enable Access Control (each radio's `acEn`)."),
				"block_incoming_ipv6":    requiredBool("Block incoming IPv6 connections (`6sfw`)."),
				"allow_teredo":           requiredBool("Allow Teredo tunnels (`6trd`)."),
				"allow_incoming_ipsec":   requiredBool("Allow incoming IPSec authentication (`6sec`)."),
				"igmp_snooping":          requiredBool("Enable IGMP Snooping (`IGMP`)."),
			},
		},
		read:    readNetwork,
		changes: networkChanges,
	}
}

func readNetwork(cfg *acp.Config, _ *networkModel) (*networkModel, error) {
	radios, err := cfg.Radios()
	if err != nil {
		return nil, err
	}
	access := len(radios) > 0
	for _, r := range radios {
		access = access && dictBool(r, "acEn")
	}
	return &networkModel{
		ID:                types.StringValue("network"),
		RouterMode:        types.StringValue(routerModes[[2]bool{profBool(cfg, "raDS"), profBool(cfg, "raNA")}]),
		AccessControl:     types.BoolValue(access),
		BlockIncomingIPv6: types.BoolValue(profBool(cfg, "6sfw")),
		AllowTeredo:       types.BoolValue(profBool(cfg, "6trd")),
		AllowIPSec:        types.BoolValue(profBool(cfg, "6sec")),
		IGMPSnooping:      types.BoolValue(profBool(cfg, "IGMP")),
	}, nil
}

func networkChanges(cfg *acp.Config, plan, state, _ *networkModel) (*acp.Changes, error) {
	ch := acp.NewChanges()
	if !plan.RouterMode.Equal(state.RouterMode) {
		for bits, name := range routerModes {
			if name == plan.RouterMode.ValueString() {
				ch.Set("raDS", bits[0]).Set("raNA", bits[1])
			}
		}
	}
	if !plan.AccessControl.Equal(state.AccessControl) {
		radios, err := cfg.Radios()
		if err != nil {
			return nil, err
		}
		for i := range radios {
			ch.SetRadio(i, "acEn", plan.AccessControl.ValueBool())
		}
	}
	setBool(ch, "6sfw", plan.BlockIncomingIPv6, state.BlockIncomingIPv6)
	setBool(ch, "6trd", plan.AllowTeredo, state.AllowTeredo)
	setBool(ch, "6sec", plan.AllowIPSec, state.AllowIPSec)
	setBool(ch, "IGMP", plan.IGMPSnooping, state.IGMPSnooping)
	return ch, nil
}
