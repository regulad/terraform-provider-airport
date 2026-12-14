// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"errors"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

type timedAccessModel struct {
	ID                 types.String        `tfsdk:"id"`
	DefaultAccessTimes []string            `tfsdk:"default_access_times"`
	Clients            []timedAccessClient `tfsdk:"clients"`
}

type timedAccessClient struct {
	MACAddress  types.String `tfsdk:"mac_address"`
	Description types.String `tfsdk:"description"`
	AccessTimes []string     `tfsdk:"access_times"`
}

// defaultClient is the MAC address of the timed access entry that applies to
// every client the others don't name, AirPort Utility's Default.
const defaultClient = "00:00:00:00:00:00"

func accessTimesAttribute(description string) schema.ListAttribute {
	return schema.ListAttribute{
		MarkdownDescription: description + " Each is written as the base station stores it: AirPort Utility writes `t=0-0` " +
			"for access at all times, and the base station's own default was `days=mtwtfss;t=0-0`.",
		ElementType: types.StringType,
		Required:    true,
		Validators: []validator.List{
			listvalidator.SizeAtLeast(1),
			listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
		},
	}
}

// NewTimedAccessResource returns airport_timed_access: AirPort Utility's
// Timed Access Control.
func NewTimedAccessResource() resource.Resource {
	return &singleton[timedAccessModel]{
		name: "timed_access",
		what: "timed access control",
		schema: schema.Schema{
			MarkdownDescription: "When wireless clients may join (`tACL`), AirPort Utility's Timed Access Control. It applies while " +
				"access control is on (`airport_network`'s `access_control_enabled`). The clients are the whole of them: entries " +
				"the list leaves out are removed. A base station has one list; import it with any ID. Destroying it only removes " +
				"it from state.",
			Attributes: map[string]schema.Attribute{
				"id": idAttribute(),
				"default_access_times": accessTimesAttribute("When clients that `clients` doesn't list may join, AirPort " +
					"Utility's Default (the entry for `" + defaultClient + "`)."),
				"clients": schema.ListNestedAttribute{
					MarkdownDescription: "The clients with access times of their own, in order.",
					Required:            true,
					NestedObject: schema.NestedAttributeObject{
						Attributes: map[string]schema.Attribute{
							"mac_address": schema.StringAttribute{
								MarkdownDescription: "The client's MAC address, written in lowercase (`macAddress`).",
								Required:            true,
								Validators: []validator.String{
									macAddress(),
									stringvalidator.NoneOf(defaultClient),
								},
							},
							"description":  optionalString("Its description (`description`)."),
							"access_times": accessTimesAttribute("When it may join (`wirelessAccessTimes`)."),
						},
					},
				},
			},
		},
		read:    readTimedAccess,
		changes: timedAccessChanges,
	}
}

func readTimedAccess(cfg *acp.Config, _ *timedAccessModel) (*timedAccessModel, error) {
	_, entries, err := storedList(cfg, "tACL", "entries")
	if err != nil {
		return nil, err
	}
	m := &timedAccessModel{ID: types.StringValue("timed_access"), DefaultAccessTimes: []string{}, Clients: []timedAccessClient{}}
	for _, e := range entries {
		if dictString(e, "macAddress") == defaultClient {
			m.DefaultAccessTimes = dictStrings(e, "wirelessAccessTimes")
			continue
		}
		m.Clients = append(m.Clients, timedAccessClient{
			MACAddress:  types.StringValue(dictString(e, "macAddress")),
			Description: nonEmpty(dictString(e, "description")),
			AccessTimes: dictStrings(e, "wirelessAccessTimes"),
		})
	}
	return m, nil
}

func timedAccessChanges(cfg *acp.Config, plan, state, _ *timedAccessModel) (*acp.Changes, error) {
	ch := acp.NewChanges()
	if reflect.DeepEqual(plan.DefaultAccessTimes, state.DefaultAccessTimes) && reflect.DeepEqual(plan.Clients, state.Clients) {
		return ch, nil
	}
	setting, stored, err := storedList(cfg, "tACL", "entries")
	if err != nil {
		return nil, err
	}
	taken := map[int]bool{}
	// The default entry stays first, as the base station keeps it, with the
	// description and expiry it has.
	def := entryFor(stored, taken, func(d *acp.Dict) bool { return dictString(d, "macAddress") == defaultClient })
	if def.Len() == 0 {
		return nil, errors.New("the base station has no default timed access entry (" + defaultClient + ") to set")
	}
	def.Set("wirelessAccessTimes", anyStrings(plan.DefaultAccessTimes))
	entries := []any{def}
	for _, c := range plan.Clients {
		mac := c.MACAddress.ValueString()
		e := entryFor(stored, taken, func(d *acp.Dict) bool { return dictString(d, "macAddress") == mac })
		e.Set("description", orEmpty(c.Description)).
			Set("macAddress", mac).
			Set("wirelessAccessTimes", anyStrings(c.AccessTimes))
		entries = append(entries, e)
	}
	ch.Set("tACL", setting.Set("entries", entries))
	return ch, nil
}
