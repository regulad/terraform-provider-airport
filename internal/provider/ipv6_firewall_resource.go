// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type ipv6FirewallModel struct {
	ID    types.String       `tfsdk:"id"`
	Rules []ipv6FirewallRule `tfsdk:"rules"`
}

type ipv6FirewallRule struct {
	Description types.String `tfsdk:"description"`
	Host        types.String `tfsdk:"host"`
	AllowAll    types.Bool   `tfsdk:"allow_all"`
	TCPPorts    types.String `tfsdk:"tcp_ports"`
	UDPPorts    types.String `tfsdk:"udp_ports"`
}

// NewIPv6FirewallResource returns airport_ipv6_firewall: the IPv6 firewall
// entries AirPort Utility edits on its Network tab.
func NewIPv6FirewallResource() resource.Resource {
	return &singleton[ipv6FirewallModel]{
		name: "ipv6_firewall",
		what: "the IPv6 firewall",
		schema: schema.Schema{
			MarkdownDescription: "The incoming IPv6 connections the base station admits to hosts on its network (`6fwl`), " +
				"in order. They matter while it blocks incoming IPv6 connections (`airport_network`'s `block_incoming_ipv6`). " +
				"The list is the whole of them: entries it leaves out are removed. A base station has one list; import it with " +
				"any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"rules": schema.ListNestedAttribute{
					MarkdownDescription: "The entries, one per host.",
					Required:            true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"description": optionalString("Its description (`description`)."),
							"host": schema.StringAttribute{
								MarkdownDescription: "The host's IPv6 address (`host`).",
								Required:            true,
								Validators:          []validator.String{addressValidator{v6: true}},
							},
							"allow_all": schema.BoolAttribute{
								MarkdownDescription: "Admit every incoming connection to the host (`allowAll`). Defaults to `false`.",
								Optional:            true,
								Computed:            true,
								Default:             booldefault.StaticBool(false),
							},
							"tcp_ports": optionalString("The TCP ports admitted, as the base station stores them: a port such as " +
								"`8443` or a range such as `60000-60001` (`tcpPorts`)."),
							"udp_ports": optionalString("The UDP ports admitted, written as `tcp_ports` is (`udpPorts`)."),
						},
					},
				},
			},
		},
		read:    readIPv6Firewall,
		changes: ipv6FirewallChanges,
	}
}

func readIPv6Firewall(cfg *acp.Config, _ *ipv6FirewallModel) (*ipv6FirewallModel, error) {
	_, entries, err := storedList(cfg, "6fwl", "entries")
	if err != nil {
		return nil, err
	}
	m := &ipv6FirewallModel{ID: types.StringValue("ipv6_firewall"), Rules: []ipv6FirewallRule{}}
	for _, e := range entries {
		m.Rules = append(m.Rules, ipv6FirewallRule{
			Description: nonEmpty(dictString(e, "description")),
			Host:        types.StringValue(dictString(e, "host")),
			AllowAll:    types.BoolValue(dictBool(e, "allowAll")),
			TCPPorts:    nonEmpty(dictString(e, "tcpPorts")),
			UDPPorts:    nonEmpty(dictString(e, "udpPorts")),
		})
	}
	return m, nil
}

func ipv6FirewallChanges(cfg *acp.Config, plan, state, _ *ipv6FirewallModel) (*acp.Changes, error) {
	ch := acp.NewChanges()
	if reflect.DeepEqual(plan.Rules, state.Rules) {
		return ch, nil
	}
	setting, stored, err := storedList(cfg, "6fwl", "entries")
	if err != nil {
		return nil, err
	}
	taken := map[int]bool{}
	entries := make([]any, 0, len(plan.Rules))
	for _, r := range plan.Rules {
		host := r.Host.ValueString()
		e := entryFor(stored, taken, func(d *acp.Dict) bool { return dictString(d, "host") == host })
		e.Set("allowAll", r.AllowAll.ValueBool()).
			Set("description", orEmpty(r.Description)).
			Set("host", host).
			Set("tcpPorts", orEmpty(r.TCPPorts)).
			Set("udpPorts", orEmpty(r.UDPPorts))
		entries = append(entries, e)
	}
	ch.Set("6fwl", setting.Set("entries", entries))
	return ch, nil
}
