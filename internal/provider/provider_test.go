package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var ctx = context.Background()

// A made-up key. No real key is used in any test.
const testKey = "mon_live_FAKEKEY0123456789abcdef"

func schemaOf(t *testing.T) provider.SchemaResponse {
	t.Helper()
	var resp provider.SchemaResponse
	New("test")().Schema(ctx, provider.SchemaRequest{}, &resp)
	return resp
}

func configure(t *testing.T, m providerModel) provider.ConfigureResponse {
	t.Helper()
	s := schemaOf(t).Schema
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	if d := st.Set(ctx, m); d.HasError() {
		t.Fatal(d)
	}
	resp := provider.ConfigureResponse{}
	New("1.2.3")().Configure(ctx, provider.ConfigureRequest{Config: tfsdk.Config{Schema: s, Raw: st.Raw}}, &resp)
	return resp
}

func nullModel() providerModel {
	return providerModel{APIKey: types.StringNull(), APIURL: types.StringNull(), OrganizationID: types.StringNull(), MaxRetries: types.Int64Null()}
}

func TestTheProviderIsCalledTwelvehappyAndListsItsFiveResourcesAndTwoDataSources(t *testing.T) {
	p := New("1.2.3")()
	var meta provider.MetadataResponse
	p.Metadata(ctx, provider.MetadataRequest{}, &meta)
	if meta.TypeName != "twelvehappy" || meta.Version != "1.2.3" {
		t.Fatalf("meta = %+v", meta)
	}

	var names []string
	for _, f := range p.Resources(ctx) {
		var resp resource.MetadataResponse
		f().Metadata(ctx, resource.MetadataRequest{ProviderTypeName: meta.TypeName}, &resp)
		names = append(names, resp.TypeName)
	}
	want := "twelvehappy_monitor twelvehappy_alert_channel twelvehappy_monitor_routing twelvehappy_maintenance_window twelvehappy_status_page"
	if strings.Join(names, " ") != want {
		t.Fatalf("resources = %v", names)
	}

	names = nil
	for _, f := range p.DataSources(ctx) {
		var resp datasource.MetadataResponse
		f().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: meta.TypeName}, &resp)
		names = append(names, resp.TypeName)
	}
	if strings.Join(names, " ") != "twelvehappy_organization twelvehappy_monitor" {
		t.Fatalf("data sources = %v", names)
	}
}

// No resource type may start with a digit: "12happy_monitor" cannot even be written in HCL.
func TestResourceTypesStartWithALetter(t *testing.T) {
	for _, f := range New("x")().Resources(ctx) {
		var resp resource.MetadataResponse
		f().Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "twelvehappy"}, &resp)
		if c := resp.TypeName[0]; c >= '0' && c <= '9' {
			t.Fatalf("%s starts with a digit", resp.TypeName)
		}
	}
}

func TestTheProviderSchemaIsValidAndTheKeyIsSensitive(t *testing.T) {
	resp := schemaOf(t)
	if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatal(d)
	}
	if !resp.Schema.Attributes["api_key"].IsSensitive() {
		t.Fatal("api_key must be Sensitive")
	}
	for _, name := range []string{"api_key", "api_url", "organization_id", "max_retries"} {
		if !resp.Schema.Attributes[name].IsOptional() {
			t.Errorf("%s must be optional", name)
		}
	}
}

func TestTheKeyIsReadFromTheEnvironmentWhenNotSet(t *testing.T) {
	t.Setenv("TWELVEHAPPY_API_KEY", testKey)
	t.Setenv("TWELVEHAPPY_API_URL", "")

	resp := configure(t, nullModel())

	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	data, ok := resp.ResourceData.(*client.Data)
	if !ok || data.OrganizationID != "me" {
		t.Fatalf("ResourceData = %#v: the default organization is \"me\"", resp.ResourceData)
	}
	if resp.DataSourceData != resp.ResourceData {
		t.Fatal("resources and data sources must share one client")
	}
}

func TestAKeyInTheConfigurationWinsAndOrganizationIDIsPassedOn(t *testing.T) {
	t.Setenv("TWELVEHAPPY_API_KEY", "")
	m := nullModel()
	m.APIKey = types.StringValue(testKey)
	m.OrganizationID = types.StringValue("11111111-2222-4333-8444-555555555555")
	m.MaxRetries = types.Int64Value(2)

	resp := configure(t, m)

	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if data := resp.ResourceData.(*client.Data); data.OrganizationID != "11111111-2222-4333-8444-555555555555" {
		t.Fatalf("organization = %s", data.OrganizationID)
	}
}

func TestAMissingKeyIsAClearErrorThatNamesTheEnvironmentVariable(t *testing.T) {
	t.Setenv("TWELVEHAPPY_API_KEY", "")

	resp := configure(t, nullModel())

	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "TWELVEHAPPY_API_KEY") {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
}

func TestAnUnknownKeyIsExplained(t *testing.T) {
	m := nullModel()
	m.APIKey = types.StringUnknown()

	resp := configure(t, m)

	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Summary(), "Unknown api_key") {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
}

func TestABadURLIsRefusedWithoutEchoingTheKey(t *testing.T) {
	for _, url := range []string{"http://example.com/v1", "ftp://x", "nonsense"} {
		m := nullModel()
		m.APIKey = types.StringValue(testKey)
		m.APIURL = types.StringValue(url)

		resp := configure(t, m)

		if !resp.Diagnostics.HasError() {
			t.Errorf("%s was accepted", url)
		}
		for _, d := range resp.Diagnostics {
			if strings.Contains(d.Summary()+d.Detail(), testKey) {
				t.Errorf("the key is in a diagnostic: %v", d)
			}
		}
	}
}
