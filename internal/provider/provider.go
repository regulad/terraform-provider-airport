// SPDX-License-Identifier: MPL-2.0

// Package provider is the AirPort provider: the configuration of an Apple
// AirPort base station, over the AirPort Configuration Protocol.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/regulad/terraform-provider-airport/internal/acp"
)

// Address is the provider's address, under which the mirror at
// https://opentofu.regulad.xyz/ serves it.
const Address = "registry.opentofu.org/regulad/airport"

// Environment variables the provider falls back to.
const (
	EnvHost     = "AIRPORT_HOST"
	EnvPassword = "AIRPORT_PASSWORD"
)

var _ provider.Provider = &AirPortProvider{}

// AirPortProvider is the provider.
type AirPortProvider struct {
	version string
}

type providerModel struct {
	Host     types.String `tfsdk:"host"`
	Password types.String `tfsdk:"password"`
}

// New returns the provider for version.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &AirPortProvider{version: version}
	}
}

func (p *AirPortProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "airport"
	resp.Version = p.version
}

func (p *AirPortProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the configuration of an Apple AirPort base station, over the AirPort Configuration Protocol that AirPort Utility speaks.",
		Attributes: map[string]schema.Attribute{
			"host": schema.StringAttribute{
				MarkdownDescription: "The base station's host name or IP address. Falls back to `" + EnvHost + "`.",
				Optional:            true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "The base station's password, which AirPort Utility calls the base station password. Falls back to `" + EnvPassword + "`.",
				Optional:            true,
				Sensitive:           true,
			},
		},
	}
}

func (p *AirPortProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	host := config.Host.ValueString()
	if host == "" {
		host = os.Getenv(EnvHost)
	}
	password := config.Password.ValueString()
	if password == "" {
		password = os.Getenv(EnvPassword)
	}
	if host == "" && !config.Host.IsUnknown() {
		resp.Diagnostics.AddError("Missing host",
			"Set host or "+EnvHost+" to the base station's host name or IP address.")
	}
	if password == "" && !config.Password.IsUnknown() {
		resp.Diagnostics.AddError("Missing password",
			"Set password or "+EnvPassword+" to the base station's password.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	client := &acp.Client{Host: host, Password: password}
	resp.ResourceData = client
	resp.DataSourceData = client
}

func (p *AirPortProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewBaseStationResource,
		NewInternetResource,
		NewWirelessResource,
		NewNetworkResource,
		NewGuestNetworkResource,
		NewIPv6FirewallResource,
		NewTimedAccessResource,
	}
}

func (p *AirPortProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return nil
}
