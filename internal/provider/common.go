// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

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

// write applies dirty, then reads names once the base station answers again.
func write(ctx context.Context, c *acp.Client, dirty *acp.Dict, names []string) (acp.Properties, error) {
	if err := c.SetDirty(ctx, dirty, false); err != nil {
		return nil, fmt.Errorf("writing the settings: %w", err)
	}
	deadline := time.Now().Add(restartWait)
	for {
		props, err := c.Read(ctx, names...)
		if err == nil {
			return props, nil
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
