package resources

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// These tests run the methods the framework calls (Create, Read, Update, Delete,
// ModifyPlan, validation) with a real plan and state built from the schema. They
// catch what the plain-function tests cannot: a struct tag that does not match an
// attribute, a value of the wrong type for a schema, an unknown that is left behind.

func schemaOf(t *testing.T, r resource.Resource) resource.SchemaResponse {
	t.Helper()
	var resp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &resp)
	return resp
}

func planOf(t *testing.T, r resource.Resource, model any) tfsdk.Plan {
	t.Helper()
	s := schemaOf(t, r).Schema
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	if diags := st.Set(ctx, model); diags.HasError() {
		t.Fatalf("the model does not fit the schema: %v", diags)
	}
	return tfsdk.Plan{Schema: s, Raw: st.Raw}
}

func emptyState(t *testing.T, r resource.Resource) tfsdk.State {
	t.Helper()
	s := schemaOf(t, r).Schema
	return tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
}

func configure2(t *testing.T, r resource.Resource, data any) {
	t.Helper()
	cr, ok := r.(resource.ResourceWithConfigure)
	if !ok {
		t.Fatal("not configurable")
	}
	var resp resource.ConfigureResponse
	cr.Configure(ctx, resource.ConfigureRequest{ProviderData: data}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
}

func mustNoErrors(t *testing.T, d diag.Diagnostics) {
	t.Helper()
	if d.HasError() {
		t.Fatalf("%v", d)
	}
}

func TestMonitorThroughTheFramework(t *testing.T) {
	f, d := newFake(t)
	r := NewMonitor()
	configure2(t, r, d)

	// Create.
	create := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, newMonitorPlan("Shop", "https://shop.example/"))}, &create)
	mustNoErrors(t, create.Diagnostics)
	var created monitorModel
	mustNoErrors(t, create.State.Get(ctx, &created))
	if created.ID.ValueString() == "" || created.IntervalSeconds.ValueInt64() != 300 {
		t.Fatalf("created = %+v", created)
	}

	// Read.
	read := resource.ReadResponse{State: create.State}
	r.Read(ctx, resource.ReadRequest{State: create.State}, &read)
	mustNoErrors(t, read.Diagnostics)

	// Update.
	changed := created
	changed.Name = types.StringValue("Shop (EU)")
	update := resource.UpdateResponse{State: create.State}
	r.Update(ctx, resource.UpdateRequest{Plan: planOf(t, r, changed), State: create.State}, &update)
	mustNoErrors(t, update.Diagnostics)
	var updated monitorModel
	mustNoErrors(t, update.State.Get(ctx, &updated))
	if updated.Name.ValueString() != "Shop (EU)" {
		t.Fatalf("updated = %+v", updated)
	}

	// Delete, and a read of the deleted one removes it from the state.
	del := resource.DeleteResponse{State: update.State}
	r.Delete(ctx, resource.DeleteRequest{State: update.State}, &del)
	mustNoErrors(t, del.Diagnostics)
	gone := resource.ReadResponse{State: update.State}
	r.Read(ctx, resource.ReadRequest{State: update.State}, &gone)
	mustNoErrors(t, gone.Diagnostics)
	if !gone.State.Raw.IsNull() {
		t.Fatal("a read of a deleted monitor did not remove it from the state")
	}
	if f.count("DELETE", "/v1/monitors/") != 1 {
		t.Fatal("no DELETE was sent")
	}
}

func TestMonitorModifyPlanRaisesTheIntervalAndWarns(t *testing.T) {
	_, d := newFake(t)
	r := NewMonitor().(resource.ResourceWithModifyPlan)
	configure2(t, r.(resource.Resource), d)

	m := newMonitorPlan("Shop", "https://shop.example/")
	m.IntervalSeconds = types.Int64Value(60)
	plan := planOf(t, r.(resource.Resource), m)
	resp := resource.ModifyPlanResponse{Plan: plan}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: plan}, &resp)

	mustNoErrors(t, resp.Diagnostics)
	var got types.Int64
	mustNoErrors(t, resp.Plan.GetAttribute(ctx, path.Root("interval_seconds"), &got))
	if got.ValueInt64() != 300 {
		t.Fatalf("planned interval = %v, want 300", got)
	}
	if len(resp.Diagnostics.Warnings()) != 1 || resp.Diagnostics.Warnings()[0].Summary() != "interval_seconds raised to the plan's floor" {
		t.Fatalf("warnings = %v", resp.Diagnostics.Warnings())
	}

	// An interval at or above the floor, or one left out, is left alone.
	for _, in := range []types.Int64{types.Int64Value(300), types.Int64Value(900), types.Int64Unknown()} {
		m.IntervalSeconds = in
		p := planOf(t, r.(resource.Resource), m)
		rr := resource.ModifyPlanResponse{Plan: p}
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: p}, &rr)
		if len(rr.Diagnostics) != 0 {
			t.Errorf("interval %v: diagnostics = %v", in, rr.Diagnostics)
		}
	}

	// Not configured yet (validate runs without a client): nothing happens, no error.
	un := NewMonitor().(resource.ResourceWithModifyPlan)
	rr := resource.ModifyPlanResponse{Plan: plan}
	un.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: plan}, &rr)
	mustNoErrors(t, rr.Diagnostics)
}

func TestAlertChannelThroughTheFramework(t *testing.T) {
	_, d := newFake(t)
	r := NewAlertChannel()
	configure2(t, r, d)

	create := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, channelPlan("email", "ops@example.com"))}, &create)
	mustNoErrors(t, create.Diagnostics)

	read := resource.ReadResponse{State: create.State}
	r.Read(ctx, resource.ReadRequest{State: create.State}, &read)
	mustNoErrors(t, read.Diagnostics)

	del := resource.DeleteResponse{State: create.State}
	r.Delete(ctx, resource.DeleteRequest{State: create.State}, &del)
	mustNoErrors(t, del.Diagnostics)
}

func TestAlertChannelConfigRules(t *testing.T) {
	r := NewAlertChannel().(resource.ResourceWithConfigValidators)
	rules := r.ConfigValidators(ctx)[0]

	run := func(m alertChannelModel) diag.Diagnostics {
		s := schemaOf(t, NewAlertChannel()).Schema
		st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
		mustNoErrors(t, st.Set(ctx, m))
		var resp resource.ValidateConfigResponse
		rules.ValidateResource(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: st.Raw}}, &resp)
		return resp.Diagnostics
	}

	sms := channelPlan("sms", "+972501234567")
	if !run(sms).HasError() {
		t.Error("an sms channel without sms_consent was accepted")
	}
	sms.SMSConsent = types.BoolValue(false)
	if !run(sms).HasError() {
		t.Error("an sms channel with sms_consent = false was accepted")
	}
	sms.SMSConsent = types.BoolValue(true)
	if d := run(sms); d.HasError() {
		t.Errorf("a consented sms channel was refused: %v", d)
	}

	email := channelPlan("email", "ops@example.com")
	email.WebhookSecret = types.StringValue("0123456789abcdef")
	if !run(email).HasError() {
		t.Error("a webhook_secret on an email channel was accepted")
	}
	email.WebhookSecret = types.StringNull()
	email.SMSConsent = types.BoolValue(true)
	if !run(email).HasError() {
		t.Error("sms_consent on an email channel was accepted")
	}
	if d := run(channelPlan("email", "ops@example.com")); d.HasError() {
		t.Errorf("a plain email channel was refused: %v", d)
	}
	hook := channelPlan("webhook", "https://hooks.example/in")
	hook.WebhookSecret = types.StringValue("0123456789abcdef")
	if d := run(hook); d.HasError() {
		t.Errorf("a signed webhook was refused: %v", d)
	}
}

func TestMonitorRoutingThroughTheFramework(t *testing.T) {
	_, d := newFake(t)
	mon, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))
	r := NewMonitorRouting()
	configure2(t, r, d)

	model := monitorRoutingModel{
		ID: types.StringUnknown(), MonitorID: mon.ID,
		Routes: routeSet([3]any{"chan-a", 0, "down"}, [3]any{"chan-b", 900, "both"}),
	}
	create := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, model)}, &create)
	mustNoErrors(t, create.Diagnostics)
	var got monitorRoutingModel
	mustNoErrors(t, create.State.Get(ctx, &got))
	if got.ID != mon.ID || len(got.Routes.Elements()) != 2 {
		t.Fatalf("got = %+v", got)
	}

	read := resource.ReadResponse{State: create.State}
	r.Read(ctx, resource.ReadRequest{State: create.State}, &read)
	mustNoErrors(t, read.Diagnostics)

	// The same resource with no route blocks: every route removed.
	model.Routes = types.SetValueMust(routeObjectType, nil)
	update := resource.UpdateResponse{State: create.State}
	r.Update(ctx, resource.UpdateRequest{Plan: planOf(t, r, model), State: create.State}, &update)
	mustNoErrors(t, update.Diagnostics)

	del := resource.DeleteResponse{State: update.State}
	r.Delete(ctx, resource.DeleteRequest{State: update.State}, &del)
	mustNoErrors(t, del.Diagnostics)
}

func TestMonitorRoutingImportSetsTheMonitorID(t *testing.T) {
	r := NewMonitorRouting().(resource.ResourceWithImportState)
	resp := resource.ImportStateResponse{State: emptyState(t, r.(resource.Resource))}
	r.ImportState(ctx, resource.ImportStateRequest{ID: "mon-1"}, &resp)
	mustNoErrors(t, resp.Diagnostics)

	var id, monitor types.String
	mustNoErrors(t, resp.State.GetAttribute(ctx, path.Root("id"), &id))
	mustNoErrors(t, resp.State.GetAttribute(ctx, path.Root("monitor_id"), &monitor))
	if id.ValueString() != "mon-1" || monitor.ValueString() != "mon-1" {
		t.Fatalf("id = %v, monitor_id = %v", id, monitor)
	}
}

func TestMaintenanceWindowThroughTheFramework(t *testing.T) {
	_, d := newFake(t)
	r := NewMaintenanceWindow()
	configure2(t, r, d)

	create := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, windowPlan())}, &create)
	mustNoErrors(t, create.Diagnostics)

	read := resource.ReadResponse{State: create.State}
	r.Read(ctx, resource.ReadRequest{State: create.State}, &read)
	mustNoErrors(t, read.Diagnostics)

	del := resource.DeleteResponse{State: create.State}
	r.Delete(ctx, resource.DeleteRequest{State: create.State}, &del)
	mustNoErrors(t, del.Diagnostics)
}

func TestMaintenanceWindowTimesAreValidated(t *testing.T) {
	r := NewMaintenanceWindow().(resource.ResourceWithValidateConfig)
	run := func(starts, ends string) diag.Diagnostics {
		m := windowPlan()
		m.StartsAt, m.EndsAt = types.StringValue(starts), types.StringValue(ends)
		s := schemaOf(t, r.(resource.Resource)).Schema
		st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
		mustNoErrors(t, st.Set(ctx, m))
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: st.Raw}}, &resp)
		return resp.Diagnostics
	}
	if d := run("2026-12-05T22:00:00Z", "2026-12-05T23:00:00Z"); d.HasError() {
		t.Errorf("a good window was refused: %v", d)
	}
	if !run("2026-12-05T22:00:00Z", "2026-12-05T22:00:00Z").HasError() {
		t.Error("a window that ends when it starts was accepted")
	}
	if !run("2026-12-05T23:00:00Z", "2026-12-05T22:00:00Z").HasError() {
		t.Error("a window that ends before it starts was accepted")
	}
	if !run("tomorrow", "2026-12-05T22:00:00Z").HasError() {
		t.Error("a time that is not RFC 3339 was accepted")
	}
}

func TestStatusPageThroughTheFramework(t *testing.T) {
	_, d := newFake(t)
	r := NewStatusPage()
	configure2(t, r, d)

	plan := pagePlan()
	plan.Components = types.SetValueMust(componentObjectType, nil)
	plan.Components = types.SetValueMust(componentObjectType, []attr.Value{component("mon-1", sp("Shop"), 0)})
	create := resource.CreateResponse{State: emptyState(t, r)}
	r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, plan)}, &create)
	mustNoErrors(t, create.Diagnostics)
	var got statusPageModel
	mustNoErrors(t, create.State.Get(ctx, &got))
	if got.PublicURL.IsUnknown() || len(got.Components.Elements()) != 1 {
		t.Fatalf("got = %+v", got)
	}

	read := resource.ReadResponse{State: create.State}
	r.Read(ctx, resource.ReadRequest{State: create.State}, &read)
	mustNoErrors(t, read.Diagnostics)

	del := resource.DeleteResponse{State: create.State}
	r.Delete(ctx, resource.DeleteRequest{State: create.State}, &del)
	mustNoErrors(t, del.Diagnostics)
}

func TestAnUnconfiguredResourceFailsGracefully(t *testing.T) {
	var diags diag.Diagnostics
	if d := configure(nil, &diags); d != nil || diags.HasError() {
		t.Fatalf("nil provider data must be a no-op: %v %v", d, diags)
	}
	configure("not provider data", &diags)
	if !diags.HasError() {
		t.Fatal("wrong provider data was accepted")
	}
}
