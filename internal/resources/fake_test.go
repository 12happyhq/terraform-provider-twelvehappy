package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

// A made-up key. No real key is used in any test.
const testKey = "mon_live_FAKEKEY0123456789abcdef"

// call is one request the fake saw.
type call struct {
	Method, Path string
	Body         map[string]any
}

// fakeAPI plays the parts of the 12happy API the provider uses, with the habits that
// matter: a plan floor on the interval, "+00:00" times, masked secrets, PHP's empty
// array for an empty map, and problem+json errors.
type fakeAPI struct {
	t   *testing.T
	srv *httptest.Server

	mu       sync.Mutex
	calls    []call
	n        int
	objects  map[string]map[string]any // id -> stored object, by kind prefix
	routes   map[string][]map[string]any
	floor    int64
	freePlan bool // maintenance windows refused with the plan sentence
}

var route = regexp.MustCompile(`^/v1(?:/organizations/([^/]+))?/([a-z-]+)(?:/([^/]+))?(?:/(routes))?$`)

func newFake(t *testing.T) (*fakeAPI, *client.Data) {
	t.Helper()
	f := &fakeAPI{t: t, objects: map[string]map[string]any{}, routes: map[string][]map[string]any{}, floor: 300}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	c, err := client.New(client.Config{APIKey: testKey, BaseURL: f.srv.URL + "/v1", MaxRetries: 0})
	if err != nil {
		t.Fatal(err)
	}
	return f, &client.Data{Client: c, OrganizationID: "me"}
}

func (f *fakeAPI) last() call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func (f *fakeAPI) count(method, pathPrefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c.Method == method && strings.HasPrefix(c.Path, pathPrefix) {
			n++
		}
	}
	return n
}

func (f *fakeAPI) problem(w http.ResponseWriter, status int, title, detail string, fields map[string][]string, extra map[string]any) {
	body := map[string]any{"type": "about:blank", "title": title, "status": status, "detail": detail}
	if fields != nil {
		body["errors"] = fields
	}
	for k, v := range extra {
		body[k] = v
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		f.t.Errorf("encode: %v", err)
	}
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var body map[string]any
	if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			f.t.Errorf("request body is not JSON: %s", raw)
		}
	}
	f.calls = append(f.calls, call{r.Method, r.URL.Path, body})
	if r.Header.Get("Authorization") != "Bearer "+testKey {
		f.problem(w, 401, "Unauthenticated", "Invalid API key.", nil, nil)
		return
	}

	// /v1/organizations/{org}/plan and /v1/organizations/{org}
	if m := regexp.MustCompile(`^/v1/organizations/([^/]+)(/plan)?$`).FindStringSubmatch(r.URL.Path); m != nil {
		if m[2] == "/plan" {
			f.ok(w, 200, map[string]any{"plan": "free", "effective_limits": map[string]any{"min_interval_seconds": f.floor}})
			return
		}
		f.ok(w, 200, map[string]any{"id": "org-1", "parent_org_id": nil, "kind": "direct", "name": "Acme"})
		return
	}

	m := route.FindStringSubmatch(r.URL.Path)
	if m == nil {
		f.problem(w, 404, "Not found", "", nil, nil)
		return
	}
	org, kind, id, sub := m[1], m[2], m[3], m[4]
	if kind == "maintenance-windows" && f.freePlan && r.Method == "POST" {
		f.problem(w, 403, "Not on your plan", "Your Free plan does not include maintenance windows.", nil, map[string]any{"plan": "free"})
		return
	}

	if sub == "routes" {
		switch r.Method {
		case "PUT":
			if f.objects["monitors/"+id] == nil {
				f.problem(w, 404, "Not found", "", nil, nil)
				return
			}
			var rows []map[string]any
			for _, x := range body["routes"].([]any) {
				row := x.(map[string]any)
				rows = append(rows, row)
			}
			f.routes[id] = rows
		case "GET":
		}
		f.ok(w, 200, f.routes[id])
		return
	}

	key := kind + "/" + id
	switch {
	case r.Method == "POST" && id == "":
		f.n++
		newID := "id-" + string(rune('a'+f.n))
		obj := f.create(kind, org, newID, body)
		f.objects[kind+"/"+newID] = obj
		f.ok(w, 201, f.present(kind, obj))
	case r.Method == "GET" && id != "":
		if obj := f.objects[key]; obj != nil {
			f.ok(w, 200, f.present(kind, obj))
			return
		}
		f.problem(w, 404, "Not found", "", nil, nil)
	case r.Method == "PATCH":
		obj := f.objects[key]
		if obj == nil {
			f.problem(w, 404, "Not found", "", nil, nil)
			return
		}
		// Leak A of Trello #352: another host with headers stored needs the values entered again (or removed).
		if t, ok := body["target"].(string); ok && kind == "monitors" {
			if stored, _ := obj["request_headers"].(map[string]any); len(stored) > 0 && hostOf(t) != hostOf(fmt.Sprint(obj["target"])) {
				if _, sent := body["request_headers"]; !sent {
					f.problem(w, 422, "Cannot save", "Enter the header values again for the new address.", map[string][]string{"request_headers": {"Enter the header values again for the new address."}}, nil)
					return
				}
			}
			// Trello #356: a stored body does not move to another host on its own either.
			if stored, _ := obj["request_body"].(string); stored != "" && hostOf(t) != hostOf(fmt.Sprint(obj["target"])) {
				if _, sent := body["request_body"]; !sent {
					f.problem(w, 422, "Cannot save", "Send request_body again with the new address.", map[string][]string{"request_body": {"Send request_body again with the new address."}}, nil)
					return
				}
			}
		}
		f.apply(kind, obj, body)
		f.ok(w, 200, f.present(kind, obj))
	case r.Method == "DELETE":
		if f.objects[key] == nil {
			f.problem(w, 404, "Not found", "", nil, nil)
			return
		}
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		f.problem(w, 405, "Method not allowed", "", nil, nil)
	}
}

func (f *fakeAPI) ok(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]any{"data": data}); err != nil {
		f.t.Errorf("encode: %v", err)
	}
}

// create stores what the API would: the request, plus its own defaults.
func (f *fakeAPI) create(kind, org, id string, body map[string]any) map[string]any {
	if org == "me" || org == "" {
		org = "org-1"
	}
	obj := map[string]any{"id": id, "organization_id": org}
	switch kind {
	case "monitors":
		obj["interval_seconds"], obj["timeout_ms"] = float64(300), float64(30000)
		obj["region_mode"], obj["sensitivity"] = "default", "standard"
		obj["down_regions_required"], obj["down_consecutive"], obj["up_regions_required"], obj["up_consecutive"] = float64(1), float64(2), float64(1), float64(2)
		obj["http_method"], obj["follow_redirects"], obj["verify_tls"], obj["keyword_absent"] = "GET", true, true, false
		obj["expected_status_codes"] = []any{float64(200)}
		obj["regions"] = []any{"ams"}
		obj["ssl_expiry_warn_days"] = float64(14)
	case "alert-channels":
		obj["enabled"] = true
	case "maintenance-windows":
		obj["suppress"] = "alerts"
	case "status-pages":
		obj["is_public"], obj["subscriptions_enabled"], obj["notify_outages"], obj["notify_delay_minutes"] = true, false, false, float64(0)
	}
	f.apply(kind, obj, body)
	return obj
}

// hostOf is a URL's host without a leading www.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}

func (f *fakeAPI) apply(kind string, obj map[string]any, body map[string]any) {
	for k, v := range body {
		if k == "request_headers" && kind == "monitors" {
			// The mask sent back keeps the stored value of that name.
			stored, _ := obj[k].(map[string]any)
			if sent, ok := v.(map[string]any); ok {
				merged := map[string]any{}
				for name, val := range sent {
					if val == "********" {
						for sn, sv := range stored {
							if strings.EqualFold(sn, name) {
								val = sv
							}
						}
					}
					merged[name] = val
				}
				v = merged
			}
		}
		obj[k] = v
	}
	if kind == "monitors" {
		if n, ok := obj["interval_seconds"].(float64); ok && int64(n) < f.floor {
			obj["interval_seconds"] = float64(f.floor) // raised by the API
		}
	}
}

// present is the JSON the API answers with, in its own shape.
func (f *fakeAPI) present(kind string, o map[string]any) map[string]any {
	switch kind {
	case "monitors":
		out := map[string]any{
			"id": o["id"], "organization_id": o["organization_id"], "name": o["name"], "check_type": o["check_type"], "target": o["target"],
			"status": "up", "is_paused": false,
			"schedule": map[string]any{
				"interval_seconds": o["interval_seconds"], "timeout_ms": o["timeout_ms"], "region_mode": o["region_mode"],
				"home_region": "ams", "regions": o["regions"], "sensitivity": o["sensitivity"],
				"down_regions_required": o["down_regions_required"], "down_consecutive": o["down_consecutive"],
				"up_regions_required": o["up_regions_required"], "up_consecutive": o["up_consecutive"],
			},
			"degraded_above_ms": o["degraded_above_ms"], "ssl_expiry_warn_days": o["ssl_expiry_warn_days"],
		}
		switch o["check_type"] {
		case "http", "keyword":
			// The API shows the names only, every value as the mask (Trello #352).
			headers := any([]any{}) // PHP's empty array
			if stored, _ := o["request_headers"].(map[string]any); len(stored) > 0 {
				masked := map[string]any{}
				for name := range stored {
					masked[name] = "********"
				}
				headers = masked
			}
			out["http"] = map[string]any{
				"method": o["http_method"], "expected_status_codes": o["expected_status_codes"], "request_headers": headers,
				"keyword_match": o["keyword_match"], "keyword_absent": o["keyword_absent"],
				"follow_redirects": o["follow_redirects"], "verify_tls": o["verify_tls"],
			}
		case "heartbeat":
			out["heartbeat"] = map[string]any{"url": "https://be.example/hb/SECRETTOKEN", "grace_period_seconds": 300}
		}
		return out
	case "alert-channels":
		dest := o["destination"]
		switch o["channel_type"] {
		case "slack", "teams", "discord", "pagerduty":
			dest = "hooks.slack.com …" + "abcd" // the mask
		case "sms":
			dest = "+972501234567"
		}
		out := map[string]any{
			"id": o["id"], "organization_id": o["organization_id"], "name": o["name"], "channel_type": o["channel_type"],
			"destination": dest, "enabled": o["enabled"], "is_signed": o["webhook_secret"] != nil, "deliverable": o["channel_type"] != "sms",
			"verified": nil, "health": map[string]any{"paused": false},
		}
		if o["channel_type"] == "sms" {
			out["verified"] = false
		}
		return out
	case "maintenance-windows":
		out := map[string]any{
			"id": o["id"], "organization_id": o["organization_id"], "title": o["title"], "suppress": o["suppress"],
			"starts_at": toPHPTime(o["starts_at"]), "ends_at": toPHPTime(o["ends_at"]),
		}
		if m, ok := o["monitors"]; ok {
			out["monitors"] = m
		} else {
			out["monitors"] = []any{}
		}
		return out
	case "status-pages":
		comps := []any{}
		if c, ok := o["components"].([]any); ok {
			for _, x := range c {
				row := x.(map[string]any)
				comps = append(comps, map[string]any{"monitor_id": row["monitor_id"], "internal_name": "m", "display_name": row["display_name"], "display_order": row["display_order"]})
			}
		}
		out := map[string]any{
			"id": o["id"], "organization_id": o["organization_id"], "slug": o["slug"], "title": o["title"],
			"custom_domain": o["custom_domain"], "is_public": o["is_public"], "password_protected": o["password"] != nil,
			"public_url":            "https://app.example/status/" + o["slug"].(string),
			"subscriptions_enabled": o["subscriptions_enabled"], "notify_outages": o["notify_outages"], "notify_delay_minutes": o["notify_delay_minutes"],
			"components": comps, "domain": nil,
		}
		if o["custom_domain"] != nil {
			out["domain"] = map[string]any{"status": "pending", "records": []any{map[string]any{"type": "CNAME", "name": o["custom_domain"], "value": "cname.example"}}}
		}
		return out
	}
	return o
}

// toPHPTime spells a time the way Carbon does: +00:00, not Z.
func toPHPTime(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	return strings.Replace(s, "Z", "+00:00", 1)
}

// ---- model builders: every attribute null, with the right type ----------------------

func nullMonitor() monitorModel {
	return monitorModel{
		ID: types.StringNull(), OrganizationID: types.StringNull(), Name: types.StringNull(), CheckType: types.StringNull(), Target: types.StringNull(),
		IntervalSeconds: types.Int64Null(), TimeoutMs: types.Int64Null(), Regions: types.SetNull(types.StringType), RegionMode: types.StringNull(),
		DownRegionsRequired: types.Int64Null(), DownConsecutive: types.Int64Null(), UpRegionsRequired: types.Int64Null(), UpConsecutive: types.Int64Null(),
		Sensitivity: types.StringNull(), HTTPMethod: types.StringNull(), ExpectedStatusCodes: types.SetNull(types.Int64Type),
		RequestHeaders: types.MapNull(types.StringType), RequestBody: types.StringNull(), KeywordMatch: types.StringNull(), KeywordAbsent: types.BoolNull(),
		FollowRedirects: types.BoolNull(), VerifyTLS: types.BoolNull(), SSLExpiryWarnDays: types.Int64Null(), GracePeriodSeconds: types.Int64Null(),
		DegradedAboveMs: types.Int64Null(), DNSRecordTypes: types.SetNull(types.StringType), DNSWatchChanges: types.BoolNull(),
		VisualSensitivity: types.StringNull(), HomeRegion: types.StringNull(), HeartbeatURL: types.StringNull(),
	}
}

func unknownMonitorComputed(m monitorModel) monitorModel {
	m.ID, m.OrganizationID = types.StringUnknown(), types.StringUnknown()
	m.IntervalSeconds, m.TimeoutMs = types.Int64Unknown(), types.Int64Unknown()
	m.Regions, m.RegionMode = types.SetUnknown(types.StringType), types.StringUnknown()
	m.DownRegionsRequired, m.DownConsecutive = types.Int64Unknown(), types.Int64Unknown()
	m.UpRegionsRequired, m.UpConsecutive = types.Int64Unknown(), types.Int64Unknown()
	m.Sensitivity, m.HTTPMethod = types.StringUnknown(), types.StringUnknown()
	m.ExpectedStatusCodes = types.SetUnknown(types.Int64Type)
	m.KeywordAbsent, m.FollowRedirects, m.VerifyTLS = types.BoolUnknown(), types.BoolUnknown(), types.BoolUnknown()
	m.SSLExpiryWarnDays, m.GracePeriodSeconds = types.Int64Unknown(), types.Int64Unknown()
	m.DNSRecordTypes, m.DNSWatchChanges, m.VisualSensitivity = types.SetUnknown(types.StringType), types.BoolUnknown(), types.StringUnknown()
	m.HomeRegion, m.HeartbeatURL = types.StringUnknown(), types.StringUnknown()
	return m
}

func nullChannel() alertChannelModel {
	return alertChannelModel{
		ID: types.StringNull(), OrganizationID: types.StringNull(), Name: types.StringNull(), ChannelType: types.StringNull(), Destination: types.StringNull(),
		Enabled: types.BoolValue(true), WebhookSecret: types.StringNull(), SMSConsent: types.BoolNull(),
		Verified: types.BoolUnknown(), Deliverable: types.BoolUnknown(), Paused: types.BoolUnknown(),
	}
}

func nullWindow() maintenanceWindowModel {
	return maintenanceWindowModel{
		ID: types.StringNull(), OrganizationID: types.StringNull(), Title: types.StringNull(), StartsAt: types.StringNull(), EndsAt: types.StringNull(),
		Suppress: types.StringValue("alerts"), Monitors: types.SetNull(types.StringType),
	}
}

func nullPage() statusPageModel {
	return statusPageModel{
		ID: types.StringNull(), OrganizationID: types.StringNull(), Slug: types.StringNull(), Title: types.StringNull(), CustomDomain: types.StringNull(),
		IsPublic: types.BoolValue(true), Password: types.StringNull(), PasswordProtected: types.BoolUnknown(),
		SubscriptionsEnabled: types.BoolUnknown(), NotifyOutages: types.BoolUnknown(), NotifyDelayMinutes: types.Int64Value(0),
		Components: types.SetNull(componentObjectType), PublicURL: types.StringUnknown(), DomainStatus: types.StringUnknown(), DomainRecords: types.StringUnknown(),
	}
}

func component(monitorID string, name *string, order int64) attr.Value {
	n := types.StringNull()
	if name != nil {
		n = types.StringValue(*name)
	}
	return types.ObjectValueMust(componentAttrTypes, map[string]attr.Value{
		"monitor_id": types.StringValue(monitorID), "display_name": n, "display_order": types.Int64Value(order),
	})
}

var ctx = context.Background()

// refusing is an API that answers every call with one problem.
func refusing(t *testing.T, status int, body string) *client.Data {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("write: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{APIKey: testKey, BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	return &client.Data{Client: c, OrganizationID: "me"}
}
