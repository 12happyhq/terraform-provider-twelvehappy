package resources

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ resource.Resource                = (*maintenanceWindowResource)(nil)
	_ resource.ResourceWithConfigure   = (*maintenanceWindowResource)(nil)
	_ resource.ResourceWithImportState = (*maintenanceWindowResource)(nil)
)

// NewMaintenanceWindow is the twelvehappy_maintenance_window resource.
func NewMaintenanceWindow() resource.Resource { return &maintenanceWindowResource{} }

type maintenanceWindowResource struct{ data *client.Data }

type maintenanceWindowModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Title          types.String `tfsdk:"title"`
	StartsAt       types.String `tfsdk:"starts_at"`
	EndsAt         types.String `tfsdk:"ends_at"`
	Suppress       types.String `tfsdk:"suppress"`
	Monitors       types.Set    `tfsdk:"monitors"`
}

type apiWindow struct {
	ID             string   `json:"id"`
	OrganizationID string   `json:"organization_id"`
	Title          *string  `json:"title"`
	StartsAt       string   `json:"starts_at"`
	EndsAt         string   `json:"ends_at"`
	Suppress       string   `json:"suppress"`
	Monitors       []string `json:"monitors"`
}

// A window is written with an explicit starts_at and ends_at. The API's duration_minutes
// is a create shortcut it never reads back, so it is not exposed.
var windowFields = []field{
	{attr: "title"}, {attr: "starts_at"}, {attr: "ends_at"}, {attr: "suppress"},
	{attr: "monitors"},
}

func (m maintenanceWindowModel) fromAPI(a apiWindow) maintenanceWindowModel {
	out := maintenanceWindowModel{
		ID:             types.StringValue(a.ID),
		OrganizationID: types.StringValue(a.OrganizationID),
		Title:          m.Title,
		StartsAt:       keepTime(m.StartsAt, a.StartsAt),
		EndsAt:         keepTime(m.EndsAt, a.EndsAt),
		Suppress:       types.StringValue(a.Suppress),
		Monitors:       m.Monitors,
	}
	if a.Title != nil && (known(m.Title) || *a.Title != "") {
		out.Title = types.StringValue(*a.Title)
	}
	// An empty list is "every monitor": null, as it is written when monitors is left out.
	// A response without the key at all says nothing about them: keep what Terraform has.
	switch {
	case a.Monitors == nil:
	case len(a.Monitors) == 0:
		out.Monitors = types.SetNull(types.StringType)
	default:
		out.Monitors = strSet(a.Monitors)
	}
	return out
}

func windowCreate(ctx context.Context, d *client.Data, plan maintenanceWindowModel) (maintenanceWindowModel, error) {
	var out envelope[apiWindow]
	err := d.Do(ctx, "POST", "/organizations/"+orgFor(d, plan.OrganizationID)+"/maintenance-windows", requestBody(windowFields, plan, nil), &out)
	if err != nil {
		return plan, err
	}
	return plan.fromAPI(out.Data), nil
}

func windowRead(ctx context.Context, d *client.Data, state maintenanceWindowModel) (maintenanceWindowModel, error) {
	var out envelope[apiWindow]
	if err := d.Do(ctx, "GET", "/maintenance-windows/"+state.ID.ValueString(), nil, &out); err != nil {
		return state, err
	}
	return state.fromAPI(out.Data), nil
}

func windowUpdate(ctx context.Context, d *client.Data, plan, state maintenanceWindowModel) (maintenanceWindowModel, error) {
	body := requestBody(windowFields, plan, state)
	// Removing "monitors" widens the window to every monitor: an empty list says so.
	if plan.Monitors.IsNull() && !state.Monitors.IsNull() {
		body["monitors"] = []string{}
	}
	if len(body) == 0 {
		return windowRead(ctx, d, plan)
	}
	var out envelope[apiWindow]
	if err := d.Do(ctx, "PATCH", "/maintenance-windows/"+state.ID.ValueString(), body, &out); err != nil {
		return state, err
	}
	return plan.fromAPI(out.Data), nil
}

func windowDelete(ctx context.Context, d *client.Data, state maintenanceWindowModel) error {
	err := d.Do(ctx, "DELETE", "/maintenance-windows/"+state.ID.ValueString(), nil, nil)
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

func (r *maintenanceWindowResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_maintenance_window"
}

func (r *maintenanceWindowResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (r *maintenanceWindowResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A planned period in which alerts are silenced, so a deploy or a reboot does not page anyone. On Pro and Agency; on Free the API answers with a plan sentence.",
		Attributes: map[string]schema.Attribute{
			"id":              idAttribute("The window's id (a UUID). Import with this."),
			"organization_id": orgAttribute(),
			"title":           schema.StringAttribute{Required: true, MarkdownDescription: "What it is for, shown to your team."},
			"starts_at":       schema.StringAttribute{Required: true, MarkdownDescription: "When it starts, RFC 3339 (`2026-12-05T22:00:00Z`)."},
			"ends_at":         schema.StringAttribute{Required: true, MarkdownDescription: "When it ends, RFC 3339. Use `timeadd()` for a duration from `starts_at`."},
			"suppress": schema.StringAttribute{
				Optional: true, Computed: true, Default: stringdefault.StaticString("alerts"),
				MarkdownDescription: "`alerts` (the default) keeps checking and silences alerts, so you still see how long the deploy took. `checks` stops probing as well.",
				Validators:          []validator.String{stringvalidator.OneOf("alerts", "checks")},
			},
			"monitors": schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				MarkdownDescription: "Monitor ids the window applies to, at most 500. **Left out, it applies to every monitor in the organization.**",
				Validators:          []validator.Set{setvalidator.SizeAtMost(500)},
			},
		},
	}
}

func (r *maintenanceWindowResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var starts, ends types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("starts_at"), &starts)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("ends_at"), &ends)...)
	for name, v := range map[string]types.String{"starts_at": starts, "ends_at": ends} {
		if known(v) {
			if _, err := time.Parse(time.RFC3339, v.ValueString()); err != nil {
				resp.Diagnostics.AddAttributeError(path.Root(name), name+" is not an RFC 3339 time", "Write it like 2026-12-05T22:00:00Z.")
			}
		}
	}
	if known(starts) && known(ends) {
		s, e1 := time.Parse(time.RFC3339, starts.ValueString())
		e, e2 := time.Parse(time.RFC3339, ends.ValueString())
		if e1 == nil && e2 == nil && !e.After(s) {
			resp.Diagnostics.AddAttributeError(path.Root("ends_at"), "ends_at must be after starts_at", "A window that ends when it starts silences nothing.")
		}
	}
}

func (r *maintenanceWindowResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan maintenanceWindowModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := windowCreate(ctx, r.data, plan)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not create the maintenance window", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *maintenanceWindowResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state maintenanceWindowModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	next, err := windowRead(ctx, r.data, state)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not read the maintenance window", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *maintenanceWindowResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state maintenanceWindowModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next, err := windowUpdate(ctx, r.data, plan, state)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not update the maintenance window", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *maintenanceWindowResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state maintenanceWindowModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	if err := windowDelete(ctx, r.data, state); err != nil {
		apiDiag(&resp.Diagnostics, "Could not delete the maintenance window", err)
	}
}

func (r *maintenanceWindowResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
