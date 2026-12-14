// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

// singleton is a resource for one part of a base station's configuration, of
// which a base station has exactly one: creating it adopts the settings the
// base station has and writes those the plan changes, importing it takes any
// ID, and destroying it only removes it from state.
//
// M is the resource's model. read fills one from a configuration; changes
// returns what to write to turn state into plan, with config holding the
// write-only values; liveNames are the live properties read needs.
type singleton[M any] struct {
	client    *acp.Client
	name      string // the type name, without the provider's prefix
	what      string // for messages, such as "the base station"
	schema    schema.Schema
	liveNames []string
	read      func(cfg *acp.Config, prior *M) (*M, error)
	changes   func(cfg *acp.Config, plan, state, config *M) (*acp.Changes, error)
	// clientFor returns the client to read back with after ch is written,
	// for a change of the base station's password.
	clientFor func(c *acp.Client, ch *acp.Changes, config *M) *acp.Client
	// validate, when set, checks a configuration. Values not yet known are
	// left for the plan.
	validate func(config *M, diags *diag.Diagnostics)
	// modifyPlan, when set, adjusts a plan, with state nil while creating.
	modifyPlan func(plan, state *M)
}

var (
	_ resource.Resource                   = &singleton[struct{}]{}
	_ resource.ResourceWithImportState    = &singleton[struct{}]{}
	_ resource.ResourceWithValidateConfig = &singleton[struct{}]{}
	_ resource.ResourceWithModifyPlan     = &singleton[struct{}]{}
)

// idAttribute is the computed id every singleton has.
func idAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Computed:      true,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func (r *singleton[M]) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.name
}

func (r *singleton[M]) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = r.schema
}

func (r *singleton[M]) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *singleton[M]) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if r.validate == nil {
		return
	}
	var config M
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	r.validate(&config, &resp.Diagnostics)
}

func (r *singleton[M]) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.modifyPlan == nil || req.Plan.Raw.IsNull() {
		return // Nothing to adjust, or destroying.
	}
	var plan M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	var state *M
	if !req.State.Raw.IsNull() {
		state = new(M)
		resp.Diagnostics.Append(req.State.Get(ctx, state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	r.modifyPlan(&plan, state)
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

// write changes the configuration from state to plan, holding the base
// station's configuration until it has read the result back.
func (r *singleton[M]) write(ctx context.Context, plan, state, config *M, diags *diag.Diagnostics) *M {
	defer r.client.LockConfig()()
	cfg, err := r.client.ReadConfig(ctx, r.liveNames...)
	if err != nil {
		diags.AddError("Reading "+r.what, err.Error())
		return nil
	}
	if state == nil {
		// Adopting: the base station's own settings are the state to change.
		if state, err = r.read(cfg, plan); err != nil {
			diags.AddError("Reading "+r.what, err.Error())
			return nil
		}
	}
	ch, err := r.changes(cfg, plan, state, config)
	if err != nil {
		diags.AddError("Configuring "+r.what, err.Error())
		return nil
	}
	reader := r.client
	if r.clientFor != nil {
		reader = r.clientFor(r.client, ch, config)
	}
	back, err := apply(ctx, r.client, reader, cfg, ch, r.liveNames)
	if err != nil {
		diags.AddError("Configuring "+r.what, err.Error())
		return nil
	}
	out, err := r.read(back, plan)
	if err != nil {
		diags.AddError("Reading "+r.what, err.Error())
		return nil
	}
	return out
}

func (r *singleton[M]) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if out := r.write(ctx, &plan, nil, &config, &resp.Diagnostics); out != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
	}
}

func (r *singleton[M]) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state M
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg, err := r.client.ReadConfig(ctx, r.liveNames...)
	if err != nil {
		resp.Diagnostics.AddError("Reading "+r.what, err.Error())
		return
	}
	out, err := r.read(cfg, &state)
	if err != nil {
		resp.Diagnostics.AddError("Reading "+r.what, err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func (r *singleton[M]) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config M
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if out := r.write(ctx, &plan, &state, &config, &resp.Diagnostics); out != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
	}
}

func (r *singleton[M]) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The base station keeps its settings",
		"Destroying airport_"+r.name+" removes it from state and changes nothing on the base station.")
}

func (r *singleton[M]) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
