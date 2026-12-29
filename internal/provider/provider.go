// Package provider is the Beacon provider for OpenTofu and Terraform.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/thoughts-on-things/terraform-provider-beacon/internal/api"
)

type beaconProvider struct{ version string }

// New returns the provider as built at version.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &beaconProvider{version: version} }
}

func (p *beaconProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "beacon"
	resp.Version = p.version
}

func (p *beaconProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage a [Beacon](https://beacon-mc.io) Minecraft server's configuration.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Address of the beacon's dashboard, such as `https://mc.example.com`. Defaults to the `BEACON_URL` environment variable.",
			},
			"token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "API token from **Config as code** in the beacon's dashboard. A read-only token can plan, and applying needs a **Plan and apply** token. Defaults to the `BEACON_API_TOKEN` environment variable.",
			},
		},
	}
}

func (p *beaconProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config struct {
		URL   types.String `tfsdk:"url"`
		Token types.String `tfsdk:"token"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.URL.IsUnknown() || config.Token.IsUnknown() {
		// They come from a resource that doesn't exist yet. Without a client,
		// planning goes ahead without the beacon's preview.
		return
	}

	url := valueOrEnv(config.URL, "BEACON_URL")
	if url == "" {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "No beacon URL",
			"Set url in the provider block, or the BEACON_URL environment variable.")
	}
	token := valueOrEnv(config.Token, "BEACON_API_TOKEN")
	if token == "" {
		resp.Diagnostics.AddAttributeError(path.Root("token"), "No API token",
			"Create a token under Config as code in the beacon's dashboard, then set the BEACON_API_TOKEN environment variable, or token in the provider block.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	client, err := api.NewClient(url, token, "terraform-provider-beacon/"+p.version)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Invalid beacon URL", err.Error())
		return
	}
	resp.ResourceData = client
	resp.DataSourceData = client
}

func valueOrEnv(value types.String, env string) string {
	if value.ValueString() != "" {
		return value.ValueString()
	}
	return os.Getenv(env)
}

func (p *beaconProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{newConfigResource}
}

func (p *beaconProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{newConfigDataSource}
}
