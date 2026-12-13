// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/netip"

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
	_ resource.Resource                = &networkResource{}
	_ resource.ResourceWithImportState = &networkResource{}
)

// NewNetworkResource returns airport_network.
func NewNetworkResource() resource.Resource { return &networkResource{} }

type networkResource struct{ client *acp.Client }

type networkModel struct {
	ID             types.String `tfsdk:"id"`
	RouterMode     types.String `tfsdk:"router_mode"`
	PortMapping    types.Bool   `tfsdk:"nat_pmp"`
	DHCPRangeStart types.String `tfsdk:"dhcp_range_start"`
	DHCPRangeEnd   types.String `tfsdk:"dhcp_range_end"`
	DHCPLeaseTime  types.Int64  `tfsdk:"dhcp_lease_time"`
}

// Router mode is two properties, raDS "Enable DHCP server" and raNA "Enable
// NAT", as node-acp names them; both read live. AirPort Utility 6.3.9 derives
// its Router Mode (bsRM) from them the same way: its handler at 0x1000c2adc
// (arm64e) reads both and sets bsRM to 0 for both on, 1 for DHCP alone, 2 for
// NAT alone and 3, Off (Bridge Mode), for neither. airport-utility reads the
// stored profile's bsRM or raTr instead, which on a base station without
// bsRM reports DHCP and NAT for one in bridge mode. naFl is "Enable NAT-PMP";
// dhBg, dhEn and dhLe are the DHCP server's range and lease time.
var networkProperties = []string{"raDS", "raNA", "naFl", "dhBg", "dhEn", "dhLe"}

var routerModes = map[[2]bool]string{
	{true, true}:   "dhcp-and-nat",
	{true, false}:  "dhcp-only",
	{false, true}:  "nat-only",
	{false, false}: "bridge",
}

func (r *networkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_network"
}

func (r *networkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "How the base station shares its connection: its router mode, NAT-PMP and DHCP server. " +
			"A base station has one; import it with any ID. Destroying it only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"router_mode": schema.StringAttribute{
				MarkdownDescription: "`dhcp-and-nat`, `dhcp-only`, `nat-only` or `bridge`, which AirPort Utility calls Off (Bridge Mode). " +
					"Read from whether its DHCP server (`raDS`) and NAT (`raNA`) are on.",
				Required:   true,
				Validators: []validator.String{stringvalidator.OneOf("dhcp-and-nat", "dhcp-only", "nat-only", "bridge")},
			},
			"nat_pmp": schema.BoolAttribute{
				MarkdownDescription: "Whether NAT-PMP is on (`naFl`). Kept in bridge mode, where without NAT it has no effect.",
				Required:            true,
			},
			"dhcp_range_start": schema.StringAttribute{
				MarkdownDescription: "The first IPv4 address its DHCP server leases (`dhBg`). Kept in bridge mode, where it is unused. Left as it is when unset.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:          []validator.String{ipv4Validator{}},
			},
			"dhcp_range_end": schema.StringAttribute{
				MarkdownDescription: "The last IPv4 address its DHCP server leases (`dhEn`). Kept in bridge mode, where it is unused. Left as it is when unset.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:          []validator.String{ipv4Validator{}},
			},
			"dhcp_lease_time": schema.Int64Attribute{
				MarkdownDescription: "Its DHCP leases' length, in seconds (`dhLe`). Left as it is when unset.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
		},
	}
}

func (r *networkResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *networkModel) fill(p acp.Properties) error {
	ds, err := p.Bool("raDS")
	if err != nil {
		return err
	}
	na, err := p.Bool("raNA")
	if err != nil {
		return err
	}
	portMapping, err := p.Uint32("naFl")
	if err != nil {
		return err
	}
	start, err := p.Addr("dhBg")
	if err != nil {
		return err
	}
	end, err := p.Addr("dhEn")
	if err != nil {
		return err
	}
	lease, err := p.Uint32("dhLe")
	if err != nil {
		return err
	}
	m.ID = types.StringValue("network")
	m.RouterMode = types.StringValue(routerModes[[2]bool{ds, na}])
	m.PortMapping = types.BoolValue(portMapping != 0)
	m.DHCPRangeStart = types.StringValue(start.String())
	m.DHCPRangeEnd = types.StringValue(end.String())
	m.DHCPLeaseTime = types.Int64Value(int64(lease))
	return nil
}

func (m *networkModel) dirty(state *networkModel) *acp.Dict {
	d := acp.NewDict()
	if state == nil || !m.RouterMode.Equal(state.RouterMode) {
		for bits, name := range routerModes {
			if name == m.RouterMode.ValueString() {
				d.Set("raDS", bits[0]).Set("raNA", bits[1])
			}
		}
	}
	if state == nil || !m.PortMapping.Equal(state.PortMapping) {
		v := 0
		if m.PortMapping.ValueBool() {
			v = 1
		}
		d.Set("naFl", acp.NewInt(uint64(v)))
	}
	// Addresses are written as text, as airport-utility's settings.py writes
	// dhBg and dhEn.
	if !m.DHCPRangeStart.IsUnknown() && (state == nil || !m.DHCPRangeStart.Equal(state.DHCPRangeStart)) {
		d.Set("dhBg", m.DHCPRangeStart.ValueString())
	}
	if !m.DHCPRangeEnd.IsUnknown() && (state == nil || !m.DHCPRangeEnd.Equal(state.DHCPRangeEnd)) {
		d.Set("dhEn", m.DHCPRangeEnd.ValueString())
	}
	if !m.DHCPLeaseTime.IsUnknown() && (state == nil || !m.DHCPLeaseTime.Equal(state.DHCPLeaseTime)) {
		d.Set("dhLe", acp.NewInt(uint64(m.DHCPLeaseTime.ValueInt64()))) //nolint:gosec // validated positive
	}
	return d
}

func (r *networkResource) apply(ctx context.Context, plan, state *networkModel) (*networkModel, error) {
	var props acp.Properties
	var err error
	if d := plan.dirty(state); d.Len() > 0 {
		props, err = write(ctx, r.client, d, networkProperties)
	} else {
		props, err = r.client.Read(ctx, networkProperties...)
	}
	if err != nil {
		return nil, err
	}
	var out networkModel
	return &out, out.fill(props)
}

func (r *networkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan networkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.client.Read(ctx, networkProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the network", err.Error())
		return
	}
	var state networkModel
	if err := state.fill(current); err != nil {
		resp.Diagnostics.AddError("Reading the network", err.Error())
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the network", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *networkResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	props, err := r.client.Read(ctx, networkProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the network", err.Error())
		return
	}
	var m networkModel
	if err := m.fill(props); err != nil {
		resp.Diagnostics.AddError("Reading the network", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *networkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state networkModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the network", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *networkResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The network's settings are kept",
		"Destroying airport_network removes it from state and changes nothing on the base station.")
}

func (r *networkResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// ipv4Validator accepts an IPv4 address in dotted form.
type ipv4Validator struct{}

func (ipv4Validator) Description(context.Context) string         { return "an IPv4 address" }
func (ipv4Validator) MarkdownDescription(context.Context) string { return "an IPv4 address" }

func (ipv4Validator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	a, err := netip.ParseAddr(req.ConfigValue.ValueString())
	if err != nil || !a.Is4() {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid IPv4 address",
			fmt.Sprintf("%q isn't an IPv4 address.", req.ConfigValue.ValueString()))
	}
}
