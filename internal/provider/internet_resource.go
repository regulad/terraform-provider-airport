// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

var (
	_ resource.Resource                = &internetResource{}
	_ resource.ResourceWithImportState = &internetResource{}
)

// NewInternetResource returns airport_internet.
func NewInternetResource() resource.Resource { return &internetResource{} }

type internetResource struct{ client *acp.Client }

type internetModel struct {
	ID             types.String `tfsdk:"id"`
	ConnectUsing   types.String `tfsdk:"connect_using"`
	DHCPClientID   types.String `tfsdk:"dhcp_client_id"`
	IPv4Address    types.String `tfsdk:"ipv4_address"`
	IPv4SubnetMask types.String `tfsdk:"ipv4_subnet_mask"`
	IPv4Router     types.String `tfsdk:"ipv4_router"`
	IPv6Address    types.String `tfsdk:"ipv6_address"`
}

// waCV is how the WAN port connects, as airport-utility's settings.py
// encodes it (CONNECT_USING_VALUES); waDC is the DHCP client ID. waIP, waSM
// and waRA are the WAN's IPv4 address, mask and router, and 6Wad its IPv6
// address: in DHCP they are whatever the lease gave.
var internetProperties = []string{"waCV", "waDC", "waIP", "waSM", "waRA", "6Wad"}

var connections = map[uint32]string{
	0x8300: "dhcp",
	0x8400: "static",
	0x8900: "pppoe",
	0x0900: "modem",
}

func (r *internetResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_internet"
}

func computedString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description,
		Computed:            true,
	}
}

func (r *internetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "How the base station's WAN port connects to the Internet. " +
			"A base station has one; import it with any ID. Destroying it only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"connect_using": schema.StringAttribute{
				MarkdownDescription: "How it connects, which AirPort Utility calls Connect Using (`waCV`): `dhcp`, its address from a DHCP server.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.OneOf("dhcp")},
			},
			"dhcp_client_id": schema.StringAttribute{
				MarkdownDescription: "The client ID its DHCP requests send (`waDC`); empty for none.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ipv4_address":     computedString("Its WAN IPv4 address (`waIP`), as its lease gave it."),
			"ipv4_subnet_mask": computedString("Its WAN IPv4 subnet mask (`waSM`)."),
			"ipv4_router":      computedString("Its WAN IPv4 router (`waRA`)."),
			"ipv6_address":     computedString("Its WAN IPv6 address (`6Wad`)."),
		},
	}
}

func (r *internetResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *internetModel) fill(p acp.Properties) error {
	cv, err := p.Uint32("waCV")
	if err != nil {
		return err
	}
	clientID, err := p.String("waDC")
	if err != nil {
		return err
	}
	conn, ok := connections[cv]
	if !ok {
		conn = "unknown"
	}
	m.ID = types.StringValue("internet")
	m.ConnectUsing = types.StringValue(conn)
	m.DHCPClientID = types.StringValue(clientID)
	for name, dst := range map[string]*types.String{"waIP": &m.IPv4Address, "waSM": &m.IPv4SubnetMask, "waRA": &m.IPv4Router, "6Wad": &m.IPv6Address} {
		a, err := p.Addr(name)
		if err != nil {
			return err
		}
		*dst = types.StringValue(a.String())
	}
	return nil
}

func (m *internetModel) dirty(state *internetModel) *acp.Dict {
	d := acp.NewDict()
	if state == nil || !m.ConnectUsing.Equal(state.ConnectUsing) {
		for cv, name := range connections {
			if name == m.ConnectUsing.ValueString() {
				d.Set("waCV", acp.NewInt(uint64(cv)))
			}
		}
	}
	if !m.DHCPClientID.IsUnknown() && (state == nil || !m.DHCPClientID.Equal(state.DHCPClientID)) {
		d.Set("waDC", m.DHCPClientID.ValueString())
	}
	return d
}

func (r *internetResource) apply(ctx context.Context, plan, state *internetModel) (*internetModel, error) {
	var props acp.Properties
	var err error
	if d := plan.dirty(state); d.Len() > 0 {
		props, err = write(ctx, r.client, d, internetProperties)
	} else {
		props, err = r.client.Read(ctx, internetProperties...)
	}
	if err != nil {
		return nil, err
	}
	var out internetModel
	return &out, out.fill(props)
}

func (r *internetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan internetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.client.Read(ctx, internetProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the Internet connection", err.Error())
		return
	}
	var state internetModel
	if err := state.fill(current); err != nil {
		resp.Diagnostics.AddError("Reading the Internet connection", err.Error())
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the Internet connection", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *internetResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	props, err := r.client.Read(ctx, internetProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the Internet connection", err.Error())
		return
	}
	var m internetModel
	if err := m.fill(props); err != nil {
		resp.Diagnostics.AddError("Reading the Internet connection", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *internetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state internetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the Internet connection", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *internetResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The Internet connection's settings are kept",
		"Destroying airport_internet removes it from state and changes nothing on the base station.")
}

func (r *internetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
