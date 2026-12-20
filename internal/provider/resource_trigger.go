// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.ResourceWithConfigure   = &triggerResource{}
	_ resource.ResourceWithImportState = &triggerResource{}
)

// NewTriggerResource returns the zendesk_trigger resource.
func NewTriggerResource() resource.Resource { return &triggerResource{} }

type triggerResource struct {
	client *zendesk.Client
}

type triggerModel struct {
	ID          types.String         `tfsdk:"id"`
	Title       types.String         `tfsdk:"title"`
	Description types.String         `tfsdk:"description"`
	Active      types.Bool           `tfsdk:"active"`
	CategoryID  types.String         `tfsdk:"category_id"`
	Conditions  *ruleConditionsModel `tfsdk:"conditions"`
	Actions     []ruleActionModel    `tfsdk:"actions"`
	Timeouts    timeouts.Value       `tfsdk:"timeouts"`
}

// fromAPI maps a trigger to the model. The model's own conditions and
// actions are the prior values that keep equivalent forms; hasPrior is
// false on import.
func (m *triggerModel) fromAPI(t *zendesk.Trigger, hasPrior bool) {
	var priorConditions *ruleConditionsModel
	var priorActions []ruleActionModel
	if hasPrior {
		priorConditions, priorActions = m.Conditions, m.Actions
	}
	m.ID = types.StringValue(zendesk.ID(t.ID))
	m.Title = types.StringValue(t.DisplayTitle())
	m.Description = types.StringValue(t.Description)
	m.Active = types.BoolValue(t.Active)
	if t.CategoryID == "" {
		m.CategoryID = types.StringNull()
	} else {
		m.CategoryID = types.StringValue(t.CategoryID)
	}
	m.Conditions = ruleConditionsFromAPI(t.Conditions, priorConditions)
	m.Actions = ruleActionsFromAPI(t.Actions, priorActions, hasPrior)
}

// body always carries the complete conditions and actions: Zendesk clears
// both when either is updated. Position is never sent.
func (m *triggerModel) body() map[string]any {
	body := map[string]any{
		"title":      m.Title.ValueString(),
		"conditions": m.Conditions.apiBody(),
		"actions":    ruleActionListBody(m.Actions),
	}
	putString(body, "description", m.Description)
	putBool(body, "active", m.Active)
	putString(body, "category_id", m.CategoryID)
	return body
}

func (r *triggerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trigger"
}

func (r *triggerResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A ticket trigger, which changes tickets or sends notifications when tickets are created " +
			"or updated and its conditions are met. Conditions and actions are always sent complete, because " +
			"Zendesk replaces both when either changes. Values are sent as strings.\n\n" +
			"Each condition and action has one canonical form, checked at plan time, so reading it back matches the " +
			"configuration: custom ticket fields use `custom_field_id`; a single value uses `value` and a list " +
			"`values`; and `notification_webhook` actions use `webhook_id` and `body`. Field names, operators and " +
			"values are otherwise checked by Zendesk.\n\n" +
			"The trigger's position isn't managed here; use `zendesk_trigger_order`. Optional attributes left out " +
			"of the configuration keep the value Zendesk has.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The trigger ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The trigger's title. Dynamic content placeholders such as `{{dc.example}}` are " +
					"kept as written.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the trigger runs. Left as Zendesk has it when omitted; new triggers are " +
					"active. Active triggers count toward the plan's limit.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"category_id": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The trigger category, such as `zendesk_trigger_category.example.id`. Left as " +
					"Zendesk has it when omitted; when categories are on, Zendesk puts new triggers in a default " +
					"category.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"conditions": ruleConditionsSchema("trigger"),
			"actions": func() schema.ListNestedAttribute {
				a := ruleActionsSchema("trigger")
				a.Validators = []validator.List{listvalidator.SizeAtLeast(1)}
				return a
			}(),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *triggerResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ruleTriggerHint points invalid triggers at the references.
func ruleTriggerHint(err error) string {
	if zendesk.KindOf(err) == zendesk.KindInvalid {
		return "Zendesk rejected the trigger. Check each condition's field, operator and value, and each action's " +
			"field and value, against Zendesk's conditions and actions references; GET /api/v2/triggers/definitions " +
			"lists what the account supports. Referenced webhooks must be active and subscribe to " +
			"conditional_ticket_events."
	}
	return ""
}

// keepConfigured restores the configured title, conditions and actions
// after an apply, so that a value Zendesk normalizes shows up as drift on
// the next plan rather than as an inconsistent result.
func (m *triggerModel) keepConfigured(plan *triggerModel) {
	m.Title = plan.Title
	m.Conditions = plan.Conditions
	m.Actions = plan.Actions
}

func (r *triggerResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	title := plan.Title.ValueString()
	t, err := createObject(ctx, r.client, zendesk.Triggers, plan.body(),
		func(t zendesk.Trigger) bool { return t.DisplayTitle() == title },
		func(t zendesk.Trigger) string { return t.CreatedAt },
		func(t zendesk.Trigger) string { return zendesk.ID(t.ID) })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating trigger %q failed", title), err, ruleTriggerHint(err))
		return
	}
	configured := plan
	plan.fromAPI(t, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// ruleFindTrigger reads a trigger from the list snapshot, or directly when
// the list entry lacks category_id.
func ruleFindTrigger(ctx context.Context, c *zendesk.Client, id string) (*zendesk.Trigger, error) {
	t, err := zendesk.Find[zendesk.Trigger](ctx, c, zendesk.Triggers, id)
	if err == nil && !t.HasCategoryID {
		return zendesk.Read[zendesk.Trigger](ctx, c, zendesk.Triggers, id)
	}
	return t, err
}

func (r *triggerResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state triggerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	t, err := ruleFindTrigger(ctx, r.client, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Trigger %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading trigger %s failed", id), err)
		return
	}
	// After import, state has only the ID, so there is no prior form.
	state.fromAPI(t, state.Conditions != nil || state.Actions != nil)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *triggerResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	t, err := zendesk.Update[zendesk.Trigger](ctx, r.client, zendesk.Triggers, id, plan.body())
	if err == nil && t == nil {
		t, err = zendesk.Read[zendesk.Trigger](ctx, r.client, zendesk.Triggers, id)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating trigger %s failed", id), err, ruleTriggerHint(err))
		return
	}
	configured := plan
	plan.fromAPI(t, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *triggerResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state triggerModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	if err := zendesk.Delete(ctx, r.client, zendesk.Triggers, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting trigger %s failed", id), err)
	}
}

func (r *triggerResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Triggers, req.ID, "zendesk_trigger",
		func(t zendesk.Trigger) string { return t.DisplayTitle() },
		func(t zendesk.Trigger) string { return zendesk.ID(t.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_trigger failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
