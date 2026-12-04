package resources

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/12happyhq/terraform-provider-twelvehappy/internal/client"
)

var (
	_ resource.Resource                     = (*alertChannelResource)(nil)
	_ resource.ResourceWithConfigure        = (*alertChannelResource)(nil)
	_ resource.ResourceWithImportState      = (*alertChannelResource)(nil)
	_ resource.ResourceWithConfigValidators = (*alertChannelResource)(nil)
)

// NewAlertChannel is the twelvehappy_alert_channel resource.
func NewAlertChannel() resource.Resource { return &alertChannelResource{} }

type alertChannelResource struct{ data *client.Data }

type alertChannelModel struct {
	ID             types.String `tfsdk:"id"`
	OrganizationID types.String `tfsdk:"organization_id"`
	Name           types.String `tfsdk:"name"`
	ChannelType    types.String `tfsdk:"channel_type"`
	Destination    types.String `tfsdk:"destination"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	WebhookSecret  types.String `tfsdk:"webhook_secret"`
	SMSConsent     types.Bool   `tfsdk:"sms_consent"`
	Verified       types.Bool   `tfsdk:"verified"`
	Deliverable    types.Bool   `tfsdk:"deliverable"`
	Paused         types.Bool   `tfsdk:"paused"`
}

type apiChannel struct {
	ID             string  `json:"id"`
	OrganizationID string  `json:"organization_id"`
	Name           *string `json:"name"`
	ChannelType    string  `json:"channel_type"`
	Destination    string  `json:"destination"`
	Enabled        bool    `json:"enabled"`
	Deliverable    bool    `json:"deliverable"`
	Verified       *bool   `json:"verified"`
	Health         struct {
		Paused bool `json:"paused"`
	} `json:"health"`
}

// holdsSecret: for these types the API stores the destination encrypted and
// answers only a mask ("host plus the last four characters"), so what Terraform
// holds is what was written, and the mask is never put over it.
func holdsSecret(channelType string) bool {
	switch channelType {
	case "slack", "teams", "discord", "pagerduty":
		return true
	}
	return false
}

func digitsOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func (m alertChannelModel) fromAPI(a apiChannel) alertChannelModel {
	out := m
	out.ID = types.StringValue(a.ID)
	out.OrganizationID = types.StringValue(a.OrganizationID)
	out.ChannelType = types.StringValue(a.ChannelType)
	out.Enabled = types.BoolValue(a.Enabled)
	out.Deliverable = types.BoolValue(a.Deliverable)
	out.Paused = types.BoolValue(a.Health.Paused)
	out.Verified = types.BoolNull()
	if a.Verified != nil {
		out.Verified = types.BoolValue(*a.Verified)
	}
	out.Name = types.StringValue("")
	if a.Name != nil {
		out.Name = types.StringValue(*a.Name)
	}

	switch {
	case holdsSecret(a.ChannelType) && known(m.Destination):
		// Keep what was written; the API's is a mask.
	case a.ChannelType == "sms" && known(m.Destination) && digitsOnly(m.Destination.ValueString()) == digitsOnly(a.Destination):
		// The API stores the number normalised; keep the spelling that was written.
	default:
		out.Destination = types.StringValue(a.Destination)
	}
	return out
}

var channelCreateFields = []field{
	{attr: "name"}, {attr: "channel_type"}, {attr: "destination"}, {attr: "enabled"},
	{attr: "webhook_secret"}, {attr: "sms_consent"},
}

// channelUpdateFields leaves the type out: PATCH cannot change it (a new type is a new channel).
var channelUpdateFields = []field{
	{attr: "name"}, {attr: "destination"}, {attr: "enabled"}, {attr: "webhook_secret"}, {attr: "sms_consent"},
}

func alertChannelCreate(ctx context.Context, d *client.Data, plan alertChannelModel) (alertChannelModel, error) {
	body := requestBody(channelCreateFields, plan, nil)
	// A channel created without monitor_ids alerts EVERY monitor of the organization,
	// which would fight twelvehappy_monitor_routing. Routing is owned by that
	// resource, so a new channel alerts nothing until it is routed.
	body["monitor_ids"] = []string{}
	var out envelope[apiChannel]
	if err := d.Do(ctx, "POST", "/organizations/"+orgFor(d, plan.OrganizationID)+"/alert-channels", body, &out); err != nil {
		return plan, err
	}
	return plan.fromAPI(out.Data), nil
}

func alertChannelRead(ctx context.Context, d *client.Data, state alertChannelModel) (alertChannelModel, error) {
	var out envelope[apiChannel]
	if err := d.Do(ctx, "GET", "/alert-channels/"+state.ID.ValueString(), nil, &out); err != nil {
		return state, err
	}
	return state.fromAPI(out.Data), nil
}

func alertChannelUpdate(ctx context.Context, d *client.Data, plan, state alertChannelModel) (alertChannelModel, error) {
	body := requestBody(channelUpdateFields, plan, state)
	if _, number := body["destination"]; !number {
		// The consent is asked for only when the number changes.
		delete(body, "sms_consent")
	}
	if len(body) == 0 {
		return alertChannelRead(ctx, d, plan)
	}
	var out envelope[apiChannel]
	if err := d.Do(ctx, "PATCH", "/alert-channels/"+state.ID.ValueString(), body, &out); err != nil {
		return state, err
	}
	return plan.fromAPI(out.Data), nil
}

func alertChannelDelete(ctx context.Context, d *client.Data, state alertChannelModel) error {
	err := d.Do(ctx, "DELETE", "/alert-channels/"+state.ID.ValueString(), nil, nil)
	if client.IsNotFound(err) {
		return nil
	}
	return err
}

func (r *alertChannelResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_channel"
}

func (r *alertChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = configure(req.ProviderData, &resp.Diagnostics)
}

func (r *alertChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Somewhere alerts are sent: an email address, a Slack, Teams or Discord webhook, PagerDuty, a webhook of your own, a phone number or a device.\n\n" +
			"**A new channel alerts nothing until it is routed.** Connect it to monitors with `twelvehappy_monitor_routing`.\n\n" +
			"An `sms` channel can be created, but it stays unverified, and sends nothing, until the number answers a code in the console. " +
			"The destination of every type is **sensitive** and held in Terraform's state in clear text.",
		Attributes: map[string]schema.Attribute{
			"id":              idAttribute("The channel's id (a UUID). Import with this."),
			"organization_id": orgAttribute(),
			"name":            schema.StringAttribute{Required: true, MarkdownDescription: "A name to show."},
			"channel_type": schema.StringAttribute{
				Required: true, MarkdownDescription: "`email`, `webhook`, `slack`, `telegram`, `sms`, `push`, `teams`, `discord` or `pagerduty`. Some are only on some plans. Changing it recreates the channel.",
				Validators:    []validator.String{stringvalidator.OneOf("email", "webhook", "slack", "telegram", "sms", "push", "teams", "discord", "pagerduty")},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"destination": schema.StringAttribute{
				Required: true, Sensitive: true,
				MarkdownDescription: "Where it goes: an address, a URL, an integration key or a phone number (with country code). **Sensitive** for every type, because for some it is a credential. " +
					"For Slack, Teams, Discord and PagerDuty the API never returns it, so a change made outside Terraform is not detected.",
			},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true), MarkdownDescription: "Set to false to keep the channel but send nothing to it. Defaults to true."},
			"webhook_secret": schema.StringAttribute{
				Optional: true, Sensitive: true,
				MarkdownDescription: "`webhook` only: a secret, 16 characters or more, that signs each request. **Sensitive**, and never returned by the API: a change made outside Terraform is not detected.",
			},
			"sms_consent": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "`sms` only, and required there: `true` confirms the owner of the number agreed to be texted. Also required when `destination` changes.",
			},
			"verified":    schema.BoolAttribute{Computed: true, MarkdownDescription: "`sms` only: whether the number has answered its code."},
			"deliverable": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether alerts to this channel can be sent at all right now."},
			"paused":      schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether 12happy stopped sending to this channel after repeated failures."},
		},
	}
}

func (r *alertChannelResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{channelRules{}}
}

// channelRules are the checks that depend on the channel's type.
type channelRules struct{}

func (channelRules) Description(context.Context) string {
	return "sms needs sms_consent = true; webhook_secret is for webhook channels only."
}
func (c channelRules) MarkdownDescription(ctx context.Context) string { return c.Description(ctx) }

func (channelRules) ValidateResource(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ types.String
	var consent types.Bool
	var secret types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("channel_type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("sms_consent"), &consent)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("webhook_secret"), &secret)...)
	if resp.Diagnostics.HasError() || !known(typ) {
		return
	}
	if typ.ValueString() == "sms" && consent.IsNull() || known(consent) && typ.ValueString() == "sms" && !consent.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("sms_consent"), "sms_consent is required for an sms channel",
			"Set sms_consent = true to confirm the owner of the number agreed to be texted.")
	}
	if typ.ValueString() != "webhook" && known(secret) {
		resp.Diagnostics.AddAttributeError(path.Root("webhook_secret"), "webhook_secret is for webhook channels only",
			"Remove webhook_secret, or use channel_type = \"webhook\".")
	}
	if typ.ValueString() != "sms" && known(consent) {
		resp.Diagnostics.AddAttributeError(path.Root("sms_consent"), "sms_consent is for sms channels only", "Remove sms_consent.")
	}
}

func (r *alertChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan alertChannelModel
	if resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...); resp.Diagnostics.HasError() {
		return
	}
	state, err := alertChannelCreate(ctx, r.data, plan)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not create the alert channel", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *alertChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state alertChannelModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	next, err := alertChannelRead(ctx, r.data, state)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not read the alert channel", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *alertChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state alertChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next, err := alertChannelUpdate(ctx, r.data, plan, state)
	if err != nil {
		apiDiag(&resp.Diagnostics, "Could not update the alert channel", err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *alertChannelResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state alertChannelModel
	if resp.Diagnostics.Append(req.State.Get(ctx, &state)...); resp.Diagnostics.HasError() {
		return
	}
	if err := alertChannelDelete(ctx, r.data, state); err != nil {
		apiDiag(&resp.Diagnostics, "Could not delete the alert channel", err)
	}
}

func (r *alertChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
