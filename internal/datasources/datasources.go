// Package datasources holds the provider's two data sources: the organization
// the key acts in, and a monitor looked up by id or exact name.
package datasources

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ datasource.DataSource              = (*organizationDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*organizationDataSource)(nil)
	_ datasource.DataSource              = (*monitorDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*monitorDataSource)(nil)
)

func configure(pd any, diags *diag.Diagnostics) *client.Data {
	if pd == nil {
		return nil
	}
	d, ok := pd.(*client.Data)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected *client.Data, got %T. This is a bug in the provider.", pd))
		return nil
	}
	return d
}

type envelope[T any] struct {
	Data T `json:"data"`
}

func strPtr(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

// ---- twelvehappy_organization ----------------------------------------------------

// NewOrganization is the twelvehappy_organization data source.
func NewOrganization() datasource.DataSource { return &organizationDataSource{} }

type organizationDataSource struct{ data *client.Data }

type organizationModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Kind        types.String `tfsdk:"kind"`
	ParentID    types.String `tfsdk:"parent_organization_id"`
	Plan        types.String `tfsdk:"plan"`
	MinInterval types.Int64  `tfsdk:"min_interval_seconds"`
}

type apiOrganization struct {
	ID       string  `json:"id"`
	ParentID *string `json:"parent_org_id"`
	Kind     string  `json:"kind"`
	Name     string  `json:"name"`
}

type apiPlan struct {
	Plan   *string           `json:"plan"`
	Limits map[string]*int64 `json:"effective_limits"`
}

func readOrganization(ctx context.Context, d *client.Data, id types.String) (organizationModel, error) {
	org := "me"
	if !id.IsNull() && !id.IsUnknown() && id.ValueString() != "" {
		org = id.ValueString()
	} else if d != nil && d.OrganizationID != "" {
		org = d.OrganizationID
	}
	var o envelope[apiOrganization]
	if err := d.Do(ctx, "GET", "/organizations/"+url.PathEscape(org), nil, &o); err != nil {
		return organizationModel{}, err
	}
	var p envelope[apiPlan]
	if err := d.Do(ctx, "GET", "/organizations/"+url.PathEscape(org)+"/plan", nil, &p); err != nil {
		return organizationModel{}, err
	}
	out := organizationModel{
		ID: types.StringValue(o.Data.ID), Name: types.StringValue(o.Data.Name), Kind: types.StringValue(o.Data.Kind),
		ParentID: strPtr(o.Data.ParentID), Plan: strPtr(p.Data.Plan), MinInterval: types.Int64Null(),
	}
	if n := p.Data.Limits["min_interval_seconds"]; n != nil {
		out.MinInterval = types.Int64Value(*n)
	}
	return out, nil
}

func (o *organizationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_organization"
}

func (o *organizationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	o.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (o *organizationDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An organization: the one the API key belongs to, or a client workspace an Agency key manages. Needs the `organizations:read` scope.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional: true, Computed: true,
				MarkdownDescription: "The organization's id. Defaults to the provider's `organization_id`.",
			},
			"name":                   schema.StringAttribute{Computed: true, MarkdownDescription: "Its name."},
			"kind":                   schema.StringAttribute{Computed: true, MarkdownDescription: "`direct`, `reseller` (an Agency) or `reseller_customer` (a client workspace)."},
			"parent_organization_id": schema.StringAttribute{Computed: true, MarkdownDescription: "For a client workspace, the Agency that owns it."},
			"plan":                   schema.StringAttribute{Computed: true, MarkdownDescription: "`free`, `pro` or `agency`. Empty for an account on no plan (set by contract)."},
			"min_interval_seconds":   schema.Int64Attribute{Computed: true, MarkdownDescription: "The shortest check interval its plan allows."},
		},
	}
}

func (o *organizationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg organizationModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}
	out, err := readOrganization(ctx, o.data, cfg.ID)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the organization", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

// ---- twelvehappy_monitor ----------------------------------------------------------

// NewMonitor is the twelvehappy_monitor data source.
func NewMonitor() datasource.DataSource { return &monitorDataSource{} }

type monitorDataSource struct{ data *client.Data }

type monitorModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	OrganizationID  types.String `tfsdk:"organization_id"`
	CheckType       types.String `tfsdk:"check_type"`
	Target          types.String `tfsdk:"target"`
	Status          types.String `tfsdk:"status"`
	IsPaused        types.Bool   `tfsdk:"is_paused"`
	IntervalSeconds types.Int64  `tfsdk:"interval_seconds"`
}

type apiMonitor struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organization_id"`
	Name           string  `json:"name"`
	CheckType      string  `json:"check_type"`
	Target         *string `json:"target"`
	Status         string  `json:"status"`
	IsPaused       bool    `json:"is_paused"`
	Schedule       struct {
		IntervalSeconds int64 `json:"interval_seconds"`
	} `json:"schedule"`
}

type apiMonitorList struct {
	Data []apiMonitor `json:"data"`
	Meta struct {
		NextCursor *string `json:"next_cursor"`
	} `json:"meta"`
}

func monitorModelFrom(a apiMonitor) monitorModel {
	return monitorModel{
		ID: types.StringValue(a.ID), Name: types.StringValue(a.Name), OrganizationID: types.StringValue(a.OrganizationID),
		CheckType: types.StringValue(a.CheckType), Target: strPtr(a.Target), Status: types.StringValue(a.Status),
		IsPaused: types.BoolValue(a.IsPaused), IntervalSeconds: types.Int64Value(a.Schedule.IntervalSeconds),
	}
}

// readMonitor finds one monitor, by id or by exact name (the list's search is a
// substring match, so the name is compared again here). None, or more than one, is an error.
func readMonitor(ctx context.Context, d *client.Data, cfg monitorModel) (monitorModel, error) {
	if !cfg.ID.IsNull() && !cfg.ID.IsUnknown() && cfg.ID.ValueString() != "" {
		var out envelope[apiMonitor]
		if err := d.Do(ctx, "GET", "/monitors/"+url.PathEscape(cfg.ID.ValueString()), nil, &out); err != nil {
			return monitorModel{}, err
		}
		return monitorModelFrom(out.Data), nil
	}

	org := "me"
	if !cfg.OrganizationID.IsNull() && !cfg.OrganizationID.IsUnknown() && cfg.OrganizationID.ValueString() != "" {
		org = cfg.OrganizationID.ValueString()
	} else if d != nil && d.OrganizationID != "" {
		org = d.OrganizationID
	}
	name := cfg.Name.ValueString()
	var found []apiMonitor
	cursor := ""
	for page := 0; page < 20; page++ {
		q := "q=" + url.QueryEscape(name) + "&per_page=100"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		var list apiMonitorList
		if err := d.Do(ctx, "GET", "/organizations/"+url.PathEscape(org)+"/monitors?"+q, nil, &list); err != nil {
			return monitorModel{}, err
		}
		for _, m := range list.Data {
			if m.Name == name {
				found = append(found, m)
			}
		}
		if list.Meta.NextCursor == nil || *list.Meta.NextCursor == "" {
			break
		}
		cursor = *list.Meta.NextCursor
	}
	switch len(found) {
	case 0:
		return monitorModel{}, fmt.Errorf("no monitor is named %q in this organization", name)
	case 1:
		return monitorModelFrom(found[0]), nil
	}
	return monitorModel{}, fmt.Errorf("%d monitors are named %q: use id to say which", len(found), name)
}

func (m *monitorDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor"
}

func (m *monitorDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	m.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (m *monitorDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (m *monitorDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A monitor that already exists, found by `id` or by its exact `name`, for a status page component or a routing resource. Needs the `monitors:read` scope.",
		Attributes: map[string]schema.Attribute{
			"id":               schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The monitor's id. Give this or `name`."},
			"name":             schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The monitor's exact name. Give this or `id`. It is an error if none, or more than one, has it."},
			"organization_id":  schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "The organization to look in when finding by `name`. Defaults to the provider's."},
			"check_type":       schema.StringAttribute{Computed: true, MarkdownDescription: "`http`, `keyword`, `ping`, `tcp`, `dns`, `ssl_cert`, `heartbeat` or `visual`."},
			"target":           schema.StringAttribute{Computed: true, MarkdownDescription: "What it checks."},
			"status":           schema.StringAttribute{Computed: true, MarkdownDescription: "`up`, `down`, `degraded`, `unknown` or `paused`, as of the last read."},
			"is_paused":        schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether it is paused."},
			"interval_seconds": schema.Int64Attribute{Computed: true, MarkdownDescription: "Seconds between checks."},
		},
	}
}

func (m *monitorDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg monitorModel
	if resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...); resp.Diagnostics.HasError() {
		return
	}
	out, err := readMonitor(ctx, m.data, cfg)
	if err != nil {
		resp.Diagnostics.AddError("Could not find the monitor", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}
