package datasources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var ctx = context.Background()

// A made-up key. No real key is used in any test.
const testKey = "mon_live_FAKEKEY0123456789abcdef"

func fakeAPI(t *testing.T, monitors []map[string]any, perPage int) (*client.Data, *[]string) {
	t.Helper()
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		out := func(v any) {
			if err := json.NewEncoder(w).Encode(v); err != nil {
				t.Errorf("encode: %v", err)
			}
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/plan"):
			out(map[string]any{"data": map[string]any{"plan": "pro", "effective_limits": map[string]any{"min_interval_seconds": 30}}})
		case r.URL.Path == "/v1/organizations/me" || strings.HasPrefix(r.URL.Path, "/v1/organizations/o-") && !strings.HasSuffix(r.URL.Path, "/monitors"):
			out(map[string]any{"data": map[string]any{"id": "o-1", "parent_org_id": nil, "kind": "direct", "name": "Acme"}})
		case strings.HasSuffix(r.URL.Path, "/monitors"):
			q := strings.ToLower(r.URL.Query().Get("q"))
			var match []map[string]any
			for _, m := range monitors {
				if strings.Contains(strings.ToLower(m["name"].(string)), q) {
					match = append(match, m)
				}
			}
			// Page through them: perPage at a time, the cursor is the offset.
			start := 0
			if c := r.URL.Query().Get("cursor"); c != "" {
				for i, m := range match {
					if m["id"] == c {
						start = i
					}
				}
			}
			end := start + perPage
			var next any
			if end < len(match) {
				next = match[end]["id"]
			} else {
				end = len(match)
			}
			out(map[string]any{"data": match[start:end], "meta": map[string]any{"next_cursor": next}})
		case strings.HasPrefix(r.URL.Path, "/v1/monitors/"):
			id := strings.TrimPrefix(r.URL.Path, "/v1/monitors/")
			for _, m := range monitors {
				if m["id"] == id {
					out(map[string]any{"data": m})
					return
				}
			}
			w.WriteHeader(404)
			out(map[string]any{"title": "Not found"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{APIKey: testKey, BaseURL: srv.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	return &client.Data{Client: c, OrganizationID: "me"}, &paths
}

func mon(id, name string) map[string]any {
	return map[string]any{
		"id": id, "organization_id": "o-1", "name": name, "check_type": "http", "target": "https://" + id + ".example/",
		"status": "up", "is_paused": false, "schedule": map[string]any{"interval_seconds": 60},
	}
}

func TestTheOrganizationDataSourceReadsTheKeysOwnOrganizationAndItsPlan(t *testing.T) {
	d, paths := fakeAPI(t, nil, 100)

	got, err := readOrganization(ctx, d, types.StringNull())
	if err != nil {
		t.Fatal(err)
	}
	if got.Name.ValueString() != "Acme" || got.Kind.ValueString() != "direct" || got.Plan.ValueString() != "pro" || got.MinInterval.ValueInt64() != 30 || !got.ParentID.IsNull() {
		t.Fatalf("got = %+v", got)
	}
	if (*paths)[0] != "/v1/organizations/me" {
		t.Fatalf("paths = %v", *paths)
	}
}

func TestTheMonitorDataSourceFindsByID(t *testing.T) {
	d, _ := fakeAPI(t, []map[string]any{mon("m-1", "Shop")}, 100)

	got, err := readMonitor(ctx, d, monitorModel{ID: types.StringValue("m-1"), Name: types.StringNull(), OrganizationID: types.StringNull()})
	if err != nil || got.Name.ValueString() != "Shop" || got.IntervalSeconds.ValueInt64() != 60 || got.Status.ValueString() != "up" {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
}

func TestTheMonitorDataSourceFindsByExactNameNotSubstring(t *testing.T) {
	d, _ := fakeAPI(t, []map[string]any{mon("m-1", "Shop"), mon("m-2", "Shop (EU)"), mon("m-3", "Blog")}, 100)

	got, err := readMonitor(ctx, d, monitorModel{ID: types.StringNull(), Name: types.StringValue("Shop"), OrganizationID: types.StringNull()})
	if err != nil || got.ID.ValueString() != "m-1" {
		t.Fatalf("got = %+v, err = %v: the search matches substrings, the name must match exactly", got, err)
	}
}

func TestTheMonitorDataSourceRefusesNoneAndSeveral(t *testing.T) {
	d, _ := fakeAPI(t, []map[string]any{mon("m-1", "Shop"), mon("m-2", "Shop")}, 100)

	_, err := readMonitor(ctx, d, monitorModel{ID: types.StringNull(), Name: types.StringValue("Shop"), OrganizationID: types.StringNull()})
	if err == nil || !strings.Contains(err.Error(), "2 monitors are named") {
		t.Fatalf("err = %v", err)
	}
	_, err = readMonitor(ctx, d, monitorModel{ID: types.StringNull(), Name: types.StringValue("Nothing"), OrganizationID: types.StringNull()})
	if err == nil || !strings.Contains(err.Error(), "no monitor is named") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheMonitorDataSourceFollowsPagesAndUsesTheGivenOrganization(t *testing.T) {
	var many []map[string]any
	for _, id := range []string{"m-1", "m-2", "m-3"} {
		many = append(many, mon(id, "Shop "+id))
	}
	many = append(many, mon("m-4", "Shop"))
	d, paths := fakeAPI(t, many, 2)

	got, err := readMonitor(ctx, d, monitorModel{ID: types.StringNull(), Name: types.StringValue("Shop"), OrganizationID: types.StringValue("o-9")})
	if err != nil || got.ID.ValueString() != "m-4" {
		t.Fatalf("got = %+v, err = %v", got, err)
	}
	if len(*paths) < 2 || !strings.HasPrefix((*paths)[0], "/v1/organizations/o-9/monitors?q=Shop") {
		t.Fatalf("paths = %v", *paths)
	}
}

func TestTheSchemasAreValidAndTheMonitorNeedsExactlyOneOfIDAndName(t *testing.T) {
	for name, ds := range map[string]datasource.DataSource{"organization": NewOrganization(), "monitor": NewMonitor()} {
		var resp datasource.SchemaResponse
		ds.Schema(ctx, datasource.SchemaRequest{}, &resp)
		if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
			t.Errorf("%s: %v", name, d)
		}
	}

	ds := NewMonitor().(datasource.DataSourceWithConfigValidators)
	var resp datasource.SchemaResponse
	NewMonitor().Schema(ctx, datasource.SchemaRequest{}, &resp)
	run := func(id, name types.String) bool {
		m := monitorModel{
			ID: id, Name: name, OrganizationID: types.StringNull(), CheckType: types.StringNull(), Target: types.StringNull(),
			Status: types.StringNull(), IsPaused: types.BoolNull(), IntervalSeconds: types.Int64Null(),
		}
		st := tfsdk.State{Schema: resp.Schema, Raw: tftypes.NewValue(resp.Schema.Type().TerraformType(ctx), nil)}
		if d := st.Set(ctx, m); d.HasError() {
			t.Fatal(d)
		}
		var vr datasource.ValidateConfigResponse
		ds.ConfigValidators(ctx)[0].ValidateDataSource(ctx, datasource.ValidateConfigRequest{Config: tfsdk.Config{Schema: resp.Schema, Raw: st.Raw}}, &vr)
		return vr.Diagnostics.HasError()
	}
	if !run(types.StringNull(), types.StringNull()) {
		t.Error("neither id nor name was accepted")
	}
	if !run(types.StringValue("m-1"), types.StringValue("Shop")) {
		t.Error("both id and name were accepted")
	}
	if run(types.StringValue("m-1"), types.StringNull()) || run(types.StringNull(), types.StringValue("Shop")) {
		t.Error("one of them was refused")
	}
}
