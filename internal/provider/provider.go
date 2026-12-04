// Package provider is the Terraform provider block: how it finds the API key and
// which organization it acts in, and the list of resources and data sources.
package provider

import (
	"context"
	"os"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
	"github.com/12happyhq/terraform-provider-twelvehappy/internal/datasources"
	"github.com/12happyhq/terraform-provider-twelvehappy/internal/resources"
)

var _ provider.Provider = (*twelvehappyProvider)(nil)

type twelvehappyProvider struct{ version string }

// New returns the provider for the given version.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &twelvehappyProvider{version: version} }
}

type providerModel struct {
	APIKey         types.String `tfsdk:"api_key"`
	APIURL         types.String `tfsdk:"api_url"`
	OrganizationID types.String `tfsdk:"organization_id"`
	MaxRetries     types.Int64  `tfsdk:"max_retries"`
}

func (p *twelvehappyProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "twelvehappy"
	resp.Version = p.version
}

func (p *twelvehappyProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [12happy](https://12hpy.com) monitoring as code. The provider needs an API key; " +
			"scopes: `monitors:read` and `monitors:write` (monitors, maintenance windows, status pages), `channels:read` and `channels:write` (alert channels and routing), `organizations:read` (the organization data source). " +
			"The key must belong to an owner, admin or editor to write.\n\n" +
			"Resources: `twelvehappy_monitor`, `twelvehappy_alert_channel`, `twelvehappy_monitor_routing`, `twelvehappy_maintenance_window` and `twelvehappy_status_page`; data sources: `twelvehappy_organization` and `twelvehappy_monitor`. " +
			"API keys, members, billing, imports, client reports, incidents and status page updates and subscribers are not managed here.\n\n" +
			"**Secrets are kept in Terraform's state.** Alert channel destinations and webhook secrets, request headers and bodies, a status page password and a heartbeat address are marked sensitive, " +
			"so Terraform does not print them, but they are in the state file in clear text: keep it in an encrypted, access-controlled backend. " +
			"**Destroying deletes.** Destroying a monitor deletes its history, and a status page, channel or window is gone for good.",
		Attributes: map[string]schema.Attribute{
			"api_key": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "A 12happy API key. Read from the `TWELVEHAPPY_API_KEY` environment variable when not set here, which keeps it out of your files. The Free plan has one key, shared with the 12happy MCP server: a second key is on Pro.",
			},
			"api_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "The API's address. Defaults to `https://be.12hpy.com/v1`, or `TWELVEHAPPY_API_URL`. https only.",
			},
			"organization_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The organization resources are created in. Default `me`: the key's own. An Agency key managing a client workspace sets that workspace's id here, " +
					"or on single resources, which can differ.",
			},
			"max_retries": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "How many times a rate-limited (429) or failed request is tried again, waiting as the API says. Default 5.",
				Validators:          []validator.Int64{int64validator.Between(0, 20)},
			},
		},
	}
}

func (p *twelvehappyProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}

	for name, v := range map[string]types.String{"api_key": cfg.APIKey, "api_url": cfg.APIURL, "organization_id": cfg.OrganizationID} {
		if v.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Unknown "+name,
				name+" is not known until apply, but the provider needs it to plan. Set it from a variable or an environment variable.")
		}
	}
	if resp.Diagnostics.HasError() {
		return
	}

	key := cfg.APIKey.ValueString()
	if cfg.APIKey.IsNull() {
		key = os.Getenv("TWELVEHAPPY_API_KEY")
	}
	if key == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing 12happy API key",
			"Set api_key in the provider block, or the TWELVEHAPPY_API_KEY environment variable. Create a key in the 12happy console under API keys.")
		return
	}
	apiURL := cfg.APIURL.ValueString()
	if cfg.APIURL.IsNull() {
		apiURL = os.Getenv("TWELVEHAPPY_API_URL")
	}
	retries := client.DefaultMaxRetries
	if !cfg.MaxRetries.IsNull() {
		retries = int(cfg.MaxRetries.ValueInt64())
	}

	c, err := client.New(client.Config{APIKey: key, BaseURL: apiURL, MaxRetries: retries, UserAgent: "terraform-provider-twelvehappy/" + p.version})
	if err != nil {
		// The message never holds the key.
		resp.Diagnostics.AddError("Could not set up the 12happy client", err.Error())
		return
	}
	org := cfg.OrganizationID.ValueString()
	if org == "" {
		org = "me"
	}

	data := &client.Data{Client: c, OrganizationID: org}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *twelvehappyProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		resources.NewMonitor, resources.NewAlertChannel, resources.NewMonitorRouting,
		resources.NewMaintenanceWindow, resources.NewStatusPage,
	}
}

func (p *twelvehappyProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{datasources.NewOrganization, datasources.NewMonitor}
}
