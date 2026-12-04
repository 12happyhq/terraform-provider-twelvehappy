package resources

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ resource.Resource                = (*statusPageResource)(nil)
	_ resource.ResourceWithConfigure   = (*statusPageResource)(nil)
	_ resource.ResourceWithImportState = (*statusPageResource)(nil)
)

// NewStatusPage is the twelvehappy_status_page resource.
func NewStatusPage() resource.Resource { return &statusPageResource{} }

type statusPageResource struct{ data *client.Data }

type statusPageModel struct {
	ID                   types.String `tfsdk:"id"`
	OrganizationID       types.String `tfsdk:"organization_id"`
	Slug                 types.String `tfsdk:"slug"`
	Title                types.String `tfsdk:"title"`
	CustomDomain         types.String `tfsdk:"custom_domain"`
	IsPublic             types.Bool   `tfsdk:"is_public"`
	Password             types.String `tfsdk:"password"`
	PasswordProtected    types.Bool   `tfsdk:"password_protected"`
	SubscriptionsEnabled types.Bool   `tfsdk:"subscriptions_enabled"`
	NotifyOutages        types.Bool   `tfsdk:"notify_outages"`
	NotifyDelayMinutes   types.Int64  `tfsdk:"notify_delay_minutes"`
	Components           types.Set    `tfsdk:"components"`
	PublicURL            types.String `tfsdk:"public_url"`
	DomainStatus         types.String `tfsdk:"domain_status"`
	DomainRecords        types.String `tfsdk:"domain_records"`
}

var componentAttrTypes = map[string]attr.Type{
	"monitor_id":    types.StringType,
	"display_name":  types.StringType,
	"display_order": types.Int64Type,
}

var componentObjectType = types.ObjectType{AttrTypes: componentAttrTypes}

type componentModel struct {
	MonitorID    types.String `tfsdk:"monitor_id"`
	DisplayName  types.String `tfsdk:"display_name"`
	DisplayOrder types.Int64  `tfsdk:"display_order"`
}

type apiPage struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organization_id"`
	Slug           string  `json:"slug"`
	Title          string  `json:"title"`
	CustomDomain   *string `json:"custom_domain"`
	Domain         *struct {
		Status  string          `json:"status"`
		Records json.RawMessage `json:"records"`
	} `json:"domain"`
	IsPublic             bool    `json:"is_public"`
	PasswordProtected    bool    `json:"password_protected"`
	PublicURL            *string `json:"public_url"`
	SubscriptionsEnabled bool    `json:"subscriptions_enabled"`
	NotifyOutages        bool    `json:"notify_outages"`
	NotifyDelayMinutes   int64   `json:"notify_delay_minutes"`
	Components           []struct {
		MonitorID    string  `json:"monitor_id"`
		DisplayName  *string `json:"display_name"`
		DisplayOrder int64   `json:"display_order"`
	} `json:"components"`
}

var pageFields = []field{
	{attr: "slug"}, {attr: "title"}, {attr: "custom_domain", nullable: true}, {attr: "is_public"},
	{attr: "password", nullable: true}, {attr: "subscriptions_enabled"}, {attr: "notify_outages"},
	{attr: "notify_delay_minutes"},
}

func (m statusPageModel) fromAPI(a apiPage) statusPageModel {
	out := m
	out.ID = types.StringValue(a.ID)
	out.OrganizationID = types.StringValue(a.OrganizationID)
	out.Slug = types.StringValue(a.Slug)
	out.Title = types.StringValue(a.Title)
	out.CustomDomain = strPtr(a.CustomDomain)
	out.IsPublic = types.BoolValue(a.IsPublic)
	out.PasswordProtected = types.BoolValue(a.PasswordProtected)
	out.SubscriptionsEnabled = types.BoolValue(a.SubscriptionsEnabled)
	out.NotifyOutages = types.BoolValue(a.NotifyOutages)
	out.NotifyDelayMinutes = types.Int64Value(a.NotifyDelayMinutes)
	out.PublicURL = strPtr(a.PublicURL)
	out.DomainStatus = types.StringNull()
	out.DomainRecords = types.StringNull()
	if a.Domain != nil {
		out.DomainStatus = types.StringValue(a.Domain.Status)
		if len(a.Domain.Records) > 0 && string(a.Domain.Records) != "null" {
			out.DomainRecords = types.StringValue(string(a.Domain.Records))
		}
	}
	// The password is never returned, only whether there is one. Gone on the server: no longer ours.
	if !a.PasswordProtected {
		out.Password = types.StringNull()
	}

	// Without the key the API said nothing about the components: keep what Terraform has.
	if a.Components != nil {
		sort.Slice(a.Components, func(i, j int) bool { return a.Components[i].DisplayOrder < a.Components[j].DisplayOrder })
		vals := make([]attr.Value, 0, len(a.Components))
		for _, c := range a.Components {
			vals = append(vals, types.ObjectValueMust(componentAttrTypes, map[string]attr.Value{
				"monitor_id":    types.StringValue(c.MonitorID),
				"display_name":  strPtr(c.DisplayName),
				"display_order": types.Int64Value(c.DisplayOrder),
			}))
		}
		if len(vals) == 0 && m.Components.IsNull() {
			out.Components = types.SetNull(componentObjectType)
		} else {
			out.Components = types.SetValueMust(componentObjectType, vals)
		}
	}
	return out
}

func componentsBody(ctx context.Context, set types.Set) ([]map[string]any, error) {
	var rows []componentModel
	if diags := set.ElementsAs(ctx, &rows, false); diags.HasError() {
		return nil, errFromDiags(diags.Errors()[0].Summary())
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].DisplayOrder.ValueInt64() < rows[j].DisplayOrder.ValueInt64() })
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		c := map[string]any{"monitor_id": r.MonitorID.ValueString(), "display_order": r.DisplayOrder.ValueInt64()}
		if known(r.DisplayName) {
			c["display_name"] = r.DisplayName.ValueString()
		}
		out = append(out, c)
	}
	return out, nil
}

func pageBody(ctx context.Context, plan statusPageModel, prior *statusPageModel) (map[string]any, error) {
	var p any
	if prior != nil {
		p = *prior
	}
	body := requestBody(pageFields, plan, p)
	if prior == nil || !plan.Components.Equal(prior.Components) {
		if known(plan.Components) {
			c, err := componentsBody(ctx, plan.Components)
			if err != nil {
				return nil, err
			}
			body["components"] = c
		} else if prior != nil {
			body["components"] = []any{} // removed from the configuration: none left
		}
	}
	return body, nil
}

func pageCreate(ctx context.Context, d *client.Data, plan statusPageModel) (statusPageModel, error) {
	body, err := pageBody(ctx, plan, nil)
	if err != nil {
		return plan, err
	}
	var out envelope[apiPage]
	if err := d.Do(ctx, "POST", "/organizations/"+orgFor(d, plan.OrganizationID)+"/status-pages", body, &out); err != nil {
		return plan, err
	}
	return plan.fromAPI(out.Data), nil
}

func pageRead(ctx context.Context, d *client.Data, state statusPageModel) (statusPageModel, error) {
	var out envelope[apiPage]
	if err := d.Do(ctx, "GET", "/status-pages/"+state.ID.ValueString(), nil, &out); err != nil {
		return state, err
	}
	return state.fromAPI(out.Data), nil
}

func pageUpdate(ctx context.Context, d *client.Data, plan, state statusPageModel) (statusPageModel, error) {
	body, err := pageBody(ctx, plan, &state)
	if err != nil {
		return state, err
	}
	if len(body) == 0 {
		return pageRead(ctx, d, plan)
	}
	var out envelope[apiPage]
	if err := d.Do(ctx, "PATCH", "/status-pages/"+state.ID.ValueString(), body, &out); err != nil {
		return state, err
	}
	return plan.fromAPI(out.Data), nil
}

func pageDelete(ctx context.Context, d *client.Data, state statusPageModel) error {
	err := d.Do(ctx, "DELETE", "/status-pages/"+state.ID.ValueString(), nil, nil)
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

func (r *statusPageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page"
}

func (r *statusPageResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (r *statusPageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A public status page: the monitors you choose, their current state, and who to tell when one goes down. The Free plan has one page; Pro and Agency have more and can use a `custom_domain`.\n\n" +
			"Updates posted on the page and its subscribers are managed in the console, not here.",
		Attributes: map[string]schema.Attribute{
			"id":              idAttribute("The page's id (a UUID). Import with this."),
			"organization_id": orgAttribute(),
			"slug": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The page's address: `<slug>` on 12hpy.com. Lower case letters, digits and hyphens, 2 to 63 characters, unique across all of 12happy.",
			},
			"title": schema.StringAttribute{Required: true, MarkdownDescription: "The page's heading."},
			"custom_domain": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "A subdomain of your own, such as `status.example.com`, without `https://` or a path. Pro and Agency. Add the DNS records shown in `domain_records` to make it live.",
			},
			"is_public": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "`false` takes the page offline. Defaults to true."},
			"password": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "A password visitors must enter, 8 characters or more. **Sensitive**, and never returned by the API: a change made outside Terraform is not detected, except that removing the password there is.",
			},
			"password_protected": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the page asks for a password."},
			"subscriptions_enabled": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Let visitors subscribe to the page by email.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"notify_outages": schema.BoolAttribute{
				Optional: true, Computed: true, MarkdownDescription: "Email subscribers when a monitor on the page goes down.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"notify_delay_minutes": schema.Int64Attribute{
				Optional: true, Computed: true, Default: int64default.StaticInt64(0),
				MarkdownDescription: "How long an outage stays open before subscribers are emailed: 0, 5, 15 or 30 minutes. Defaults to 0.",
				Validators:          []validator.Int64{int64validator.OneOf(0, 5, 15, 30)},
			},
			"components": schema.SetNestedAttribute{
				Optional:            true,
				MarkdownDescription: "The monitors shown on the page, at most 200.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(200)},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"monitor_id":   schema.StringAttribute{Required: true, MarkdownDescription: "The monitor's id."},
					"display_name": schema.StringAttribute{Optional: true, MarkdownDescription: "What visitors see instead of the monitor's name."},
					"display_order": schema.Int64Attribute{
						Optional: true, Computed: true, Default: int64default.StaticInt64(0),
						MarkdownDescription: "Position on the page, 0 to 9999, lowest first. Defaults to 0.",
						Validators:          []validator.Int64{int64validator.Between(0, 9999)},
					},
				}},
			},
			"public_url": schema.StringAttribute{
				Computed: true, MarkdownDescription: "The address people open.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain_status": schema.StringAttribute{Computed: true, MarkdownDescription: "With a `custom_domain`: `pending` (DNS still to add), `active` or `failed`."},
			"domain_records": schema.StringAttribute{
				Computed: true, MarkdownDescription: "With a `custom_domain`: the DNS records to add, as JSON text. Use `jsondecode()`.",
			},
		},
	}
}

func (r *statusPageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan statusPageModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := pageCreate(ctx, r.data, plan)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not create the status page", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *statusPageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state statusPageModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	next, err := pageRead(ctx, r.data, state)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not read the status page", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *statusPageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state statusPageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next, err := pageUpdate(ctx, r.data, plan, state)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not update the status page", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *statusPageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state statusPageModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	if err := pageDelete(ctx, r.data, state); err != nil {
		apiDiag(&resp.Diagnostics, "Could not delete the status page", err)
	}
}

func (r *statusPageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
