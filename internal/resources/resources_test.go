package resources

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

func sp(s string) *string { return &s }

func newMonitorPlan(name, target string) monitorModel {
	m := unknownMonitorComputed(nullMonitor())
	m.Name, m.CheckType, m.Target = types.StringValue(name), types.StringValue("http"), types.StringValue(target)
	return m
}

// ---- monitor ---------------------------------------------------------------------

func TestMonitorCreateSendsOnlyWhatIsConfiguredAndReadsTheRestBack(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("Shop", "https://shop.example/")

	got, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}

	c := f.last()
	if c.Method != "POST" || c.Path != "/v1/organizations/me/monitors" {
		t.Fatalf("call = %+v", c)
	}
	want := map[string]any{"name": "Shop", "target": "https://shop.example/", "check_type": "http"}
	if !reflect.DeepEqual(c.Body, want) {
		t.Fatalf("body = %v, want %v (nothing unknown or computed is sent)", c.Body, want)
	}
	if got.ID.IsUnknown() || got.IntervalSeconds.ValueInt64() != 300 || got.RegionMode.ValueString() != "default" || got.HomeRegion.ValueString() != "ams" {
		t.Fatalf("computed values were not filled from the API: %+v", got)
	}
	for name, v := range attrs(got) {
		if v.IsUnknown() {
			t.Errorf("%s is still unknown after create", name)
		}
	}
	if !got.RequestHeaders.IsNull() || !got.KeywordMatch.IsNull() || !got.RequestBody.IsNull() {
		t.Error("an attribute that was not configured became non-null")
	}
}

func TestMonitorCreateSendsEveryConfiguredField(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/health")
	plan.CheckType = types.StringValue("keyword")
	plan.KeywordMatch = types.StringValue("ok")
	plan.IntervalSeconds = types.Int64Value(600)
	plan.RegionMode = types.StringValue("custom")
	plan.Regions = strSet([]string{"ams", "iad"})
	plan.ExpectedStatusCodes = int64Set([]int64{200, 204})
	plan.RequestHeaders = types.MapValueMust(types.StringType, map[string]attr.Value{"Authorization": types.StringValue("Bearer x")})
	plan.RequestBody = types.StringValue(`{"a":1}`)
	plan.DegradedAboveMs = types.Int64Value(2000)

	if _, err := monitorCreate(ctx, d, plan); err != nil {
		t.Fatal(err)
	}

	b := f.last().Body
	for key, want := range map[string]any{
		"check_type": "keyword", "keyword_match": "ok", "interval_seconds": float64(600), "region_mode": "custom",
		"request_body": `{"a":1}`, "degraded_above_ms": float64(2000),
	} {
		if !reflect.DeepEqual(b[key], want) {
			t.Errorf("%s = %v, want %v", key, b[key], want)
		}
	}
	if got := toStrings(b["regions"]); !reflect.DeepEqual(got, []string{"ams", "iad"}) {
		t.Errorf("regions = %v", got)
	}
	if h := b["request_headers"].(map[string]any); h["Authorization"] != "Bearer x" {
		t.Errorf("request_headers = %v", h)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	sort.Strings(out)
	return out
}

func TestMonitorUpdateSendsOnlyWhatChanged(t *testing.T) {
	f, d := newFake(t)
	state, err := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))
	if err != nil {
		t.Fatal(err)
	}

	plan := state
	plan.Name = types.StringValue("Shop (EU)")
	next, err := monitorUpdate(ctx, d, plan, state)
	if err != nil {
		t.Fatal(err)
	}

	c := f.last()
	if c.Method != "PATCH" || !reflect.DeepEqual(c.Body, map[string]any{"name": "Shop (EU)"}) {
		t.Fatalf("call = %+v: the regions the API chose for a default-mode monitor must not be sent back", c)
	}
	if next.Name.ValueString() != "Shop (EU)" {
		t.Fatalf("state = %+v", next)
	}
}

func TestMonitorUpdateWithNothingChangedSendsNothing(t *testing.T) {
	f, d := newFake(t)
	state, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))

	if _, err := monitorUpdate(ctx, d, state, state); err != nil {
		t.Fatal(err)
	}
	if f.count("PATCH", "/v1/monitors") != 0 {
		t.Fatal("a PATCH was sent with nothing to change")
	}
}

func TestMonitorUpdateCanRemoveANullableValue(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("Shop", "https://shop.example/")
	plan.DegradedAboveMs = types.Int64Value(1500)
	state, _ := monitorCreate(ctx, d, plan)

	next := state
	next.DegradedAboveMs = types.Int64Null()
	if _, err := monitorUpdate(ctx, d, next, state); err != nil {
		t.Fatal(err)
	}
	if v, ok := f.last().Body["degraded_above_ms"]; !ok || v != nil {
		t.Fatalf("body = %v, want degraded_above_ms: null", f.last().Body)
	}
}

func TestAnIntervalBelowThePlanFloorIsRaisedWithAWarning(t *testing.T) {
	if n, msg := raiseToFloor(60, 300); n != 300 || !strings.Contains(msg, "300") || !strings.Contains(msg, "60") {
		t.Fatalf("n = %d, msg = %q", n, msg)
	}
	if n, msg := raiseToFloor(600, 300); n != 600 || msg != "" {
		t.Fatalf("n = %d, msg = %q: nothing to raise", n, msg)
	}
	if n, msg := raiseToFloor(15, 0); n != 15 || msg != "" {
		t.Fatalf("an unknown floor must not change anything: %d %q", n, msg)
	}

	// And the floor comes from the organization's plan, read once.
	f, d := newFake(t)
	for i := 0; i < 3; i++ {
		n, err := d.IntervalFloor(ctx, "me")
		if err != nil || n != 300 {
			t.Fatalf("floor = %d, err = %v", n, err)
		}
	}
	if f.count("GET", "/v1/organizations/me/plan") != 1 {
		t.Fatal("the plan was read more than once")
	}
}

func TestTheAPIRaisingAnIntervalIsWhatTheStateHolds(t *testing.T) {
	_, d := newFake(t)
	plan := newMonitorPlan("Shop", "https://shop.example/")
	plan.IntervalSeconds = types.Int64Value(300) // already raised at plan time

	got, err := monitorCreate(ctx, d, plan)
	if err != nil || got.IntervalSeconds.ValueInt64() != 300 {
		t.Fatalf("interval = %v, err = %v", got.IntervalSeconds, err)
	}
}

func TestMonitorReadOfAGoneMonitorIsNotFound(t *testing.T) {
	_, d := newFake(t)
	state := nullMonitor()
	state.ID = types.StringValue("id-zzz")

	if _, err := monitorRead(ctx, d, state); !client.IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if err := monitorDelete(ctx, d, state); err != nil {
		t.Fatalf("deleting a gone monitor must succeed: %v", err)
	}
}

func TestMonitorDeleteRemovesIt(t *testing.T) {
	f, d := newFake(t)
	state, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))

	if err := monitorDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.objects["monitors/"+state.ID.ValueString()]; ok {
		t.Fatal("still there")
	}
}

func TestRequestHeadersKeepTheConfiguredSpellingAndAnEmptyAnswerIsNull(t *testing.T) {
	_, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/")
	plan.RequestHeaders = types.MapValueMust(types.StringType, map[string]attr.Value{"X-Token": types.StringValue("s3cret")})
	state, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !state.RequestHeaders.Equal(plan.RequestHeaders) {
		t.Fatalf("headers = %v", state.RequestHeaders)
	}

	// The API answers header names in another case: still the same headers.
	same := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": "s3cret"})
	if !same.Equal(plan.RequestHeaders) {
		t.Fatalf("a case change became a diff: %v", same)
	}
	// A value changed outside Terraform is a real change and is read.
	if changed := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": "other"}); changed.Equal(plan.RequestHeaders) {
		t.Fatal("a changed header was not noticed")
	}
	// PHP answers [] for none.
	var empty flexMap
	if err := empty.UnmarshalJSON([]byte(`[]`)); err != nil || len(empty) != 0 {
		t.Fatalf("[] = %v, %v", empty, err)
	}
	if got := headersFromAPI(types.MapNull(types.StringType), nil); !got.IsNull() {
		t.Fatal("no headers became non-null")
	}
}

// The API answers header NAMES with a fixed mask instead of the values (Trello #352). The configured value is kept
// for the same name, so a plan right after apply is empty, with the old state and with the new answer.
func TestMaskedHeaderValuesAreTheConfiguredValuesSoThereIsNoDiff(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/")
	plan.RequestHeaders = types.MapValueMust(types.StringType, map[string]attr.Value{"X-Token": types.StringValue("s3cret"), "apikey": types.StringValue("k3y")})

	state, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !state.RequestHeaders.Equal(plan.RequestHeaders) {
		t.Fatalf("after apply: %v", state.RequestHeaders)
	}
	if got := f.objects["monitors/id-b"]["request_headers"]; got == nil {
		t.Fatal("the headers were not sent")
	}

	// The refresh that follows reads the masks and still holds the configured values, in their spelling.
	again, err := monitorRead(ctx, d, state)
	if err != nil {
		t.Fatal(err)
	}
	if !again.RequestHeaders.Equal(plan.RequestHeaders) {
		t.Fatalf("a plan after apply would show a diff: %v", again.RequestHeaders)
	}

	// The same answer, by hand, in another case.
	if got := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": headerMask, "APIKEY": headerMask}); !got.Equal(plan.RequestHeaders) {
		t.Fatalf("case: %v", got)
	}
	// A name added or removed outside Terraform is still seen (its value is the mask: only the name is known).
	added := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": headerMask, "apikey": headerMask, "x-extra": headerMask})
	if added.Equal(plan.RequestHeaders) || added.Elements()["x-extra"] != types.StringValue(headerMask) {
		t.Fatalf("an added name was not noticed: %v", added)
	}
	if removed := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": headerMask}); removed.Equal(plan.RequestHeaders) {
		t.Fatal("a removed name was not noticed")
	}
	// An import has no configured values: it reads the names with the mask, and the configuration then replaces them.
	if got := headersFromAPI(types.MapNull(types.StringType), map[string]string{"x-token": headerMask}); got.IsNull() || got.Elements()["x-token"] != types.StringValue(headerMask) {
		t.Fatalf("import: %v", got)
	}
	// An API that still answers the values is read as before: the same values are no diff, other ones are.
	if got := headersFromAPI(plan.RequestHeaders, map[string]string{"x-token": "s3cret", "apikey": "k3y"}); !got.Equal(plan.RequestHeaders) {
		t.Fatalf("old answer: %v", got)
	}
}

// Changing only a name must not send the headers (the mask sent back would keep them anyway), and changing the
// address must send them again, with the configured values, or the API refuses (a new host would otherwise be
// handed the old key).
func TestAChangedAddressSendsTheHeadersAgain(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/")
	plan.RequestHeaders = types.MapValueMust(types.StringType, map[string]attr.Value{"apikey": types.StringValue("k3y")})
	state, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}

	renamed := state
	renamed.Name = types.StringValue("API (EU)")
	if _, err := monitorUpdate(ctx, d, renamed, state); err != nil {
		t.Fatal(err)
	}
	if _, sent := f.last().Body["request_headers"]; sent {
		t.Fatalf("a rename sent the headers: %v", f.last().Body)
	}

	moved := state
	moved.Target = types.StringValue("https://elsewhere.example/")
	next, err := monitorUpdate(ctx, d, moved, state)
	if err != nil {
		t.Fatalf("a new address with headers configured was refused: %v", err)
	}
	if got := f.last().Body["request_headers"]; !reflect.DeepEqual(got, map[string]any{"apikey": "k3y"}) {
		t.Fatalf("headers sent with the new address = %v", got)
	}
	if !next.RequestHeaders.Equal(plan.RequestHeaders) {
		t.Fatalf("state = %v", next.RequestHeaders)
	}

	// The same host with or without www is not another host: nothing to send again, and the API does not ask.
	www := next
	www.Target = types.StringValue("https://www.elsewhere.example/")
	if _, err := monitorUpdate(ctx, d, www, next); err != nil {
		t.Fatal(err)
	}

	// No headers configured: the new address is sent with null, which clears any added outside Terraform.
	bare := newMonitorPlan("Bare", "https://bare.example/")
	bareState, _ := monitorCreate(ctx, d, bare)
	bareMoved := bareState
	bareMoved.Target = types.StringValue("https://bare2.example/")
	if _, err := monitorUpdate(ctx, d, bareMoved, bareState); err != nil {
		t.Fatal(err)
	}
	if v, ok := f.last().Body["request_headers"]; !ok || v != nil {
		t.Fatalf("body = %v, want request_headers: null", f.last().Body)
	}
}

// The API refuses a new host with a stored request body unless the body is sent again (Trello #356). The provider sends
// the configured text with the new address, and nothing when none is configured, so a body set outside Terraform is never
// removed without a word.
func TestAChangedAddressSendsTheConfiguredRequestBodyAgain(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/")
	plan.HTTPMethod = types.StringValue("POST")
	plan.RequestBody = types.StringValue("demo-body-1")
	state, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}

	renamed := state
	renamed.Name = types.StringValue("API (EU)")
	if _, err := monitorUpdate(ctx, d, renamed, state); err != nil {
		t.Fatal(err)
	}
	if _, sent := f.last().Body["request_body"]; sent {
		t.Fatalf("a rename sent the body: %v", f.last().Body)
	}

	moved := state
	moved.Target = types.StringValue("https://elsewhere.example/")
	if _, err := monitorUpdate(ctx, d, moved, state); err != nil {
		t.Fatalf("a new address with a body configured was refused: %v", err)
	}
	if got := f.last().Body["request_body"]; got != "demo-body-1" {
		t.Fatalf("body sent with the new address = %v", got)
	}

	// Configured away (null) while the address moves: the diff itself removes it, as for any attribute.
	gone := moved
	gone.Target = types.StringValue("https://third.example/")
	gone.RequestBody = types.StringNull()
	if _, err := monitorUpdate(ctx, d, gone, moved); err != nil {
		t.Fatal(err)
	}
	if v, ok := f.last().Body["request_body"]; !ok || v != nil {
		t.Fatalf("body = %v, want request_body: null", f.last().Body)
	}
}

func TestABodySetOutsideTerraformIsKeptAndAnotherHostSaysWhy(t *testing.T) {
	f, d := newFake(t)
	state, err := monitorCreate(ctx, d, newMonitorPlan("Imported", "https://imp.example/"))
	if err != nil {
		t.Fatal(err)
	}

	// A body set outside Terraform (an import, the API): the configuration has none, and so has the state.
	f.objects["monitors/"+state.ID.ValueString()]["request_body"] = "set-elsewhere"

	// The same host, another path: nothing about the body is sent, and the API keeps it.
	same := state
	same.Target = types.StringValue("https://www.imp.example/health")
	if _, err := monitorUpdate(ctx, d, same, state); err != nil {
		t.Fatal(err)
	}
	if _, sent := f.last().Body["request_body"]; sent {
		t.Fatalf("a body that is not configured was sent: %v", f.last().Body)
	}
	if got := f.objects["monitors/"+state.ID.ValueString()]["request_body"]; got != "set-elsewhere" {
		t.Fatalf("the body was lost: %v", got)
	}

	// Another host: still nothing sent, and the API's refusal reaches the user instead of a silent removal.
	moved := same
	moved.Target = types.StringValue("https://other.example/")
	if _, err := monitorUpdate(ctx, d, moved, same); err == nil || !strings.Contains(err.Error(), "request_body") {
		t.Fatalf("error = %v, want the API's request_body refusal", err)
	}
	if got := f.objects["monitors/"+state.ID.ValueString()]["request_body"]; got != "set-elsewhere" {
		t.Fatalf("the body was lost: %v", got)
	}

	// request_body = "" is configured, and removes it: the address can then move.
	cleared := same
	cleared.RequestBody = types.StringValue("")
	cleared.Target = types.StringValue("https://other.example/")
	if _, err := monitorUpdate(ctx, d, cleared, same); err != nil {
		t.Fatalf("an empty configured body did not clear it: %v", err)
	}
	if got := f.last().Body["request_body"]; got != "" {
		t.Fatalf("body sent = %#v", got)
	}
	if got := f.objects["monitors/"+state.ID.ValueString()]["request_body"]; got != "" {
		t.Fatalf("the body is still %v", got)
	}
}

func TestTheRequestBodyIsNeverReadBack(t *testing.T) {
	_, d := newFake(t)
	plan := newMonitorPlan("API", "https://api.example/")
	plan.RequestBody = types.StringValue("secret-body")

	state, _ := monitorCreate(ctx, d, plan)
	if state.RequestBody.ValueString() != "secret-body" {
		t.Fatalf("body = %v", state.RequestBody)
	}
	again, _ := monitorRead(ctx, d, state)
	if again.RequestBody.ValueString() != "secret-body" {
		t.Fatal("a read lost the body Terraform holds")
	}
}

func TestAHeartbeatURLIsReadAndIsTheOnlyPlaceItAppears(t *testing.T) {
	_, d := newFake(t)
	plan := newMonitorPlan("Nightly", "")
	plan.CheckType, plan.Target = types.StringValue("heartbeat"), types.StringNull()

	state, err := monitorCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.HeartbeatURL.ValueString(), "/hb/") || state.GracePeriodSeconds.ValueInt64() != 300 {
		t.Fatalf("state = %+v", state)
	}
	if !state.HTTPMethod.IsNull() {
		t.Fatal("an http attribute was set on a heartbeat monitor")
	}
}

func TestMonitorInAnotherOrganizationUsesItsPath(t *testing.T) {
	f, d := newFake(t)
	plan := newMonitorPlan("Client site", "https://client.example/")
	plan.OrganizationID = types.StringValue("11111111-2222-4333-8444-555555555555")

	if _, err := monitorCreate(ctx, d, plan); err != nil {
		t.Fatal(err)
	}
	if got := f.last().Path; got != "/v1/organizations/11111111-2222-4333-8444-555555555555/monitors" {
		t.Fatalf("path = %s", got)
	}
}

func TestA422BecomesADiagnosticWithItsFields(t *testing.T) {
	// The fake has no validation; use an API that refuses.
	d := refusing(t, 422, `{"title":"Validation failed","errors":{"target":["The target must be a URL."]}}`)
	_, err := monitorCreate(ctx, d, newMonitorPlan("x", "nope"))
	if err == nil || !strings.Contains(err.Error(), "target: The target must be a URL.") {
		t.Fatalf("err = %v", err)
	}
}

// ---- alert channel ---------------------------------------------------------------

func channelPlan(typ, dest string) alertChannelModel {
	m := nullChannel()
	m.ID, m.OrganizationID = types.StringUnknown(), types.StringUnknown()
	m.Name, m.ChannelType, m.Destination = types.StringValue("Ops"), types.StringValue(typ), types.StringValue(dest)
	return m
}

func TestAChannelIsAlwaysCreatedWithNoRoutes(t *testing.T) {
	f, d := newFake(t)

	got, err := alertChannelCreate(ctx, d, channelPlan("email", "ops@example.com"))
	if err != nil {
		t.Fatal(err)
	}

	b := f.last().Body
	ids, ok := b["monitor_ids"].([]any)
	if !ok || len(ids) != 0 {
		t.Fatalf("monitor_ids = %v: without it the API routes the channel to EVERY monitor", b["monitor_ids"])
	}
	if got.ID.ValueString() == "" || got.Destination.ValueString() != "ops@example.com" || got.Deliverable.IsUnknown() {
		t.Fatalf("state = %+v", got)
	}
	if !got.Verified.IsNull() {
		t.Fatal("verified is only for sms")
	}
}

func TestASecretDestinationIsKeptNotTheMask(t *testing.T) {
	_, d := newFake(t)
	url := "https://hooks.slack.com/services/T000/B000/SECRETSECRET"

	state, err := alertChannelCreate(ctx, d, channelPlan("slack", url))
	if err != nil {
		t.Fatal(err)
	}
	if state.Destination.ValueString() != url {
		t.Fatalf("destination = %q: the API's mask replaced the secret", state.Destination.ValueString())
	}
	again, _ := alertChannelRead(ctx, d, state)
	if again.Destination.ValueString() != url {
		t.Fatal("a read put the mask over the secret")
	}
}

func TestAnImportedSecretChannelShowsTheMaskUntilTheConfigurationSetsIt(t *testing.T) {
	m := nullChannel()
	got := m.fromAPI(apiChannel{ID: "x", ChannelType: "slack", Destination: "hooks.slack.com …abcd", Enabled: true})

	if got.Destination.ValueString() != "hooks.slack.com …abcd" {
		t.Fatalf("destination = %v", got.Destination)
	}
}

func TestSMSSendsItsConsentAndStaysUnverified(t *testing.T) {
	f, d := newFake(t)
	plan := channelPlan("sms", "+972 50-123-4567")
	plan.SMSConsent = types.BoolValue(true)

	state, err := alertChannelCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if f.last().Body["sms_consent"] != true {
		t.Fatalf("body = %v", f.last().Body)
	}
	if state.Verified.IsNull() || state.Verified.ValueBool() {
		t.Fatal("a new sms channel must read as unverified")
	}
	// The API normalises the number; the configured spelling is kept, so no diff.
	if state.Destination.ValueString() != "+972 50-123-4567" {
		t.Fatalf("destination = %q", state.Destination.ValueString())
	}
}

func TestWebhookSecretIsSentAndNeverReadBack(t *testing.T) {
	f, d := newFake(t)
	plan := channelPlan("webhook", "https://hooks.example/in")
	plan.WebhookSecret = types.StringValue("0123456789abcdef-secret")

	state, err := alertChannelCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if f.last().Body["webhook_secret"] != "0123456789abcdef-secret" || state.WebhookSecret.ValueString() != "0123456789abcdef-secret" {
		t.Fatalf("secret lost: body %v, state %v", f.last().Body, state.WebhookSecret)
	}
}

func TestChannelUpdateSendsOnlyChangesAndConsentOnlyWithANewNumber(t *testing.T) {
	f, d := newFake(t)
	plan := channelPlan("sms", "+972501234567")
	plan.SMSConsent = types.BoolValue(true)
	state, _ := alertChannelCreate(ctx, d, plan)

	rename := state
	rename.Name = types.StringValue("Night shift")
	if _, err := alertChannelUpdate(ctx, d, rename, state); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.last().Body, map[string]any{"name": "Night shift"}) {
		t.Fatalf("body = %v", f.last().Body)
	}

	renumber := state
	renumber.Destination = types.StringValue("+972509999999")
	if _, err := alertChannelUpdate(ctx, d, renumber, state); err != nil {
		t.Fatal(err)
	}
	if b := f.last().Body; b["destination"] != "+972509999999" {
		t.Fatalf("body = %v", b)
	}
}

func TestChannelEnabledCanBeSwitchedOff(t *testing.T) {
	f, d := newFake(t)
	state, _ := alertChannelCreate(ctx, d, channelPlan("email", "ops@example.com"))

	off := state
	off.Enabled = types.BoolValue(false)
	got, err := alertChannelUpdate(ctx, d, off, state)
	if err != nil || got.Enabled.ValueBool() || f.last().Body["enabled"] != false {
		t.Fatalf("got %+v, err %v, body %v", got, err, f.last().Body)
	}
}

func TestChannelDeleteAndGone(t *testing.T) {
	_, d := newFake(t)
	state, _ := alertChannelCreate(ctx, d, channelPlan("email", "ops@example.com"))

	if err := alertChannelDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
	if _, err := alertChannelRead(ctx, d, state); !client.IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if err := alertChannelDelete(ctx, d, state); err != nil {
		t.Fatalf("deleting a gone channel must succeed: %v", err)
	}
}

func TestOnlyChannelsThatHoldASecretKeepWhatWasWritten(t *testing.T) {
	for typ, want := range map[string]bool{"slack": true, "teams": true, "discord": true, "pagerduty": true, "email": false, "webhook": false, "sms": false, "telegram": false, "push": false} {
		if holdsSecret(typ) != want {
			t.Errorf("holdsSecret(%s) = %v", typ, !want)
		}
	}
}

// ---- monitor routing -----------------------------------------------------------------

func routeSet(rows ...[3]any) types.Set {
	var vals []attr.Value
	for _, r := range rows {
		vals = append(vals, types.ObjectValueMust(routeAttrTypes, map[string]attr.Value{
			"alert_channel_id": types.StringValue(r[0].(string)), "delay_seconds": types.Int64Value(int64(r[1].(int))), "on_severity": types.StringValue(r[2].(string)),
		}))
	}
	return types.SetValueMust(routeObjectType, vals)
}

func TestRoutingReplacesTheWholeListInOnePutSortedByDelay(t *testing.T) {
	f, d := newFake(t)
	mon, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))

	got, err := routingPut(ctx, d, mon.ID.ValueString(), routeSet(
		[3]any{"chan-b", 600, "down"}, [3]any{"chan-a", 0, "both"}))
	if err != nil {
		t.Fatal(err)
	}

	c := f.last()
	if c.Method != "PUT" || c.Path != "/v1/monitors/"+mon.ID.ValueString()+"/routes" {
		t.Fatalf("call = %+v", c)
	}
	rows := c.Body["routes"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["alert_channel_id"] != "chan-a" || rows[1].(map[string]any)["delay_seconds"] != float64(600) {
		t.Fatalf("routes = %v", rows)
	}
	if !got.Equal(routeSet([3]any{"chan-b", 600, "down"}, [3]any{"chan-a", 0, "both"})) {
		t.Fatalf("state = %v: a set is compared without order", got)
	}
}

func TestRoutingDeleteSendsAnEmptyList(t *testing.T) {
	f, d := newFake(t)
	mon, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))
	if _, err := routingPut(ctx, d, mon.ID.ValueString(), routeSet([3]any{"chan-a", 0, "down"})); err != nil {
		t.Fatal(err)
	}

	if err := routingDelete(ctx, d, mon.ID.ValueString()); err != nil {
		t.Fatal(err)
	}
	if rows := f.last().Body["routes"].([]any); len(rows) != 0 {
		t.Fatalf("routes = %v", rows)
	}
	got, _ := routingRead(ctx, d, mon.ID.ValueString())
	if len(got.Elements()) != 0 {
		t.Fatalf("routes left: %v", got)
	}
}

func TestRoutingReadOfAGoneMonitorIsHandled(t *testing.T) {
	_, d := newFake(t)
	if err := routingDelete(ctx, d, "id-zzz"); err != nil {
		t.Fatalf("removing the routes of a gone monitor must succeed: %v", err)
	}
}

func TestRoutingReadsWhatTheAPIHolds(t *testing.T) {
	_, d := newFake(t)
	mon, _ := monitorCreate(ctx, d, newMonitorPlan("Shop", "https://shop.example/"))
	if _, err := routingPut(ctx, d, mon.ID.ValueString(), routeSet([3]any{"chan-a", 0, "down"})); err != nil {
		t.Fatal(err)
	}

	got, err := routingRead(ctx, d, mon.ID.ValueString())
	if err != nil || !got.Equal(routeSet([3]any{"chan-a", 0, "down"})) {
		t.Fatalf("got %v, err %v", got, err)
	}
}

// ---- maintenance window ------------------------------------------------------------------

func windowPlan() maintenanceWindowModel {
	m := nullWindow()
	m.ID, m.OrganizationID = types.StringUnknown(), types.StringUnknown()
	m.Title = types.StringValue("Deploy")
	m.StartsAt, m.EndsAt = types.StringValue("2026-12-05T22:00:00Z"), types.StringValue("2026-12-05T23:00:00Z")
	return m
}

func TestWindowIsWrittenWithExplicitTimesAndNoDurationShortcut(t *testing.T) {
	f, d := newFake(t)

	state, err := windowCreate(ctx, d, windowPlan())
	if err != nil {
		t.Fatal(err)
	}

	b := f.last().Body
	if _, has := b["duration_minutes"]; has {
		t.Fatal("duration_minutes is a create shortcut the API never reads back")
	}
	if _, has := b["monitors"]; has {
		t.Fatal("monitors was sent although it was left out: an empty list means every monitor")
	}
	if b["starts_at"] != "2026-12-05T22:00:00Z" || b["ends_at"] != "2026-12-05T23:00:00Z" || b["title"] != "Deploy" {
		t.Fatalf("body = %v", b)
	}
	// The API answers +00:00; the configured Z spelling is kept, so there is no diff.
	if state.StartsAt.ValueString() != "2026-12-05T22:00:00Z" || state.EndsAt.ValueString() != "2026-12-05T23:00:00Z" {
		t.Fatalf("times = %v, %v", state.StartsAt, state.EndsAt)
	}
	if !state.Monitors.IsNull() {
		t.Fatal("an empty monitors answer must stay null")
	}
}

func TestWindowTimeThatReallyChangedIsRead(t *testing.T) {
	if got := keepTime(types.StringValue("2026-12-05T22:00:00Z"), "2026-12-06T01:00:00+00:00"); got.ValueString() != "2026-12-06T01:00:00+00:00" {
		t.Fatalf("got %v", got)
	}
	if !sameInstant("2026-12-05T22:00:00Z", "2026-12-06T00:00:00+02:00") {
		t.Fatal("the same moment in another zone is not a change")
	}
}

func TestWindowForSomeMonitorsAndWidenedToAll(t *testing.T) {
	f, d := newFake(t)
	plan := windowPlan()
	plan.Monitors = strSet([]string{"mon-1", "mon-2"})
	state, err := windowCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if got := toStrings(f.last().Body["monitors"]); !reflect.DeepEqual(got, []string{"mon-1", "mon-2"}) {
		t.Fatalf("monitors = %v", got)
	}

	widen := state
	widen.Monitors = types.SetNull(types.StringType)
	next, err := windowUpdate(ctx, d, widen, state)
	if err != nil {
		t.Fatal(err)
	}
	if rows, ok := f.last().Body["monitors"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("body = %v: removing monitors means an empty list", f.last().Body)
	}
	if !next.Monitors.IsNull() {
		t.Fatalf("monitors = %v", next.Monitors)
	}
}

func TestWindowUpdateSendsOnlyTheChange(t *testing.T) {
	f, d := newFake(t)
	state, _ := windowCreate(ctx, d, windowPlan())

	plan := state
	plan.EndsAt = types.StringValue("2026-12-06T00:00:00Z")
	if _, err := windowUpdate(ctx, d, plan, state); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.last().Body, map[string]any{"ends_at": "2026-12-06T00:00:00Z"}) {
		t.Fatalf("body = %v", f.last().Body)
	}
}

func TestTheFreePlanSentenceIsTheDiagnosticForAWindow(t *testing.T) {
	f, d := newFake(t)
	f.freePlan = true

	_, err := windowCreate(ctx, d, windowPlan())
	if err == nil || !strings.Contains(err.Error(), "Your Free plan does not include maintenance windows.") || client.Status(err) != 403 {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatal("the key is in the diagnostic")
	}
}

func TestWindowDeleteAndGone(t *testing.T) {
	_, d := newFake(t)
	state, _ := windowCreate(ctx, d, windowPlan())

	if err := windowDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
	if _, err := windowRead(ctx, d, state); !client.IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if err := windowDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
}

// ---- status page -----------------------------------------------------------------------------

func pagePlan() statusPageModel {
	m := nullPage()
	m.ID, m.OrganizationID = types.StringUnknown(), types.StringUnknown()
	m.Slug, m.Title = types.StringValue("acme"), types.StringValue("Acme status")
	return m
}

func TestStatusPageCreateReadsTheComputedValues(t *testing.T) {
	f, d := newFake(t)

	state, err := pageCreate(ctx, d, pagePlan())
	if err != nil {
		t.Fatal(err)
	}

	b := f.last().Body
	if b["slug"] != "acme" || b["title"] != "Acme status" || b["is_public"] != true {
		t.Fatalf("body = %v", b)
	}
	if _, has := b["components"]; has {
		t.Fatal("components was sent although none were configured")
	}
	if !strings.HasSuffix(state.PublicURL.ValueString(), "/status/acme") || state.PasswordProtected.ValueBool() || !state.CustomDomain.IsNull() {
		t.Fatalf("state = %+v", state)
	}
	for name, v := range attrs(state) {
		if v.IsUnknown() {
			t.Errorf("%s is still unknown", name)
		}
	}
}

func TestStatusPagePasswordIsSentAndNeverReadBack(t *testing.T) {
	f, d := newFake(t)
	plan := pagePlan()
	plan.Password = types.StringValue("correct horse battery")

	state, err := pageCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if f.last().Body["password"] != "correct horse battery" || state.Password.ValueString() != "correct horse battery" || !state.PasswordProtected.ValueBool() {
		t.Fatalf("body %v, state %+v", f.last().Body, state)
	}
	again, _ := pageRead(ctx, d, state)
	if again.Password.ValueString() != "correct horse battery" {
		t.Fatal("a read lost the password Terraform holds")
	}

	// Removing it from the configuration removes it on the server.
	none := state
	none.Password = types.StringNull()
	if _, err := pageUpdate(ctx, d, none, state); err != nil {
		t.Fatal(err)
	}
	if v, ok := f.last().Body["password"]; !ok || v != nil {
		t.Fatalf("body = %v, want password: null", f.last().Body)
	}
}

func TestStatusPageComponentsAreWrittenAndRemoved(t *testing.T) {
	f, d := newFake(t)
	plan := pagePlan()
	plan.Components = types.SetValueMust(componentObjectType, []attr.Value{
		component("mon-2", sp("Checkout"), 2), component("mon-1", nil, 1),
	})

	state, err := pageCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	rows := f.last().Body["components"].([]any)
	if len(rows) != 2 || rows[0].(map[string]any)["monitor_id"] != "mon-1" {
		t.Fatalf("components = %v, want ordered by display_order", rows)
	}
	if _, has := rows[0].(map[string]any)["display_name"]; has {
		t.Fatal("an unset display_name was sent")
	}
	if len(state.Components.Elements()) != 2 {
		t.Fatalf("state = %v", state.Components)
	}

	none := state
	none.Components = types.SetNull(componentObjectType)
	next, err := pageUpdate(ctx, d, none, state)
	if err != nil {
		t.Fatal(err)
	}
	if rows, ok := f.last().Body["components"].([]any); !ok || len(rows) != 0 {
		t.Fatalf("body = %v: removing components means an empty list", f.last().Body)
	}
	if !next.Components.IsNull() {
		t.Fatalf("components = %v", next.Components)
	}
}

func TestStatusPageCustomDomainGivesStatusAndRecords(t *testing.T) {
	_, d := newFake(t)
	plan := pagePlan()
	plan.CustomDomain = types.StringValue("status.acme.example")

	state, err := pageCreate(ctx, d, plan)
	if err != nil {
		t.Fatal(err)
	}
	if state.DomainStatus.ValueString() != "pending" || !strings.Contains(state.DomainRecords.ValueString(), "cname.example") {
		t.Fatalf("state = %+v", state)
	}
	// Taking the domain off sends null.
	off := state
	off.CustomDomain = types.StringNull()
	next, err := pageUpdate(ctx, d, off, state)
	if err != nil || !next.DomainStatus.IsNull() {
		t.Fatalf("next = %+v, err = %v", next, err)
	}
}

func TestStatusPageDeleteAndGone(t *testing.T) {
	_, d := newFake(t)
	state, _ := pageCreate(ctx, d, pagePlan())

	if err := pageDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
	if _, err := pageRead(ctx, d, state); !client.IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if err := pageDelete(ctx, d, state); err != nil {
		t.Fatal(err)
	}
}

// ---- schemas ----------------------------------------------------------------------------------

func allResources() map[string]resource.Resource {
	return map[string]resource.Resource{
		"monitor": NewMonitor(), "alert_channel": NewAlertChannel(), "monitor_routing": NewMonitorRouting(),
		"maintenance_window": NewMaintenanceWindow(), "status_page": NewStatusPage(),
	}
}

func TestEverySchemaIsValid(t *testing.T) {
	for name, r := range allResources() {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", name, resp.Diagnostics)
		}
		if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
			t.Errorf("%s: %v", name, diags)
		}
	}
}

// Secrets are Sensitive in the schema (decision D3): the state holds them, so Terraform must not print them.
func TestEverySecretAttributeIsSensitive(t *testing.T) {
	secrets := map[string][]string{
		"monitor":       {"request_headers", "request_body", "heartbeat_url"},
		"alert_channel": {"destination", "webhook_secret"},
		"status_page":   {"password"},
	}
	for name, attrs := range secrets {
		var resp resource.SchemaResponse
		allResources()[name].Schema(ctx, resource.SchemaRequest{}, &resp)
		for _, a := range attrs {
			if !resp.Schema.Attributes[a].IsSensitive() {
				t.Errorf("%s.%s is not Sensitive", name, a)
			}
		}
	}
	// And nothing sensitive is called something else by accident: any attribute with one of these words is Sensitive.
	for name, r := range allResources() {
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		for attrName, a := range resp.Schema.Attributes {
			if (strings.Contains(attrName, "secret") || attrName == "password" || attrName == "api_key" || strings.HasSuffix(attrName, "_token")) && !a.IsSensitive() {
				t.Errorf("%s.%s looks like a secret but is not Sensitive", name, attrName)
			}
		}
	}
}

func TestEveryResourceHasOrganizationIDThatReplaces(t *testing.T) {
	for name, r := range allResources() {
		if name == "monitor_routing" {
			continue // routes belong to a monitor, which carries its organization
		}
		var resp resource.SchemaResponse
		r.Schema(ctx, resource.SchemaRequest{}, &resp)
		a, ok := resp.Schema.Attributes["organization_id"]
		if !ok || !a.IsOptional() || !a.IsComputed() {
			t.Errorf("%s has no optional organization_id", name)
		}
	}
}
