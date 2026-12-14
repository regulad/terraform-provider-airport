// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"net/netip"
	"sort"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

// clientFrom returns the client a resource was configured with.
func clientFrom(data any, diags *diag.Diagnostics) *acp.Client {
	if data == nil {
		return nil // The provider isn't configured yet.
	}
	c, ok := data.(*acp.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected *acp.Client, got %T.", data))
		return nil
	}
	return c
}

// restartWait is how long apply waits for a base station that restarts to
// apply a write, polling every restartPoll, as airport_backend.py's
// read_back_with_retries does (12 attempts, 5 s apart).
var (
	restartWait = 60 * time.Second
	restartPoll = 5 * time.Second
)

// apply writes ch against cfg with writer, after the base station's dry run
// accepts it, and returns the configuration reader reads back once the base
// station answers again. With nothing to change it returns cfg as it is.
func apply(ctx context.Context, writer, reader *acp.Client, cfg *acp.Config, ch *acp.Changes, live []string) (*acp.Config, error) {
	if ch.Empty() {
		return cfg, nil
	}
	if err := writer.Write(ctx, cfg, ch, true); err != nil {
		return nil, fmt.Errorf("the base station refused the change: %w", err)
	}
	if err := writer.Write(ctx, cfg, ch, false); err != nil {
		return nil, fmt.Errorf("writing the settings: %w", err)
	}
	deadline := time.Now().Add(restartWait)
	for {
		back, err := reader.ReadConfig(ctx, live...)
		if err == nil {
			return back, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("reading the settings back: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(restartPoll):
		}
	}
}

// The profile's settings, typed. A missing setting reads as its zero value.

func profString(cfg *acp.Config, key string) string {
	v, _ := cfg.Setting(key)
	s, _ := v.(string)
	return s
}

func profBool(cfg *acp.Config, key string) bool {
	v, _ := cfg.Setting(key)
	b, _ := v.(bool)
	return b
}

func profInt(cfg *acp.Config, key string) int64 {
	v, _ := cfg.Setting(key)
	n, _ := v.(acp.Int)
	return int64(n.Value) //nolint:gosec // settings are small integers
}

// addrOrNull is an address setting, null when it is unset (0.0.0.0 or ::).
func addrOrNull(s string) types.String {
	a, err := netip.ParseAddr(s)
	if err != nil || a.IsUnspecified() {
		return types.StringNull()
	}
	return types.StringValue(a.String())
}

func dictString(r *acp.Dict, key string) string {
	v, _ := r.Get(key)
	s, _ := v.(string)
	return s
}

func dictBool(r *acp.Dict, key string) bool {
	v, _ := r.Get(key)
	b, _ := v.(bool)
	return b
}

func dictInt(r *acp.Dict, key string) int64 {
	v, _ := r.Get(key)
	n, _ := v.(acp.Int)
	return int64(n.Value) //nolint:gosec // settings are small integers
}

// liveAddr is a live address property as text, or null.
func liveAddr(cfg *acp.Config, name string) types.String {
	a, err := cfg.Live.Addr(name)
	if err != nil || a.IsUnspecified() {
		return types.StringNull()
	}
	return types.StringValue(a.String())
}

// unsetAddr is what an unset address setting holds.
func unsetAddr(v6 bool) string {
	if v6 {
		return "::"
	}
	return "0.0.0.0"
}

// onlyWhen refuses each attribute set in a configuration unless allowed,
// naming when it may be set. A value not yet known counts as set.
func onlyWhen(diags *diag.Diagnostics, allowed bool, when string, attrs map[string]attr.Value) {
	if allowed {
		return
	}
	names := make([]string, 0, len(attrs))
	for name, v := range attrs {
		if !v.IsNull() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		diags.AddAttributeError(path.Root(name), "Setting not available",
			fmt.Sprintf("%s can be set only %s.", name, when))
	}
}

// planModeBound plans a setting that applies only in one mode, such as a
// static address: null outside the mode, and inside
// it, when unset, as stored, which state holds once it has been read in that
// mode. null is the setting's null value; with no state, s is null too.
func planModeBound[T attr.Value](p *T, s, null T, inMode bool) {
	if !inMode {
		*p = null
		return
	}
	if (*p).IsUnknown() && !s.IsNull() {
		*p = s
	}
}

func requiredBool(description string) schema.BoolAttribute {
	return schema.BoolAttribute{MarkdownDescription: description, Required: true}
}

// storedString is an optional setting left as stored when unset.
func storedString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description,
		Optional:            true,
		Computed:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func setBool(ch *acp.Changes, key string, plan, state types.Bool) {
	if !plan.IsUnknown() && !plan.Equal(state) {
		ch.Set(key, plan.ValueBool())
	}
}

// setStoredIPv4 writes an IPv4 address setting the plan changes; with
// allowEmpty, an empty value writes it unset.
func setStoredIPv4(ch *acp.Changes, key string, plan, state types.String, allowEmpty bool) error {
	if plan.IsUnknown() || plan.IsNull() || plan.Equal(state) {
		return nil
	}
	v := plan.ValueString()
	if v == "" && allowEmpty {
		ch.Set(key, "0.0.0.0")
		return nil
	}
	if a, err := netip.ParseAddr(v); err != nil || !a.Is4() {
		return fmt.Errorf("%q isn't an IPv4 address", v)
	}
	ch.Set(key, v)
	return nil
}
