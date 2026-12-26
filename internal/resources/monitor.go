package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ resource.Resource                = (*monitorResource)(nil)
	_ resource.ResourceWithConfigure   = (*monitorResource)(nil)
	_ resource.ResourceWithImportState = (*monitorResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*monitorResource)(nil)
)

// NewMonitor is the twelvehappy_monitor resource.
func NewMonitor() resource.Resource { return &monitorResource{} }

type monitorResource struct{ data *client.Data }

type monitorModel struct {
	ID                  types.String `tfsdk:"id"`
	OrganizationID      types.String `tfsdk:"organization_id"`
	Name                types.String `tfsdk:"name"`
	CheckType           types.String `tfsdk:"check_type"`
	Target              types.String `tfsdk:"target"`
	IntervalSeconds     types.Int64  `tfsdk:"interval_seconds"`
	TimeoutMs           types.Int64  `tfsdk:"timeout_ms"`
	Regions             types.Set    `tfsdk:"regions"`
	RegionMode          types.String `tfsdk:"region_mode"`
	DownRegionsRequired types.Int64  `tfsdk:"down_regions_required"`
	DownConsecutive     types.Int64  `tfsdk:"down_consecutive"`
	UpRegionsRequired   types.Int64  `tfsdk:"up_regions_required"`
	UpConsecutive       types.Int64  `tfsdk:"up_consecutive"`
	Sensitivity         types.String `tfsdk:"sensitivity"`
	HTTPMethod          types.String `tfsdk:"http_method"`
	ExpectedStatusCodes types.Set    `tfsdk:"expected_status_codes"`
	RequestHeaders      types.Map    `tfsdk:"request_headers"`
	RequestBody         types.String `tfsdk:"request_body"`
	KeywordMatch        types.String `tfsdk:"keyword_match"`
	KeywordAbsent       types.Bool   `tfsdk:"keyword_absent"`
	FollowRedirects     types.Bool   `tfsdk:"follow_redirects"`
	VerifyTLS           types.Bool   `tfsdk:"verify_tls"`
	SSLExpiryWarnDays   types.Int64  `tfsdk:"ssl_expiry_warn_days"`
	GracePeriodSeconds  types.Int64  `tfsdk:"grace_period_seconds"`
	DegradedAboveMs     types.Int64  `tfsdk:"degraded_above_ms"`
	DNSRecordTypes      types.Set    `tfsdk:"dns_record_types"`
	DNSWatchChanges     types.Bool   `tfsdk:"dns_watch_changes"`
	VisualSensitivity   types.String `tfsdk:"visual_sensitivity"`
	HomeRegion          types.String `tfsdk:"home_region"`
	HeartbeatURL        types.String `tfsdk:"heartbeat_url"`
}

// The request fields. check_type is sent on create only (PATCH cannot change it).
var monitorFields = []field{
	{attr: "name"}, {attr: "target"},
	{attr: "interval_seconds"}, {attr: "timeout_ms"},
	{attr: "regions"}, {attr: "region_mode"},
	{attr: "down_regions_required"}, {attr: "down_consecutive"},
	{attr: "up_regions_required"}, {attr: "up_consecutive"},
	{attr: "sensitivity"}, {attr: "http_method"}, {attr: "expected_status_codes"},
	{attr: "request_headers", nullable: true}, {attr: "request_body", nullable: true},
	{attr: "keyword_match", nullable: true}, {attr: "keyword_absent"},
	{attr: "follow_redirects"}, {attr: "verify_tls"},
	{attr: "ssl_expiry_warn_days"}, {attr: "grace_period_seconds"},
	{attr: "degraded_above_ms", nullable: true},
	{attr: "dns_record_types"}, {attr: "dns_watch_changes"}, {attr: "visual_sensitivity"},
}

// ---- the API's monitor ----------------------------------------------------------

// flexMap reads a JSON object, and the empty array PHP writes for an empty one.
type flexMap map[string]string

func (m *flexMap) UnmarshalJSON(b []byte) error {
	var obj map[string]string
	if err := json.Unmarshal(b, &obj); err != nil {
		var arr []any
		if json.Unmarshal(b, &arr) != nil || len(arr) != 0 {
			return err
		}
		obj = nil
	}
	*m = obj
	return nil
}

type apiMonitor struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organization_id"`
	Name           string  `json:"name"`
	CheckType      string  `json:"check_type"`
	Target         *string `json:"target"`
	Schedule       struct {
		IntervalSeconds     int64    `json:"interval_seconds"`
		TimeoutMs           int64    `json:"timeout_ms"`
		RegionMode          string   `json:"region_mode"`
		HomeRegion          *string  `json:"home_region"`
		Regions             []string `json:"regions"`
		Sensitivity         string   `json:"sensitivity"`
		DownRegionsRequired int64    `json:"down_regions_required"`
		DownConsecutive     int64    `json:"down_consecutive"`
		UpRegionsRequired   int64    `json:"up_regions_required"`
		UpConsecutive       int64    `json:"up_consecutive"`
	} `json:"schedule"`
	HTTP *struct {
		Method              string  `json:"method"`
		ExpectedStatusCodes []int64 `json:"expected_status_codes"`
		RequestHeaders      flexMap `json:"request_headers"`
		KeywordMatch        *string `json:"keyword_match"`
		KeywordAbsent       bool    `json:"keyword_absent"`
		FollowRedirects     bool    `json:"follow_redirects"`
		VerifyTLS           bool    `json:"verify_tls"`
	} `json:"http"`
	Heartbeat *struct {
		URL                *string `json:"url"`
		GracePeriodSeconds int64   `json:"grace_period_seconds"`
	} `json:"heartbeat"`
	Visual *struct {
		Sensitivity string `json:"sensitivity"`
	} `json:"visual"`
	DNS *struct {
		WatchChanges bool     `json:"watch_changes"`
		RecordTypes  []string `json:"record_types"`
	} `json:"dns"`
	DegradedAboveMs   *int64 `json:"degraded_above_ms"`
	SSLExpiryWarnDays *int64 `json:"ssl_expiry_warn_days"`
}

// fromAPI is the state after a read. prior is what Terraform holds: values the API
// never returns (request_body) or returns in another spelling (header names) are kept from it.
func (m monitorModel) fromAPI(a apiMonitor) monitorModel {
	prior := m
	out := monitorModel{
		ID:                  types.StringValue(a.ID),
		OrganizationID:      types.StringValue(a.OrganizationID),
		Name:                types.StringValue(a.Name),
		CheckType:           types.StringValue(a.CheckType),
		Target:              strPtr(a.Target),
		IntervalSeconds:     types.Int64Value(a.Schedule.IntervalSeconds),
		TimeoutMs:           types.Int64Value(a.Schedule.TimeoutMs),
		Regions:             strSet(a.Schedule.Regions),
		RegionMode:          types.StringValue(a.Schedule.RegionMode),
		DownRegionsRequired: types.Int64Value(a.Schedule.DownRegionsRequired),
		DownConsecutive:     types.Int64Value(a.Schedule.DownConsecutive),
		UpRegionsRequired:   types.Int64Value(a.Schedule.UpRegionsRequired),
		UpConsecutive:       types.Int64Value(a.Schedule.UpConsecutive),
		Sensitivity:         types.StringValue(a.Schedule.Sensitivity),
		HomeRegion:          strPtr(a.Schedule.HomeRegion),
		DegradedAboveMs:     int64Ptr(a.DegradedAboveMs),
		SSLExpiryWarnDays:   int64Ptr(a.SSLExpiryWarnDays),

		HTTPMethod:          types.StringNull(),
		ExpectedStatusCodes: types.SetNull(types.Int64Type),
		RequestHeaders:      prior.RequestHeaders,
		RequestBody:         prior.RequestBody, // never returned
		KeywordMatch:        types.StringNull(),
		KeywordAbsent:       types.BoolNull(),
		FollowRedirects:     types.BoolNull(),
		VerifyTLS:           types.BoolNull(),
		GracePeriodSeconds:  types.Int64Null(),
		HeartbeatURL:        types.StringNull(),
		DNSRecordTypes:      types.SetNull(types.StringType),
		DNSWatchChanges:     types.BoolNull(),
		VisualSensitivity:   types.StringNull(),
	}

	if h := a.HTTP; h != nil {
		out.HTTPMethod = types.StringValue(h.Method)
		out.ExpectedStatusCodes = int64Set(h.ExpectedStatusCodes)
		out.KeywordAbsent = types.BoolValue(h.KeywordAbsent)
		out.FollowRedirects = types.BoolValue(h.FollowRedirects)
		out.VerifyTLS = types.BoolValue(h.VerifyTLS)
		// "" and null are the same to the API; keep whichever the configuration used.
		if h.KeywordMatch != nil && *h.KeywordMatch != "" || known(prior.KeywordMatch) {
			out.KeywordMatch = strPtr(h.KeywordMatch)
		}
		out.RequestHeaders = headersFromAPI(prior.RequestHeaders, h.RequestHeaders)
	} else {
		out.RequestHeaders = types.MapNull(types.StringType)
		out.RequestBody = types.StringNull()
	}
	if hb := a.Heartbeat; hb != nil {
		out.GracePeriodSeconds = types.Int64Value(hb.GracePeriodSeconds)
		out.HeartbeatURL = strPtr(hb.URL)
	}
	if v := a.Visual; v != nil {
		out.VisualSensitivity = types.StringValue(v.Sensitivity)
	}
	if d := a.DNS; d != nil {
		out.DNSWatchChanges = types.BoolValue(d.WatchChanges)
		out.DNSRecordTypes = strSet(d.RecordTypes)
	}
	return out
}

// headerMask is what the API answers in place of every header value (Trello #352): the names, never the values.
const headerMask = "********"

// headersFromAPI keeps the configured map when the API's is the same (header names
// are case-insensitive and the API may change their case), and null when neither has any.
//
// The API shows only the names: each value comes back as headerMask. A masked value is read as the configured
// value of the same name (and in the configured spelling), so a plan right after apply shows no diff. A value
// changed outside Terraform is therefore no longer noticed, a name added or removed there still is. An older
// API that still answers the values is compared by value, as before.
func headersFromAPI(prior types.Map, api map[string]string) types.Map {
	if len(api) == 0 {
		if known(prior) && len(prior.Elements()) > 0 {
			return types.MapValueMust(types.StringType, map[string]attr.Value{})
		}
		return prior
	}
	cur := map[string]string{}
	if known(prior) {
		for k, v := range prior.Elements() {
			if s, ok := v.(types.String); ok {
				cur[k] = s.ValueString()
			}
		}
	}
	resolved := make(map[string]string, len(api))
	for name, v := range api {
		if v == headerMask {
			for k, configured := range cur {
				if strings.EqualFold(k, name) {
					name, v = k, configured
					break
				}
			}
		}
		resolved[name] = v
	}
	if known(prior) && sameHeaders(cur, resolved) {
		return prior
	}
	vals := make(map[string]attr.Value, len(resolved))
	for k, v := range resolved {
		vals[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, vals)
}

// toAPIOrNil is the map as the API takes it, or JSON null when there is none.
func toAPIOrNil(m types.Map) any {
	if m.IsNull() {
		return nil
	}
	return toAPI(m)
}

// ---- CRUD on plain values -------------------------------------------------------

func monitorCreate(ctx context.Context, d *client.Data, plan monitorModel) (monitorModel, error) {
	body := requestBody(monitorFields, plan, nil)
	body["check_type"] = plan.CheckType.ValueString()
	var out envelope[apiMonitor]
	if err := d.Do(ctx, "POST", "/organizations/"+orgFor(d, plan.OrganizationID)+"/monitors", body, &out); err != nil {
		return plan, err
	}
	return plan.fromAPI(out.Data), nil
}

func monitorRead(ctx context.Context, d *client.Data, state monitorModel) (monitorModel, error) {
	var out envelope[apiMonitor]
	if err := d.Do(ctx, "GET", "/monitors/"+state.ID.ValueString(), nil, &out); err != nil {
		return state, err
	}
	return state.fromAPI(out.Data), nil
}

func monitorUpdate(ctx context.Context, d *client.Data, plan, state monitorModel) (monitorModel, error) {
	body := requestBody(monitorFields, plan, state)
	// A new address is a new place for the headers to go, so the API wants every value entered again (or removed)
	// whenever the address changes (Trello #352). Send the configured headers with it, null when there are none.
	if _, moved := body["target"]; moved && !plan.RequestHeaders.IsUnknown() && (plan.CheckType.ValueString() == "http" || plan.CheckType.ValueString() == "keyword") {
		if _, sent := body["request_headers"]; !sent {
			body["request_headers"] = toAPIOrNil(plan.RequestHeaders)
		}
		// The same for the request body (Trello #356), but only when the configuration has one: the API refuses a new
		// host with a stored body unless it is sent again with it. With none configured nothing is sent, so a body set
		// outside Terraform (an imported monitor) is not removed without a word: it stays on the same host, and on
		// another host the API answers 422 with the reason. "" is a configured value: it removes the body.
		if _, sent := body["request_body"]; !sent && !plan.RequestBody.IsNull() && !plan.RequestBody.IsUnknown() {
			body["request_body"] = plan.RequestBody.ValueString()
		}
	}
	if len(body) > 0 {
		var out envelope[apiMonitor]
		if err := d.Do(ctx, "PATCH", "/monitors/"+state.ID.ValueString(), body, &out); err != nil {
			return state, err
		}
		return plan.fromAPI(out.Data), nil
	}
	return monitorRead(ctx, d, plan)
}

func monitorDelete(ctx context.Context, d *client.Data, state monitorModel) error {
	err := d.Do(ctx, "DELETE", "/monitors/"+state.ID.ValueString(), nil, nil)
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

// ---- the framework ----------------------------------------------------------------

func (r *monitorResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_monitor"
}

func (r *monitorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configure(req.ProviderData, &resp.Diagnostics)
}

func optionalComputedString(desc string, validators ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc, Validators: validators,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func optionalComputedInt(desc string, min, max int64) schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		Validators:    []validator.Int64{int64validator.Between(min, max)},
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
	}
}

func optionalComputedBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

func (r *monitorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A monitor: one check of one target, run from one or more locations.\n\n" +
			"Destroying a monitor deletes its history. The plan limits what can be set (the number of monitors, the shortest interval, the locations); " +
			"a limit that is hit is shown with the API's own sentence.",
		Attributes: map[string]schema.Attribute{
			"id":              idAttribute("The monitor's id (a UUID). Import with this."),
			"organization_id": orgAttribute(),
			"name":            schema.StringAttribute{Required: true, MarkdownDescription: "A name to show."},
			"check_type": schema.StringAttribute{
				Required: true, MarkdownDescription: "What to check: `http`, `keyword`, `ping`, `tcp`, `dns`, `ssl_cert`, `heartbeat` or `visual`. Some are only on some plans. Changing it recreates the monitor.",
				Validators:    []validator.String{stringvalidator.OneOf("http", "keyword", "ping", "tcp", "dns", "ssl_cert", "heartbeat", "visual")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"target": schema.StringAttribute{Optional: true, MarkdownDescription: "What to check: a URL for `http`, `keyword` and `visual`, a host for `ping`, `dns` and `ssl_cert`, `host:port` for `tcp`. Not set for `heartbeat`."},
			"interval_seconds": schema.Int64Attribute{
				Optional: true, Computed: true,
				MarkdownDescription: "Seconds between checks, 10 to 86400. A value below the plan's floor (Free 300, Pro 30, Agency 15) is raised to it, with a warning at plan time.",
				Validators:          []validator.Int64{int64validator.Between(10, 86400)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"timeout_ms": optionalComputedInt("Milliseconds to wait for an answer, 1000 to 120000.", 1000, 120000),
			"regions": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Locations to check from. Only with `region_mode = \"custom\"`, where it is required. Otherwise what the API chose.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"region_mode": optionalComputedString("`default` (the nearest location, plus a second to confirm a failure), `random` or `custom` (every location in `regions`).",
				stringvalidator.OneOf("default", "random", "custom")),
			"down_regions_required": optionalComputedInt("How many locations must see a failure before an incident opens, 1 to 10.", 1, 10),
			"down_consecutive":      optionalComputedInt("How many failed checks in a row, 1 to 10. Detect failure fast, so keep it low.", 1, 10),
			"up_regions_required":   optionalComputedInt("How many locations must see it recover, 1 to 10.", 1, 10),
			"up_consecutive":        optionalComputedInt("How many good checks in a row before it is up again, 1 to 10. Declare recovery slowly.", 1, 10),
			"sensitivity":           optionalComputedString("`standard` or `sensitive` (an incident on the first failed or slow check).", stringvalidator.OneOf("standard", "sensitive")),
			"http_method": optionalComputedString("`http` and `keyword` only: the request method.",
				stringvalidator.OneOf("GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS")),
			"expected_status_codes": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.Int64Type,
				MarkdownDescription: "`http` and `keyword` only: the status codes that count as up.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"request_headers": schema.MapAttribute{
				Optional: true, Sensitive: true, ElementType: types.StringType,
				MarkdownDescription: "`http` and `keyword` only: headers to send. **Sensitive**: they can hold credentials, and Terraform keeps them in its state in clear text. The API never returns the values, only the names (each value as `********`), so a value changed outside Terraform is not detected; a header added or removed there is. When `target` changes, the headers are sent again with it.",
			},
			"request_body": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "`http` and `keyword` only: the request body. **Sensitive**, and never read back from the API: a change made outside Terraform is not detected. When `target` changes, it is sent again with it, if it is configured here. A monitor that already has a body set elsewhere keeps it while the host stays the same; on another host the API refuses until the body is configured here. To remove a body, set `request_body = \"\"`.",
			},
			"keyword_match":        schema.StringAttribute{Optional: true, MarkdownDescription: "`keyword` only: the text to look for in the response."},
			"keyword_absent":       optionalComputedBool("`keyword` only: when true the monitor is down if the text *is* found."),
			"follow_redirects":     optionalComputedBool("`http` and `keyword` only: follow redirects."),
			"verify_tls":           optionalComputedBool("`http` and `keyword` only: check the certificate."),
			"ssl_expiry_warn_days": optionalComputedInt("Warn this many days before the certificate expires, 1 to 365.", 1, 365),
			"grace_period_seconds": optionalComputedInt("`heartbeat` only: seconds to wait after a missed beat before alerting, 30 to 86400.", 30, 86400),
			"degraded_above_ms": schema.Int64Attribute{
				Optional: true, MarkdownDescription: "Answers slower than this many milliseconds make the monitor degraded, 100 to 120000. Plans with slow alerts only.",
				Validators: []validator.Int64{int64validator.Between(100, 120000)},
			},
			"dns_record_types": schema.SetAttribute{
				Optional: true, Computed: true, ElementType: types.StringType,
				MarkdownDescription: "`dns` only: the record types to watch for changes: `NS`, `MX`, `TXT`, `CNAME`, `A`, `AAAA`.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"dns_watch_changes":  optionalComputedBool("`dns` only: alert when the records change."),
			"visual_sensitivity": optionalComputedString("`visual` only: `low`, `medium` or `high`.", stringvalidator.OneOf("low", "medium", "high")),
			"home_region":        schema.StringAttribute{Computed: true, MarkdownDescription: "The location `default` mode settled on, once it has measured."},
			"heartbeat_url": schema.StringAttribute{
				Computed: true, Sensitive: true,
				MarkdownDescription: "`heartbeat` only: the address the job calls. It carries the token, so it is **sensitive**.",
			},
		},
	}
}

// ModifyPlan raises an interval below the plan's floor to it, with a warning, so the
// plan shows what will be applied and the API's own raise is not a surprise after it.
func (r *monitorResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if r.data == nil || req.Plan.Raw.IsNull() {
		return
	}
	var interval types.Int64
	var org types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("interval_seconds"), &interval)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("organization_id"), &org)...)
	if resp.Diagnostics.HasError() || !known(interval) {
		return
	}
	floor, err := r.data.IntervalFloor(ctx, orgFor(r.data, org))
	if err != nil {
		// The plan limit is only a courtesy here: the API still decides.
		return
	}
	if raised, msg := raiseToFloor(interval.ValueInt64(), floor); msg != "" {
		resp.Diagnostics.AddAttributeWarning(path.Root("interval_seconds"), "interval_seconds raised to the plan's floor", msg)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("interval_seconds"), raised)...)
	}
}

// raiseToFloor answers the interval to use and, when it changed, why.
func raiseToFloor(interval, floor int64) (int64, string) {
	if floor > 0 && interval < floor {
		return floor, fmt.Sprintf("interval_seconds = %d is below the %d s this plan allows, so %d s is used. Raise the plan or set interval_seconds to %d or more.", interval, floor, floor, floor)
	}
	return interval, ""
}

func (r *monitorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan monitorModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := monitorCreate(ctx, r.data, plan)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not create the monitor", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *monitorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state monitorModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	next, err := monitorRead(ctx, r.data, state)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not read the monitor", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *monitorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state monitorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next, err := monitorUpdate(ctx, r.data, plan, state)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not update the monitor", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *monitorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state monitorModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	if err := monitorDelete(ctx, r.data, state); err != nil {
		apiDiag(&resp.Diagnostics, "Could not delete the monitor", err)
	}
}

func (r *monitorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
