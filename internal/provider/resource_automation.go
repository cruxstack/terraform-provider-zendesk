// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure      = &automationResource{}
	_ resource.ResourceWithImportState    = &automationResource{}
	_ resource.ResourceWithValidateConfig = &automationResource{}
)

// ruleTimeFields are the time-based condition fields of automations, in
// the order the docs list them. Zendesk allows them only in all.
var ruleTimeFields = []string{
	"NEW", "OPEN", "PENDING", "HOLD", "SOLVED", "assigned_at", "updated_at", "requester_updated_at",
	"assignee_updated_at", "due_date", "until_due_date",
}

// rulePropertyFields are the fields of which an automation's all must test
// one. custom_status_id is accepted too, for accounts with custom statuses.
var rulePropertyFields = []string{"status", "type", "group_id", "assignee_id", "requester_id", "custom_status_id"}

func ruleIn(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ruleAutomationMissing reports which conditions Zendesk requires in an
// automation's all are missing from fields.
func ruleAutomationMissing(fields []string) (noTime, noProperty bool) {
	noTime, noProperty = true, true
	for _, f := range fields {
		if ruleIn(ruleTimeFields, f) {
			noTime = false
		}
		if ruleIn(rulePropertyFields, f) {
			noProperty = false
		}
	}
	return noTime, noProperty
}

// ruleConditionFields returns the field names of a configured conditions
// list, and whether all of them are known. A custom field gives
// "custom_fields_<id>".
func ruleConditionFields(v attr.Value) ([]string, bool) {
	l, ok := v.(types.List)
	if !ok || l.IsUnknown() {
		return nil, false
	}
	out := make([]string, len(l.Elements()))
	complete := true
	for i, e := range l.Elements() {
		o, ok := e.(types.Object)
		if !ok || !known(o) {
			complete = false
			continue
		}
		a := o.Attributes()
		field, cf := ruleAttrString(a, "field"), ruleAttrString(a, "custom_field_id")
		switch {
		case known(field):
			out[i] = field.ValueString()
		case ruleIsSet(cf) && field.IsNull():
			out[i] = "custom_fields_" + cf.ValueString()
		default:
			complete = false
		}
	}
	return out, complete
}

// NewAutomationResource returns the zendesk_automation resource.
func NewAutomationResource() resource.Resource { return &automationResource{} }

type automationResource struct {
	client *zendesk.Client
}

type automationModel struct {
	ID         types.String         `tfsdk:"id"`
	Title      types.String         `tfsdk:"title"`
	Active     types.Bool           `tfsdk:"active"`
	Default    types.Bool           `tfsdk:"default"`
	Conditions *ruleConditionsModel `tfsdk:"conditions"`
	Actions    []ruleActionModel    `tfsdk:"actions"`
	Timeouts   timeouts.Value       `tfsdk:"timeouts"`
}

// fromAPI maps an automation to the model. The model's own conditions and
// actions are the prior values that keep equivalent forms; hasPrior is
// false on import.
func (m *automationModel) fromAPI(a *zendesk.Automation, hasPrior bool) {
	var priorConditions *ruleConditionsModel
	var priorActions []ruleActionModel
	if hasPrior {
		priorConditions, priorActions = m.Conditions, m.Actions
	}
	m.ID = types.StringValue(zendesk.ID(a.ID))
	m.Title = types.StringValue(a.DisplayTitle())
	m.Active = types.BoolValue(a.Active)
	m.Default = types.BoolValue(a.Default)
	m.Conditions = ruleConditionsFromAPI(a.Conditions, priorConditions)
	m.Actions = ruleActionsFromAPI(a.Actions, priorActions, hasPrior)
}

// body always carries the complete conditions and actions: Zendesk clears
// both when either is updated. Conditions go at the top level as all and
// any, as Zendesk documents for automations. Position is never sent.
func (m *automationModel) body() map[string]any {
	body := map[string]any{
		"title":   m.Title.ValueString(),
		"actions": ruleActionListBody(m.Actions),
	}
	for k, v := range m.Conditions.apiBody() {
		body[k] = v
	}
	putBool(body, "active", m.Active)
	return body
}

// keepConfigured restores the configured title, conditions and actions
// after an apply, so that a value Zendesk normalizes shows up as drift on
// the next plan rather than as an inconsistent result.
func (m *automationModel) keepConfigured(plan *automationModel) {
	m.Title = plan.Title
	m.Conditions = plan.Conditions
	m.Actions = plan.Actions
}

func (r *automationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_automation"
}

func (r *automationResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An automation, which changes tickets or sends notifications when tickets have matched " +
			"its conditions for some time. Zendesk checks automations every hour. Conditions and actions are always " +
			"sent complete, because Zendesk replaces both when either changes. Values are sent as strings.\n\n" +
			"Zendesk requires `conditions.all` to have at least one time-based condition (`NEW`, `OPEN`, `PENDING`, " +
			"`HOLD`, `SOLVED`, `assigned_at`, `updated_at`, `requester_updated_at`, `assignee_updated_at`, " +
			"`due_date` or `until_due_date`, with a number of hours as the value) and a condition on `status`, " +
			"`type`, `group_id`, `assignee_id` or `requester_id` (or `custom_status_id`). Time-based conditions " +
			"can't be used in `conditions.any`. These are checked at plan time. Zendesk also requires the " +
			"automation to stop matching a ticket once it has acted, or it would act again every hour: use a " +
			"time-based condition with `is`, which is true only once, or an action that makes one of the " +
			"conditions false, such as adding a tag that a `not_includes` condition tests. Zendesk checks that, " +
			"and refuses an active automation with the same conditions and actions as another.\n\n" +
			"Each condition and action has one canonical form, checked at plan time, so reading it back matches the " +
			"configuration: custom ticket fields use `custom_field_id`; a single value uses `value` and a list " +
			"`values`; and `notification_webhook` actions use `webhook_id` and `body`.\n\n" +
			"The automation's position isn't managed. Optional attributes left out of the configuration keep the " +
			"value Zendesk has. Destroying a default automation that Zendesk won't delete only removes it from " +
			"state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The automation ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The automation's title. Dynamic content placeholders such as `{{dc.example}}` " +
					"are kept as written.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"active": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the automation runs. Left as Zendesk has it when omitted; new " +
					"automations are active. Set `false` to create one without running it.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is one of the automations Zendesk creates with the account.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"conditions": ruleConditionsSchema("automation"),
			"actions": func() schema.ListNestedAttribute {
				a := ruleActionsSchema("automation")
				a.Validators = []validator.List{listvalidator.SizeAtLeast(1)}
				return a
			}(),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *automationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ValidateConfig checks the conditions Zendesk requires of automations.
// Lists or fields not yet known are checked by Zendesk.
func (r *automationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var conditions types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("conditions"), &conditions)...)
	if resp.Diagnostics.HasError() || !known(conditions) {
		return
	}
	attrs := conditions.Attributes()
	anyFields, _ := ruleConditionFields(attrs["any"])
	for i, f := range anyFields {
		if ruleIn(ruleTimeFields, f) {
			resp.Diagnostics.AddAttributeError(path.Root("conditions").AtName("any").AtListIndex(i).AtName("field"),
				"Time-based condition in any",
				fmt.Sprintf("%s is a time-based condition, which Zendesk only allows in conditions.all.", f))
		}
	}
	allFields, complete := ruleConditionFields(attrs["all"])
	if !complete {
		return
	}
	noTime, noProperty := ruleAutomationMissing(allFields)
	p := path.Root("conditions").AtName("all")
	if noTime {
		resp.Diagnostics.AddAttributeError(p, "Missing time-based condition",
			"Zendesk requires at least one time-based condition in conditions.all, such as "+
				"{ field = \"PENDING\", operator = \"greater_than\", value = \"24\" }. Time-based fields: "+
				strings.Join(ruleTimeFields, ", ")+".")
	}
	if noProperty {
		resp.Diagnostics.AddAttributeError(p, "Missing ticket condition",
			"Zendesk requires conditions.all to test one of status, type, group_id, assignee_id or requester_id "+
				"(custom_status_id counts too), such as { field = \"status\", operator = \"is\", value = \"pending\" }.")
	}
}

// ruleAutomationHint explains Zendesk's rules for automations.
func ruleAutomationHint(err error, isDefault bool) string {
	switch zendesk.KindOf(err) {
	case zendesk.KindInvalid:
		return "Zendesk rejected the automation. An automation needs, in conditions.all, a time-based condition and " +
			"a condition on status, type, group_id, assignee_id or requester_id. It must also stop matching a ticket " +
			"once it has acted, or it would act again every hour: use a time-based condition with is, which is true " +
			"only once, or an action that makes one of the conditions false, such as adding a tag that a " +
			"not_includes condition tests. An active automation can't have the same conditions and actions as " +
			"another active one. Check each condition and action against Zendesk's conditions and actions references."
	case zendesk.KindForbidden:
		if isDefault {
			return "Zendesk restricts changes to some of its default automations. Change this one in Zendesk's admin " +
				"center, or remove it from the configuration."
		}
	}
	return ""
}

func (r *automationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan automationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	title := plan.Title.ValueString()
	a, err := createObject(ctx, r.client, zendesk.Automations, plan.body(),
		func(a zendesk.Automation) bool { return a.DisplayTitle() == title },
		func(a zendesk.Automation) string { return a.CreatedAt },
		func(a zendesk.Automation) string { return zendesk.ID(a.ID) })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating automation %q failed", title), err, ruleAutomationHint(err, false))
		return
	}
	configured := plan
	plan.fromAPI(a, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *automationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state automationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	a, err := zendesk.Find[zendesk.Automation](ctx, r.client, zendesk.Automations, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Automation %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading automation %s failed", id), err)
		return
	}
	// After import, state has only the ID, so there is no prior form.
	state.fromAPI(a, state.Conditions != nil || state.Actions != nil)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *automationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan automationModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	a, err := zendesk.Update[zendesk.Automation](ctx, r.client, zendesk.Automations, id, plan.body())
	if err == nil && a == nil {
		a, err = zendesk.Read[zendesk.Automation](ctx, r.client, zendesk.Automations, id)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating automation %s failed", id), err,
			ruleAutomationHint(err, plan.Default.ValueBool()))
		return
	}
	configured := plan
	plan.fromAPI(a, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *automationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state automationModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	err := zendesk.Delete(ctx, r.client, zendesk.Automations, id)
	if kind := zendesk.KindOf(err); state.Default.ValueBool() && (kind == zendesk.KindForbidden || kind == zendesk.KindInvalid) {
		resp.Diagnostics.AddWarning("The default automation was only removed from state",
			fmt.Sprintf("Zendesk doesn't let automation %s, one of the account's default automations, be deleted, so "+
				"it was left in Zendesk as it is. To turn it off, set active = false and apply before removing it from "+
				"the configuration.\n\n%s", id, explain(err)))
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting automation %s failed", id), err)
	}
}

func (r *automationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Automations, req.ID, "zendesk_automation",
		func(a zendesk.Automation) string { return a.DisplayTitle() },
		func(a zendesk.Automation) string { return zendesk.ID(a.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_automation failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
