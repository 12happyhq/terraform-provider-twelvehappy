// Package resources holds the provider's five resources. Each one keeps its
// create/read/update/delete logic in plain functions on a model and the client,
// so the tests can run them against a fake API without a Terraform binary; the
// methods the framework calls are thin wrappers around those.
package resources

import (
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

// configure takes the provider's data, or nothing while the provider is not configured yet.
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

// orgAttribute is the organization_id every resource has: set it to act in
// another organization (an Agency key managing a client workspace), leave it
// out for the provider's. Changing it means a new resource.
func orgAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Optional:            true,
		Computed:            true,
		MarkdownDescription: "The organization this resource lives in. Defaults to the provider's `organization_id`. Changing it recreates the resource.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.RequiresReplaceIfConfigured(),
			stringplanmodifier.UseStateForUnknown(),
		},
	}
}

func idAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: description,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// orgFor is the organization a call goes to: the resource's own, else the provider's.
func orgFor(d *client.Data, own types.String) string {
	if !own.IsNull() && !own.IsUnknown() && own.ValueString() != "" {
		return own.ValueString()
	}
	if d != nil && d.OrganizationID != "" {
		return d.OrganizationID
	}
	return "me"
}

// envelope is the API's {"data": ...} wrapper.
type envelope[T any] struct {
	Data T `json:"data"`
}

// ---- attr values <-> API values ------------------------------------------------

func strPtr(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func int64Ptr(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

func strSet(in []string) types.Set {
	vals := make([]attr.Value, len(in))
	for i, s := range in {
		vals[i] = types.StringValue(s)
	}
	return types.SetValueMust(types.StringType, vals)
}

func int64Set(in []int64) types.Set {
	vals := make([]attr.Value, len(in))
	for i, n := range in {
		vals[i] = types.Int64Value(n)
	}
	return types.SetValueMust(types.Int64Type, vals)
}

// known is false for a null or unknown value: nothing was asked for.
func known(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }

// toAPI converts an attribute value to the plain Go value the API takes.
func toAPI(v attr.Value) any {
	switch x := v.(type) {
	case basetypes.StringValue:
		return x.ValueString()
	case basetypes.Int64Value:
		return x.ValueInt64()
	case basetypes.BoolValue:
		return x.ValueBool()
	case basetypes.SetValue:
		out := make([]any, 0, len(x.Elements()))
		for _, e := range x.Elements() {
			out = append(out, toAPI(e))
		}
		return out
	case basetypes.MapValue:
		out := make(map[string]any, len(x.Elements()))
		for k, e := range x.Elements() {
			out[k] = toAPI(e)
		}
		return out
	}
	panic(fmt.Sprintf("toAPI: unsupported attribute value %T", v))
}

// field maps one model attribute to one API request key.
type field struct {
	attr string // the tfsdk name
	key  string // the API's name; defaults to attr
	// nullable: a null in the plan is sent as null (the user removed it). Otherwise it is left out.
	nullable bool
}

// attrs reads a model's attribute values by their tfsdk tag.
func attrs(model any) map[string]attr.Value {
	v := reflect.ValueOf(model)
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	t := v.Type()
	out := make(map[string]attr.Value, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		if name := t.Field(i).Tag.Get("tfsdk"); name != "" {
			if av, ok := v.Field(i).Interface().(attr.Value); ok {
				out[name] = av
			}
		}
	}
	return out
}

// requestBody is what to send. On create (prior is nil) every configured value. On
// update only what differs from the prior state, so a computed value the API set
// itself (the regions of a default-mode monitor) is never sent back to it.
func requestBody(fields []field, plan, prior any) map[string]any {
	p := attrs(plan)
	var s map[string]attr.Value
	if prior != nil {
		s = attrs(prior)
	}
	body := map[string]any{}
	for _, f := range fields {
		v := p[f.attr]
		if v == nil || v.IsUnknown() {
			continue
		}
		if s != nil && v.Equal(s[f.attr]) {
			continue
		}
		key := f.key
		if key == "" {
			key = f.attr
		}
		switch {
		case v.IsNull():
			if f.nullable && s != nil && !s[f.attr].IsNull() {
				body[key] = nil
			}
		default:
			body[key] = toAPI(v)
		}
	}
	return body
}

// ---- diagnostics ----------------------------------------------------------------

func apiDiag(diags *diag.Diagnostics, summary string, err error) {
	diags.AddError(summary, err.Error())
}

// ---- time -----------------------------------------------------------------------

// sameInstant is true when two RFC 3339 strings name the same moment: the API
// answers "2026-12-05T10:00:00+00:00" for what was written "2026-12-05T10:00:00Z".
func sameInstant(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}

// keepTime keeps the user's spelling of a time when the API's is the same moment.
func keepTime(prior types.String, api string) types.String {
	if known(prior) && sameInstant(prior.ValueString(), api) {
		return prior
	}
	return types.StringValue(api)
}

// lower-cases header names for comparison; HTTP header names are case-insensitive.
func sameHeaders(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	la := make(map[string]string, len(a))
	for k, v := range a {
		la[strings.ToLower(k)] = v
	}
	for k, v := range b {
		if got, ok := la[strings.ToLower(k)]; !ok || got != v {
			return false
		}
	}
	return true
}
