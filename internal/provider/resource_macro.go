// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &macroResource{}
	_ resource.ResourceWithImportState = &macroResource{}
)

// ruleNotMacroActions are trigger and automation actions macros can't use.
var ruleNotMacroActions = []string{"notification_user", "notification_group", "notification_target", "notification_webhook"}

var ruleRestrictionAttrTypes = map[string]attr.Type{
	"group_ids": types.SetType{ElemType: types.StringType},
	"user_id":   types.StringType,
}

// ruleMacroActionModel is a macro action: an action without the webhook
// attributes.
type ruleMacroActionModel struct {
	Field         types.String   `tfsdk:"field"`
	CustomFieldID types.String   `tfsdk:"custom_field_id"`
	Value         types.String   `tfsdk:"value"`
	Values        []types.String `tfsdk:"values"`
}

func (m ruleMacroActionModel) action() ruleActionModel {
	return ruleActionModel{
		Field: m.Field, CustomFieldID: m.CustomFieldID, Value: m.Value, Values: m.Values,
		WebhookID: types.StringNull(), Body: types.StringNull(),
	}
}

func ruleMacroActionsBody(items []ruleMacroActionModel) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, a := range items {
		out = append(out, a.action().apiBody())
	}
	return out
}

// ruleMacroActionsFromAPI maps actions as ruleActionsFromAPI does.
func ruleMacroActionsFromAPI(api []zendesk.RuleAction, prior []ruleMacroActionModel, hasPrior bool) []ruleMacroActionModel {
	var p []ruleActionModel
	if prior != nil {
		p = make([]ruleActionModel, len(prior))
		for i, a := range prior {
			p[i] = a.action()
		}
	}
	mapped := ruleActionsFromAPI(api, p, hasPrior)
	if mapped == nil {
		return nil
	}
	out := make([]ruleMacroActionModel, len(mapped))
	for i, a := range mapped {
		out[i] = ruleMacroActionModel{Field: a.Field, CustomFieldID: a.CustomFieldID, Value: a.Value, Values: a.Values}
	}
	return out
}

func ruleMacroActionsSchema() schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Required: true,
		MarkdownDescription: "What the macro does to a ticket, in order. Zendesk replaces the actions on every update, " +
			"so the full list is always sent. See Zendesk's actions reference for the fields available to macros, " +
			"such as `status`, `set_tags`, `subject`, `comment_value` and `comment_mode_is_public`.",
		Validators: []validator.List{listvalidator.SizeAtLeast(1)},
		NestedObject: schema.NestedAttributeObject{
			Validators: []validator.Object{ruleMacroActionValidator{}},
			Attributes: map[string]schema.Attribute{
				"field": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The field to set, such as `status`, `group_id`, `current_tags` or " +
						"`comment_value`. Set exactly one of `field` and `custom_field_id`; custom ticket fields use " +
						"`custom_field_id`, not `custom_fields_<id>`. Notification actions aren't available to macros.",
				},
				"custom_field_id": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The ID of a custom ticket field to set. Sent to Zendesk as " +
						"`custom_fields_<id>`. Set exactly one of `field` and `custom_field_id`.",
				},
				"value": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The value to set, as a string (numbers and booleans too, such as `\"true\"` " +
						"for `comment_mode_is_public`). Conflicts with `values`.",
				},
				"values": schema.ListAttribute{
					ElementType: types.StringType,
					Optional:    true,
					MarkdownDescription: "The value as a list of strings, for actions Zendesk stores as a list, such as " +
						"`comment_value` with `[channel, text]` (the channel being `channel:all`, `channel:web` or " +
						"`channel:chat`). Conflicts with `value`.",
				},
			},
		},
	}
}

// ruleMacroActionValidator enforces the canonical form of a macro action.
type ruleMacroActionValidator struct{}

func (ruleMacroActionValidator) Description(context.Context) string {
	return "exactly one of field and custom_field_id; value and values are mutually exclusive; no notification actions"
}

func (v ruleMacroActionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (ruleMacroActionValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	attrs := req.ConfigValue.Attributes()
	ruleCheckField(req.Path, attrs, resp)
	ruleCheckValueExclusive(req.Path, attrs, resp)
	if f := ruleAttrString(attrs, "field"); known(f) && ruleIn(ruleNotMacroActions, f.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path.AtName("field"), "Not a macro action",
			fmt.Sprintf("Macros can't send notifications: %s is for triggers and automations.", f.ValueString()))
	}
}

// ruleRestrictionFromAPI maps a restriction to group_ids and user_id, both
// null when the macro is available to every agent.
func ruleRestrictionFromAPI(r *zendesk.MacroRestriction) types.Object {
	groups := types.SetNull(types.StringType)
	if ids := r.GroupIDs(); len(ids) > 0 {
		vals := make([]attr.Value, len(ids))
		for i, id := range ids {
			vals[i] = types.StringValue(id)
		}
		groups = types.SetValueMust(types.StringType, vals)
	}
	user := types.StringNull()
	if id := r.UserID(); id != "" {
		user = types.StringValue(id)
	}
	return types.ObjectValueMust(ruleRestrictionAttrTypes, map[string]attr.Value{"group_ids": groups, "user_id": user})
}

// ruleRestrictionBody returns the restriction to send, and false when it
// isn't known and so isn't sent. Neither groups nor a user sends null.
func ruleRestrictionBody(ctx context.Context, o types.Object, diags *diag.Diagnostics) (any, bool) {
	if !known(o) {
		return nil, false
	}
	attrs := o.Attributes()
	p := path.Root("restriction")
	if g, ok := attrs["group_ids"].(types.Set); ok && known(g) {
		var raw []string
		diags.Append(g.ElementsAs(ctx, &raw, false)...)
		ids := make([]int64, 0, len(raw))
		for _, s := range raw {
			n, err := zendesk.ParseID(s)
			if err != nil {
				diags.AddAttributeError(p.AtName("group_ids"), "Invalid group ID", err.Error())
				continue
			}
			ids = append(ids, n)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		if len(ids) == 0 {
			return nil, true
		}
		return map[string]any{"type": "Group", "id": ids[0], "ids": ids}, true
	}
	if u := ruleAttrString(attrs, "user_id"); known(u) {
		n, err := zendesk.ParseID(u.ValueString())
		if err != nil {
			diags.AddAttributeError(p.AtName("user_id"), "Invalid user ID", err.Error())
			return nil, false
		}
		return map[string]any{"type": "User", "id": n}, true
	}
	return nil, true
}

// ruleFindMacro reads a macro from the list snapshot, or directly when the
// list entry has no actions: every macro has at least one.
func ruleFindMacro(ctx context.Context, c *zendesk.Client, id string) (*zendesk.Macro, error) {
	m, err := zendesk.Find[zendesk.Macro](ctx, c, zendesk.Macros, id)
	if err == nil && len(m.Actions) == 0 {
		return zendesk.Read[zendesk.Macro](ctx, c, zendesk.Macros, id)
	}
	return m, err
}

// NewMacroResource returns the zendesk_macro resource.
func NewMacroResource() resource.Resource { return &macroResource{} }

type macroResource struct {
	client *zendesk.Client
}

type macroModel struct {
	ID          types.String           `tfsdk:"id"`
	Title       types.String           `tfsdk:"title"`
	Description types.String           `tfsdk:"description"`
	Active      types.Bool             `tfsdk:"active"`
	Restriction types.Object           `tfsdk:"restriction"`
	Actions     []ruleMacroActionModel `tfsdk:"actions"`
	Timeouts    timeouts.Value         `tfsdk:"timeouts"`
}

// fromAPI maps a macro to the model. The model's own actions are the prior
// values that keep equivalent forms; hasPrior is false on import.
func (m *macroModel) fromAPI(mac *zendesk.Macro, hasPrior bool) {
	var prior []ruleMacroActionModel
	if hasPrior {
		prior = m.Actions
	}
	m.ID = types.StringValue(zendesk.ID(mac.ID))
	m.Title = types.StringValue(mac.DisplayTitle())
	m.Description = types.StringValue(mac.Description)
	m.Active = types.BoolValue(mac.Active)
	m.Restriction = ruleRestrictionFromAPI(mac.Restriction)
	m.Actions = ruleMacroActionsFromAPI(mac.Actions, prior, hasPrior)
}

// body always carries the complete actions. Position is never sent.
func (m *macroModel) body(ctx context.Context, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{
		"title":   m.Title.ValueString(),
		"actions": ruleMacroActionsBody(m.Actions),
	}
	putString(body, "description", m.Description)
	putBool(body, "active", m.Active)
	if r, ok := ruleRestrictionBody(ctx, m.Restriction, diags); ok {
		body["restriction"] = r
	}
	return body
}

// keepConfigured restores the configured title, actions and restriction
// after an apply, so that a value Zendesk normalizes shows up as drift on
// the next plan rather than as an inconsistent result.
func (m *macroModel) keepConfigured(plan *macroModel) {
	m.Title = plan.Title
	m.Actions = plan.Actions
	if known(plan.Restriction) {
		m.Restriction = plan.Restriction
	}
}

func (r *macroResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_macro"
}

func (r *macroResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A macro: actions agents apply to a ticket by hand, such as a standard reply. The full " +
			"list of actions is always sent, because Zendesk replaces it on every update. Values are sent as " +
			"strings.\n\n" +
			"Each action has one canonical form, checked at plan time, so reading it back matches the configuration: " +
			"custom ticket fields use `custom_field_id`, and a single value uses `value` and a list `values`. Macros " +
			"can't send notifications: `notification_*` actions are for triggers and automations. Field names and " +
			"values are otherwise checked by Zendesk.\n\n" +
			"The macro's position and attachments aren't managed. Optional attributes left out of the configuration " +
			"keep the value Zendesk has.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The macro ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The macro's title. Dynamic content placeholders such as `{{dc.example}}` are " +
					"kept as written.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it. A " +
					"description Zendesk holds as null reads as `\"\"`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether agents can apply the macro. Left as Zendesk has it when omitted; new " +
					"macros are active.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"restriction": schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Who can apply the macro. Left as Zendesk has it when omitted; new macros are " +
					"available to every agent. Set `group_ids` to limit the macro to agents in those groups, or " +
					"`user_id` to make it one agent's personal macro. `restriction = {}` makes the macro available to " +
					"every agent again, and is how state shows an unrestricted macro.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Attributes: map[string]schema.Attribute{
					"group_ids": schema.SetAttribute{
						ElementType: types.StringType,
						Optional:    true,
						MarkdownDescription: "The IDs of the groups whose agents can apply the macro, such as " +
							"`[zendesk_group.tier_1.id]`. Conflicts with `user_id`.",
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
							setvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric group ID")),
							setvalidator.ConflictsWith(path.MatchRelative().AtParent().AtName("user_id")),
						},
					},
					"user_id": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "The ID of the agent whose personal macro this is. Conflicts with `group_ids`.",
						Validators:          []validator.String{stringvalidator.RegexMatches(numericRE, "must be a numeric user ID")},
					},
				},
			},
			"actions": ruleMacroActionsSchema(),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *macroResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ruleMacroHint points invalid macros at the references.
func ruleMacroHint(err error) string {
	if zendesk.KindOf(err) != zendesk.KindInvalid {
		return ""
	}
	return "Zendesk rejected the macro. Check each action's field and value against Zendesk's actions reference " +
		"(GET /api/v2/macros/actions lists the actions the account supports), and that a restriction names existing " +
		"groups or an existing agent."
}

func (r *macroResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan macroModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	title := plan.Title.ValueString()
	m, err := createObject(ctx, r.client, zendesk.Macros, body,
		func(m zendesk.Macro) bool { return m.DisplayTitle() == title },
		func(m zendesk.Macro) string { return m.CreatedAt },
		func(m zendesk.Macro) string { return zendesk.ID(m.ID) })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating macro %q failed", title), err, ruleMacroHint(err))
		return
	}
	configured := plan
	plan.fromAPI(m, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *macroResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state macroModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	m, err := ruleFindMacro(ctx, r.client, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Macro %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading macro %s failed", id), err)
		return
	}
	// After import, state has only the ID, so there is no prior form.
	state.fromAPI(m, state.Actions != nil)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *macroResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan macroModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	body := plan.body(ctx, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	id := plan.ID.ValueString()
	m, err := zendesk.Update[zendesk.Macro](ctx, r.client, zendesk.Macros, id, body)
	if err == nil && m == nil {
		m, err = zendesk.Read[zendesk.Macro](ctx, r.client, zendesk.Macros, id)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating macro %s failed", id), err, ruleMacroHint(err))
		return
	}
	configured := plan
	plan.fromAPI(m, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *macroResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state macroModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	if err := zendesk.Delete(ctx, r.client, zendesk.Macros, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting macro %s failed", id), err)
	}
}

func (r *macroResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Macros, req.ID, "zendesk_macro",
		func(m zendesk.Macro) string { return m.DisplayTitle() },
		func(m zendesk.Macro) string { return zendesk.ID(m.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_macro failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
