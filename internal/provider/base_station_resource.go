// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"errors"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type baseStationModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
}

// NewBaseStationResource returns airport_base_station: AirPort Utility's
// Base Station tab, which for the 802.11ac AirPort Extreme holds its name
// (syNm) and its password (syPW).
func NewBaseStationResource() resource.Resource {
	return &singleton[baseStationModel]{
		name: "base_station",
		what: "the base station",
		schema: schema.Schema{
			MarkdownDescription: "The base station's name and password, AirPort Utility's Base Station tab. " +
				"A base station has one; import it with any ID. Destroying it only removes it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"name": schema.StringAttribute{
					MarkdownDescription: "The base station's name (`syNm`).",
					Required:            true,
					Validators:          []validator.String{stringvalidator.LengthBetween(1, 63)},
				},
				"password_wo": schema.StringAttribute{
					MarkdownDescription: "The base station's password (`syPW`), which the provider signs in with. Write-only: it never " +
						"reaches state, and is written when `password_wo_version` changes. Once it is written, set the provider's " +
						"`password` to it.",
					Optional:   true,
					WriteOnly:  true,
					Sensitive:  true,
					Validators: []validator.String{stringvalidator.LengthBetween(1, 63)},
				},
				"password_wo_version": schema.Int64Attribute{
					MarkdownDescription: "Change it to write `password_wo`.",
					Optional:            true,
				},
			},
		},
		read: func(cfg *acp.Config, prior *baseStationModel) (*baseStationModel, error) {
			return &baseStationModel{
				ID:                types.StringValue("base_station"),
				Name:              types.StringValue(profString(cfg, "syNm")),
				PasswordWO:        types.StringNull(),
				PasswordWOVersion: prior.PasswordWOVersion,
			}, nil
		},
		changes: func(_ *acp.Config, plan, state, config *baseStationModel) (*acp.Changes, error) {
			ch := acp.NewChanges()
			if !plan.Name.Equal(state.Name) {
				ch.Set("syNm", plan.Name.ValueString())
			}
			if !plan.PasswordWOVersion.IsNull() && !plan.PasswordWOVersion.Equal(state.PasswordWOVersion) {
				if config.PasswordWO.ValueString() == "" {
					return nil, errors.New("set password_wo to change password_wo_version")
				}
				ch.Set("syPW", config.PasswordWO.ValueString())
			}
			return ch, nil
		},
		clientFor: func(c *acp.Client, ch *acp.Changes, config *baseStationModel) *acp.Client {
			if !ch.Has("syPW") {
				return c
			}
			// The new password signs in from here on, as airport-utility's
			// write_text_setting verifies a changed one.
			next := *c
			next.Password = config.PasswordWO.ValueString()
			return &next
		},
	}
}
