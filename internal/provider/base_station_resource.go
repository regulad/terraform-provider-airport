// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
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
	_ resource.Resource                = &baseStationResource{}
	_ resource.ResourceWithImportState = &baseStationResource{}
)

// NewBaseStationResource returns airport_base_station.
func NewBaseStationResource() resource.Resource { return &baseStationResource{} }

type baseStationResource struct{ client *acp.Client }

type baseStationModel struct {
	ID                     types.String `tfsdk:"id"`
	Name                   types.String `tfsdk:"name"`
	NTPServer              types.String `tfsdk:"ntp_server"`
	SyslogLevel            types.Int64  `tfsdk:"syslog_level"`
	FirmwareUpdateCheck    types.Bool   `tfsdk:"firmware_update_check"`
	FirmwareUpdateInterval types.Int64  `tfsdk:"firmware_update_interval"`
}

// The properties airport_base_station reads, as node-acp names them: syNm
// "Device name", ntSV "NTP Server Hostname", slvl "System log level", SUEn
// "Check for firmware update" and SUFq "Update frequency", in seconds.
var baseStationProperties = []string{"syNm", "ntSV", "slvl", "SUEn", "SUFq"}

func (r *baseStationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_base_station"
}

func (r *baseStationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The base station's own settings: its name, NTP server, logging, and firmware update check. " +
			"A base station has one; import it with any ID. Destroying it only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The base station's name (`syNm`).",
				Required:            true,
			},
			"ntp_server": schema.StringAttribute{
				MarkdownDescription: "The host name of the NTP server it sets its clock from (`ntSV`).",
				Required:            true,
			},
			"syslog_level": schema.Int64Attribute{
				MarkdownDescription: "The level of the messages it logs, 0 to 7 (`slvl`).",
				Required:            true,
				Validators:          []validator.Int64{int64validator.Between(0, 7)},
			},
			"firmware_update_check": schema.BoolAttribute{
				MarkdownDescription: "Whether it checks for firmware updates (`SUEn`).",
				Required:            true,
			},
			"firmware_update_interval": schema.Int64Attribute{
				MarkdownDescription: "How often it checks, in seconds (`SUFq`).",
				Required:            true,
				Validators:          []validator.Int64{int64validator.AtLeast(1)},
			},
		},
	}
}

func (r *baseStationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (m *baseStationModel) fill(p acp.Properties) error {
	name, err := p.String("syNm")
	if err != nil {
		return err
	}
	ntp, err := p.String("ntSV")
	if err != nil {
		return err
	}
	level, err := p.Uint32("slvl")
	if err != nil {
		return err
	}
	check, err := p.Bool("SUEn")
	if err != nil {
		return err
	}
	interval, err := p.Uint32("SUFq")
	if err != nil {
		return err
	}
	m.ID = types.StringValue("base_station")
	m.Name = types.StringValue(name)
	m.NTPServer = types.StringValue(ntp)
	m.SyslogLevel = types.Int64Value(int64(level))
	m.FirmwareUpdateCheck = types.BoolValue(check)
	m.FirmwareUpdateInterval = types.Int64Value(int64(interval))
	return nil
}

// dirty returns the settings in plan that differ from state, or every
// setting when state is nil.
func (m *baseStationModel) dirty(state *baseStationModel) *acp.Dict {
	d := acp.NewDict()
	if state == nil || !m.Name.Equal(state.Name) {
		d.Set("syNm", m.Name.ValueString())
	}
	if state == nil || !m.NTPServer.Equal(state.NTPServer) {
		d.Set("ntSV", m.NTPServer.ValueString())
	}
	if state == nil || !m.SyslogLevel.Equal(state.SyslogLevel) {
		d.Set("slvl", acp.NewInt(uint64(m.SyslogLevel.ValueInt64()))) //nolint:gosec // validated to 0-7
	}
	if state == nil || !m.FirmwareUpdateCheck.Equal(state.FirmwareUpdateCheck) {
		d.Set("SUEn", m.FirmwareUpdateCheck.ValueBool())
	}
	if state == nil || !m.FirmwareUpdateInterval.Equal(state.FirmwareUpdateInterval) {
		d.Set("SUFq", acp.NewInt(uint64(m.FirmwareUpdateInterval.ValueInt64()))) //nolint:gosec // validated positive
	}
	return d
}

func (r *baseStationResource) apply(ctx context.Context, plan, state *baseStationModel) (*baseStationModel, error) {
	var out baseStationModel
	var props acp.Properties
	var err error
	if d := plan.dirty(state); d.Len() > 0 {
		props, err = write(ctx, r.client, d, baseStationProperties)
	} else {
		props, err = r.client.Read(ctx, baseStationProperties...)
	}
	if err != nil {
		return nil, err
	}
	return &out, out.fill(props)
}

func (r *baseStationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan baseStationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The base station exists already: creating it compares the settings it
	// has with the plan and writes those that differ.
	current, err := r.client.Read(ctx, baseStationProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the base station", err.Error())
		return
	}
	var state baseStationModel
	if err := state.fill(current); err != nil {
		resp.Diagnostics.AddError("Reading the base station", err.Error())
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the base station", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *baseStationResource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	props, err := r.client.Read(ctx, baseStationProperties...)
	if err != nil {
		resp.Diagnostics.AddError("Reading the base station", err.Error())
		return
	}
	var m baseStationModel
	if err := m.fill(props); err != nil {
		resp.Diagnostics.AddError("Reading the base station", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *baseStationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state baseStationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.apply(ctx, &plan, &state)
	if err != nil {
		resp.Diagnostics.AddError("Configuring the base station", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *baseStationResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The base station's settings are kept",
		"Destroying airport_base_station removes it from state and changes nothing on the base station.")
}

func (r *baseStationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
