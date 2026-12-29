package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/thoughts-on-things/terraform-provider-beacon/internal/api"
	"github.com/thoughts-on-things/terraform-provider-beacon/internal/document"
)

// configDataSource reads a beacon's whole configuration.
type configDataSource struct{ client *api.Client }

func newConfigDataSource() datasource.DataSource { return &configDataSource{} }

func (d *configDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_config"
}

func (d *configDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := map[string]schema.Attribute{
		"manage": schema.SetAttribute{
			Computed:            true,
			ElementType:         types.StringType,
			MarkdownDescription: "Sections that are locked in the dashboard.",
		},
	}
	for _, section := range document.Sections {
		attributes[section.Name] = schema.ObjectAttribute{
			Computed:            true,
			AttributeTypes:      section.Type().(types.ObjectType).AttrTypes,
			MarkdownDescription: section.Description + " The attributes are those of the `beacon_config` resource.",
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "The configuration a beacon runs right now. A read-only token is enough.",
		Attributes:          attributes,
	}
}

func (d *configDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	d.client, _ = req.ProviderData.(*api.Client)
}

func (d *configDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if d.client == nil {
		resp.Diagnostics.AddError(errNotConfigured, notConfiguredDetail)
		return
	}
	live, err := d.client.Export(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the beacon's configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("manage"), live.Manage)...)
	for _, section := range document.Sections {
		value, err := section.FromJSON(live.Spec[section.JSON])
		if err != nil {
			resp.Diagnostics.AddError("Could not read the beacon's configuration", err.Error())
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(section.Name), value)...)
	}
}
