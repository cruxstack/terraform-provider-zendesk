// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &acctSettingsResource{}
	_ resource.ResourceWithImportState = &acctSettingsResource{}
)

var acctColorRE = regexp.MustCompile(`^([0-9A-Fa-f]{3}){1,2}$`)

// acctSettingsGroup is one group of account settings, such as "tickets".
type acctSettingsGroup struct {
	key    string
	desc   string
	fields []acctField
}

func acctSettingBool(key, desc string) acctField {
	return acctField{key: key, kind: acctBoolField, desc: desc}
}

func acctSettingColor(key, desc string) acctField {
	return acctField{
		key: key, kind: acctStringField, desc: desc + " A hex color without `#`, such as `1F73B7`.",
		validators: []validator.String{stringvalidator.RegexMatches(acctColorRE, "must be a hex color without #, such as 1F73B7")},
		same: func(v string, obj map[string]any) bool {
			got, _ := obj[key].(string)
			return strings.EqualFold(v, got)
		},
	}
}

// acctSettingsGroups are the account settings the resource manages: those
// Zendesk documents as writable that admins keep as configuration.
var acctSettingsGroups = []acctSettingsGroup{
	{key: "active_features", desc: "Features to turn on or off.", fields: []acctField{
		acctSettingBool("business_hours", "Whether business hours (schedules) are turned on."),
		acctSettingBool("customer_satisfaction", "Whether legacy customer satisfaction ratings are turned on. Legacy CSAT only."),
		acctSettingBool("organization_access_enabled", "Whether the Organizations page is shown."),
		acctSettingBool("satisfaction_prediction", "Whether satisfaction prediction is turned on."),
	}},
	{key: "agents", desc: "Agent experience settings.", fields: []acctField{
		acctSettingBool("agent_workspace", "Whether the Agent Workspace is turned on."),
	}},
	{key: "api", desc: "API access settings.", fields: []acctField{
		acctSettingBool("api_password_access_end_users", "Whether end users may call the API with their email and password."),
		acctSettingBool("api_token_access", "Whether Zendesk API tokens are allowed. This provider never uses them."),
	}},
	{key: "branding", desc: "Colors of the agent interface and help desk.", fields: []acctField{
		acctSettingColor("header_color", "The header color."),
		acctSettingColor("page_background_color", "The page background color."),
		acctSettingColor("tab_background_color", "The tab background color."),
		acctSettingColor("text_color", "The text color, usually chosen to contrast with `header_color`."),
	}},
	{key: "brands", desc: "Multibrand settings.", fields: []acctField{
		{key: "default_brand_id", kind: acctIDField, desc: "The ID of the brand tickets get when they arrive through " +
			"a channel without a brand. It must be an active brand."},
		acctSettingBool("end_user_across_brand_requests", "Whether end users see their requests from every brand in each brand's help center."),
		acctSettingBool("require_brand_on_new_tickets", "Whether agents must choose a brand before saving a new ticket."),
	}},
	{key: "device_metadata", desc: "What agents see of end users' devices.", fields: []acctField{
		acctSettingBool("enabled", "Whether device metadata is shown."),
		acctSettingBool("hide_ip", "Whether the device's IP address is hidden."),
		acctSettingBool("hide_location", "Whether the city and country of the device's IP address are hidden."),
	}},
	{key: "localization", desc: "Time settings.", fields: []acctField{
		{key: "time_zone", kind: acctStringField, desc: "The account's time zone, as Zendesk names it, such as " +
			"`Eastern Time (US & Canada)`. An IANA name the account reports as its `iana_time_zone` also matches.",
			validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			same: func(v string, obj map[string]any) bool {
				iana, _ := obj["iana_time_zone"].(string)
				return iana != "" && v == iana
			}},
		acctSettingBool("uses_12_hour_clock", "Whether times are shown with a 12-hour clock."),
	}},
	{key: "rule", desc: "Macro settings.", fields: []acctField{
		acctSettingBool("enable_macro_suggestions", "Whether up to three suggested macros are shown in the Apply macro list."),
		acctSettingBool("macro_most_used", "Whether the most-used macros are shown in the Apply macro list."),
		{key: "macro_order", kind: acctStringField, desc: "The order of the Apply macro list.",
			oneOf: []string{"alphabetical", "position"}},
	}},
	{key: "ticket_form", desc: "Ticket form settings.", fields: []acctField{
		{key: "ticket_forms_instructions", kind: acctStringField, rawKey: "raw_ticket_forms_instructions",
			desc: "The instructions shown above the ticket form list. Dynamic content placeholders are kept as " +
				"written; set `\"\"` to clear them."},
	}},
	{key: "tickets", desc: "Ticket settings.", fields: []acctField{
		acctSettingBool("agent_invitation_enabled", "Whether agents can invite other agents to tickets."),
		acctSettingBool("agent_ticket_deletion", "Whether agents can delete tickets."),
		acctSettingBool("chat_sla_enablement", "Whether SLA behavior suited to chat tickets is applied."),
		acctSettingBool("comments_public_by_default", "Whether agent comments are public by default."),
		acctSettingBool("email_attachments", "Whether attachments under the size limit are sent as real email attachments."),
		acctSettingBool("emoji_autocompletion", "Whether agent comments offer emoji autocompletion."),
		acctSettingBool("is_first_comment_private_enabled", "Whether the first comment on a ticket may be private."),
		acctSettingBool("list_empty_views", "Whether views without tickets are listed."),
		acctSettingBool("list_newest_comments_first", "Whether tickets show the newest comments first."),
		acctSettingBool("markdown_ticket_comments", "Whether agent comments are processed as Markdown."),
		acctSettingBool("modern_ticket_reassignment", "Whether modern reassignment of solved tickets is turned on."),
		acctSettingBool("private_attachments", "Whether users must sign in to open attachments."),
		acctSettingBool("tagging", "Whether tickets can be tagged."),
	}},
	{key: "user", desc: "User settings.", fields: []acctField{
		acctSettingBool("agent_created_welcome_emails", "Whether users created by agents get a welcome email."),
		acctSettingBool("end_user_phone_number_validation", "Whether end users' phone numbers are validated."),
		acctSettingBool("have_gravatars_enabled", "Whether Gravatar pictures are shown."),
		acctSettingBool("tagging", "Whether users and organizations can be tagged."),
	}},
}

// NewAccountSettingsResource returns the zendesk_account_settings resource.
func NewAccountSettingsResource() resource.Resource { return &acctSettingsResource{} }

type acctSettingsResource struct {
	client *zendesk.Client
}

type acctSettingsModel struct {
	ID             types.String   `tfsdk:"id"`
	ActiveFeatures types.Object   `tfsdk:"active_features"`
	Agents         types.Object   `tfsdk:"agents"`
	API            types.Object   `tfsdk:"api"`
	Branding       types.Object   `tfsdk:"branding"`
	Brands         types.Object   `tfsdk:"brands"`
	DeviceMetadata types.Object   `tfsdk:"device_metadata"`
	Localization   types.Object   `tfsdk:"localization"`
	Rule           types.Object   `tfsdk:"rule"`
	TicketForm     types.Object   `tfsdk:"ticket_form"`
	Tickets        types.Object   `tfsdk:"tickets"`
	User           types.Object   `tfsdk:"user"`
	Timeouts       timeouts.Value `tfsdk:"timeouts"`
}

// group returns the model's attribute for a settings group.
func (m *acctSettingsModel) group(key string) *types.Object {
	switch key {
	case "active_features":
		return &m.ActiveFeatures
	case "agents":
		return &m.Agents
	case "api":
		return &m.API
	case "branding":
		return &m.Branding
	case "brands":
		return &m.Brands
	case "device_metadata":
		return &m.DeviceMetadata
	case "localization":
		return &m.Localization
	case "rule":
		return &m.Rule
	case "ticket_form":
		return &m.TicketForm
	case "tickets":
		return &m.Tickets
	case "user":
		return &m.User
	}
	panic("unknown settings group " + key)
}

// fromAPI sets every group from the account's settings; the model's known
// values supply those Zendesk may have normalized.
func (m *acctSettingsModel) fromAPI(subdomain string, settings zendesk.RawAccountSettings) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(subdomain)
	for _, g := range acctSettingsGroups {
		dst := m.group(g.key)
		obj, ds := types.ObjectValue(acctFieldTypes(g.fields), acctFieldValues(g.fields, settings[g.key], *dst))
		diags.Append(ds...)
		*dst = obj
	}
	return diags
}

// body returns the settings cfg sets, by group, with their planned values.
func (m *acctSettingsModel) body(cfg *acctSettingsModel) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, g := range acctSettingsGroups {
		if vals := acctFieldsBody(g.fields, *cfg.group(g.key), *m.group(g.key)); len(vals) > 0 {
			out[g.key] = vals
		}
	}
	return out
}

// acctSettingsMismatch finds the settings sent that Zendesk didn't keep,
// by group.
func acctSettingsMismatch(sent map[string]map[string]any, settings zendesk.RawAccountSettings, plan *acctSettingsModel) map[string][]acctDiff {
	out := map[string][]acctDiff{}
	for _, g := range acctSettingsGroups {
		if vals, ok := sent[g.key]; ok {
			if d := acctFieldsMismatch(g.fields, g.key+".", vals, settings[g.key], *plan.group(g.key)); len(d) > 0 {
				out[g.key] = d
			}
		}
	}
	return out
}

func (r *acctSettingsResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_account_settings"
}

func (r *acctSettingsResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The account's subdomain, as a fixed ID.",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
	}
	for _, g := range acctSettingsGroups {
		attrs[g.key] = schema.SingleNestedAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: g.desc + " Settings left out keep the value Zendesk has; the whole group may be " +
				"left out.",
			Attributes:    acctFieldAttrs(g.fields),
			PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Settings of the account the provider is connected to: a writable subset that admins " +
			"keep as configuration. Only the settings set in the configuration are managed and sent; the others " +
			"are read and keep the value Zendesk has. Declare at most one per account. Creating the resource " +
			"adopts the account's settings, and destroying it only removes it from state: the settings keep their " +
			"values. Billing, plan and read-only settings aren't included; see the `zendesk_account` data source " +
			"for some of them.",
		Attributes: attrs,
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true}),
		},
	}
}

func (r *acctSettingsResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// write sends the configured settings, or reads them when none are, and
// sets the model from Zendesk's answer. It reports whether Zendesk
// answered.
func (r *acctSettingsResource) write(ctx context.Context, plan, cfg *acctSettingsModel, create bool, diags *diag.Diagnostics) bool {
	body := plan.body(cfg)
	var settings zendesk.RawAccountSettings
	var err error
	if len(body) == 0 {
		settings, err = r.client.GetRawAccountSettings(ctx)
	} else {
		settings, err = r.client.UpdateAccountSettings(ctx, body)
	}
	if err != nil {
		addAPIError(diags, "Updating the account settings failed", err)
		return false
	}
	planned := *plan
	diags.Append(plan.fromAPI(r.client.Subdomain, settings)...)
	diffs := acctSettingsMismatch(body, settings, &planned)
	var all []acctDiff
	for _, g := range acctSettingsGroups {
		all = append(all, diffs[g.key]...)
		if create {
			*plan.group(g.key) = acctKeepPlanned(*plan.group(g.key), *planned.group(g.key), diffs[g.key])
		}
	}
	acctMismatch(diags, create, "The account settings", all)
	return true
}

func (r *acctSettingsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, cfg acctSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if r.write(ctx, &plan, &cfg, true, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *acctSettingsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state acctSettingsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	settings, err := r.client.GetRawAccountSettings(ctx)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Reading the account settings failed", err)
		return
	}
	resp.Diagnostics.Append(state.fromAPI(r.client.Subdomain, settings)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *acctSettingsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, cfg acctSettingsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if r.write(ctx, &plan, &cfg, false, &resp.Diagnostics) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	}
}

func (r *acctSettingsResource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning("The account settings were only removed from state",
		"Zendesk account settings can't be deleted, so they keep their current values. Nothing was changed in Zendesk.")
}

func (r *acctSettingsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id := strings.ToLower(strings.TrimSpace(req.ID))
	if id != r.client.Subdomain {
		resp.Diagnostics.AddError("Importing zendesk_account_settings failed",
			fmt.Sprintf("Import the settings with the subdomain of the account the provider is connected to, %q, not %q.",
				r.client.Subdomain, req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
