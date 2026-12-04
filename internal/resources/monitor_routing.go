package resources

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ resource.Resource                = (*monitorRoutingResource)(nil)
	_ resource.ResourceWithConfigure   = (*monitorRoutingResource)(nil)
	_ resource.ResourceWithImportState = (*monitorRoutingResource)(nil)
)

// NewMonitorRouting is the twelvehappy_monitor_routing resource.
func NewMonitorRouting() resource.Resource { return &monitorRoutingResource{} }

type monitorRoutingResource struct{ data *client.Data }

type monitorRoutingModel struct {
	ID        types.String `tfsdk:"id"`
	MonitorID types.String `tfsdk:"monitor_id"`
	Routes    types.Set    `tfsdk:"route"`
}

type routeModel struct {
	AlertChannelID types.String `tfsdk:"alert_channel_id"`
	DelaySeconds   types.Int64  `tfsdk:"delay_seconds"`
	OnSeverity     types.String `tfsdk:"on_severity"`
}

var routeAttrTypes = map[string]attr.Type{
	"alert_channel_id": types.StringType,
	"delay_seconds":    types.Int64Type,
	"on_severity":      types.StringType,
}

var routeObjectType = types.ObjectType{AttrTypes: routeAttrTypes}

type apiRoute struct {
	AlertChannelID string `json:"alert_channel_id"`
	DelaySeconds   int64  `json:"delay_seconds"`
	OnSeverity     string `json:"on_severity"`
}

type routeBody struct {
	AlertChannelID string `json:"alert_channel_id"`
	DelaySeconds   int64  `json:"delay_seconds"`
	OnSeverity     string `json:"on_severity"`
}

func routesFromAPI(in []apiRoute) types.Set {
	sort.Slice(in, func(i, j int) bool {
		if in[i].DelaySeconds != in[j].DelaySeconds {
			return in[i].DelaySeconds < in[j].DelaySeconds
		}
		return in[i].AlertChannelID < in[j].AlertChannelID
	})
	vals := make([]attr.Value, 0, len(in))
	for _, r := range in {
		vals = append(vals, types.ObjectValueMust(routeAttrTypes, map[string]attr.Value{
			"alert_channel_id": types.StringValue(r.AlertChannelID),
			"delay_seconds":    types.Int64Value(r.DelaySeconds),
			"on_severity":      types.StringValue(r.OnSeverity),
		}))
	}
	return types.SetValueMust(routeObjectType, vals)
}

func routesToBody(ctx context.Context, set types.Set) ([]routeBody, error) {
	var rows []routeModel
	if diags := set.ElementsAs(ctx, &rows, false); diags.HasError() {
		return nil, errFromDiags(diags.Errors()[0].Summary())
	}
	out := make([]routeBody, 0, len(rows))
	for _, r := range rows {
		out = append(out, routeBody{AlertChannelID: r.AlertChannelID.ValueString(), DelaySeconds: r.DelaySeconds.ValueInt64(), OnSeverity: r.OnSeverity.ValueString()})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DelaySeconds != out[j].DelaySeconds {
			return out[i].DelaySeconds < out[j].DelaySeconds
		}
		return out[i].AlertChannelID < out[j].AlertChannelID
	})
	return out, nil
}

type simpleError string

func (e simpleError) Error() string { return string(e) }

func errFromDiags(s string) error { return simpleError(s) }

// The whole list is one PUT: the API replaces a monitor's routes in one go, and an
// empty list deletes them all. That is why this is one resource per monitor.
func routingPut(ctx context.Context, d *client.Data, monitorID string, set types.Set) (types.Set, error) {
	rows, err := routesToBody(ctx, set)
	if err != nil {
		return set, err
	}
	var out envelope[[]apiRoute]
	if err := d.Do(ctx, "PUT", "/monitors/"+monitorID+"/routes", map[string]any{"routes": rows}, &out); err != nil {
		return set, err
	}
	return routesFromAPI(out.Data), nil
}

func routingRead(ctx context.Context, d *client.Data, monitorID string) (types.Set, error) {
	var out envelope[[]apiRoute]
	if err := d.Do(ctx, "GET", "/monitors/"+monitorID+"/routes", nil, &out); err != nil {
		return types.SetNull(routeObjectType), err
	}
	return routesFromAPI(out.Data), nil
}

func routingDelete(ctx context.Context, d *client.Data, monitorID string) error {
	err := d.Do(ctx, "PUT", "/monitors/"+monitorID+"/routes", map[string]any{"routes": []routeBody{}}, nil)
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

func (r *monitorRoutingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor_routing"
}

func (r *monitorRoutingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (r *monitorRoutingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Which alert channels one monitor alerts, and after how long: its escalation chain. " +
			"One resource per monitor, which owns **all** of that monitor's routes: whatever is not listed is removed, and destroying the resource removes every route, so the monitor alerts nobody.\n\n" +
			"A delay above 0 (escalation) is on Pro and Agency, and `degraded` or `both` is on plans with slow alerts; Free gets the API's plan sentence.",
		Attributes: map[string]schema.Attribute{
			"id": idAttribute("The monitor's id."),
			"monitor_id": schema.StringAttribute{
				Required: true, MarkdownDescription: "The monitor whose routes these are. Changing it recreates the resource. Import with this id.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
		},
		Blocks: map[string]schema.Block{
			"route": schema.SetNestedBlock{
				MarkdownDescription: "One alert channel, and when it is told.",
				Validators:          []validator.Set{setvalidator.SizeAtMost(20)},
				NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
					"alert_channel_id": schema.StringAttribute{Required: true, MarkdownDescription: "The channel's id."},
					"delay_seconds": schema.Int64Attribute{
						Optional: true, Computed: true, Default: int64default.StaticInt64(0),
						MarkdownDescription: "Seconds to wait after the incident opens before telling this channel, 0 to 86400. Default 0: at once. A step above 0 is an escalation.",
						Validators:          []validator.Int64{int64validator.Between(0, 86400)},
					},
					"on_severity": schema.StringAttribute{
						Optional: true, Computed: true, Default: stringdefault.StaticString("down"),
						MarkdownDescription: "`down` (the default), `degraded` or `both`.",
						Validators:          []validator.String{stringvalidator.OneOf("down", "degraded", "both")},
					},
				}},
			},
		},
	}
}

func (r *monitorRoutingResource) apply(ctx context.Context, plan monitorRoutingModel, diags interface{ AddError(string, string) }) (monitorRoutingModel, bool) {
	routes, err := routingPut(ctx, r.data, plan.MonitorID.ValueString(), plan.Routes)
	if err != nil {
		diags.AddError("Could not set the monitor's routes", err.Error())
		return plan, false
	}
	return monitorRoutingModel{ID: plan.MonitorID, MonitorID: plan.MonitorID, Routes: routes}, true
}

func (r *monitorRoutingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan monitorRoutingModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	if next, ok := r.apply(ctx, plan, &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
	}
}

func (r *monitorRoutingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan monitorRoutingModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	if next, ok := r.apply(ctx, plan, &resp.Diagnostics); ok {
		resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
	}
}

func (r *monitorRoutingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state monitorRoutingModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	routes, err := routingRead(ctx, r.data, state.MonitorID.ValueString())
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not read the monitor's routes", err)
		return
	}
	state.Routes = routes
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *monitorRoutingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state monitorRoutingModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	if err := routingDelete(ctx, r.data, state.MonitorID.ValueString()); err != nil {
		apiDiag(&resp.Diagnostics, "Could not remove the monitor's routes", err)
	}
}

func (r *monitorRoutingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("monitor_id"), req.ID)...)
}
