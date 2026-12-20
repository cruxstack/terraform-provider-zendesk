// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &viewResource{}
	_ resource.ResourceWithImportState = &viewResource{}
	_ resource.ResourceWithModifyPlan  = &viewResource{}
)

// NewViewResource returns the zendesk_view resource.
func NewViewResource() resource.Resource { return &viewResource{} }

type viewResource struct {
	client *zendesk.Client
}

type viewModel struct {
	ID          types.String         `tfsdk:"id"`
	Title       types.String         `tfsdk:"title"`
	Description types.String         `tfsdk:"description"`
	Active      types.Bool           `tfsdk:"active"`
	Default     types.Bool           `tfsdk:"default"`
	Conditions  *ruleConditionsModel `tfsdk:"conditions"`
	Execution   types.Object         `tfsdk:"execution"`
	Restriction types.Object         `tfsdk:"restriction"`
	Timeouts    timeouts.Value       `tfsdk:"timeouts"`
}

// fromAPI maps a view to the model. The model's conditions and execution
// are the prior values that keep equivalent forms; hasPrior is false on
// import.
func (m *viewModel) fromAPI(ctx context.Context, v *zendesk.View, hasPrior bool, diags *diag.Diagnostics) {
	var priorConditions *ruleConditionsModel
	var priorExec *viewExecutionModel
	if hasPrior {
		priorConditions = m.Conditions
		var e viewExecutionModel
		if viewObjectAs(ctx, m.Execution, &e, diags) {
			priorExec = &e
		}
	}
	m.ID = types.StringValue(zendesk.ID(v.ID))
	m.Title = types.StringValue(v.DisplayTitle())
	m.Description = types.StringValue(v.Description)
	m.Active = types.BoolValue(v.Active)
	m.Default = types.BoolValue(v.Default)
	m.Conditions = ruleConditionsFromAPI(v.Conditions, priorConditions)
	m.Execution = viewExecutionFromAPI(v.Execution, priorExec)
	m.Restriction = viewRestrictionFromAPI(v.Restriction)
}

// keepConfigured puts the planned title, conditions, restriction and known
// execution values back after an apply, so that a value Zendesk normalizes
// shows up as drift on the next plan rather than as an inconsistent result.
func (m *viewModel) keepConfigured(plan *viewModel) {
	m.Title = plan.Title
	m.Conditions = plan.Conditions
	m.Execution = viewMergeKnown(plan.Execution, m.Execution)
	m.Restriction = plan.Restriction
}

// body is the view in the read shape; zendesk.ViewWriteBody turns it into
// the shape Zendesk accepts. prior is the state on update, nil on create.
// Position is never sent.
func (m *viewModel) body(ctx context.Context, prior *viewModel, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{
		"title":      m.Title.ValueString(),
		"conditions": m.Conditions.apiBody(),
	}
	putString(body, "description", m.Description)
	putBool(body, "active", m.Active)

	var e viewExecutionModel
	if viewObjectAs(ctx, m.Execution, &e, diags) {
		exec := map[string]any{}
		if known(e.Columns) {
			exec["columns"] = viewStringsOf(e.Columns.Elements())
		}
		for _, kind := range []struct {
			name      string
			by, order types.String
		}{{"group", e.GroupBy, e.GroupOrder}, {"sort", e.SortBy, e.SortOrder}} {
			if known(kind.by) {
				if kind.by.ValueString() == "" {
					exec[kind.name+"_by"] = nil
				} else {
					exec[kind.name+"_by"] = kind.by.ValueString()
				}
			}
			if known(kind.order) && kind.order.ValueString() != "" {
				exec[kind.name+"_order"] = kind.order.ValueString()
			}
		}
		if len(exec) > 0 {
			body["execution"] = exec
		}
	}

	var r viewRestrictionModel
	switch {
	case viewObjectAs(ctx, m.Restriction, &r, diags):
		body["restriction"] = map[string]any{"type": r.Type.ValueString(), "ids": viewStringsOf(r.IDs.Elements())}
	case prior != nil && !prior.Restriction.IsNull():
		// Zendesk documents no restriction as null.
		body["restriction"] = nil
	}
	return body
}

func (r *viewResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_view"
}

func (r *viewResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A shared or personal ticket view: the tickets that meet its conditions, shown with its " +
			"columns, grouping and sorting.\n\n" +
			"Zendesk accepts views with `all`, `any` and `output` but returns them with `conditions` and `execution`; " +
			"the provider sends and reads each shape, and this resource uses the returned one. Conditions are always " +
			"sent complete. Each condition has one canonical form, checked at plan time, so reading it back matches " +
			"the configuration: custom ticket fields use `custom_field_id`, and a single value uses `value` and a " +
			"list `values`. Values are sent as strings.\n\n" +
			"The view's position isn't managed here; use `zendesk_view_order`. Optional attributes left out of the " +
			"configuration keep the value Zendesk has, except `restriction`, whose absence means every agent can use " +
			"the view. Destroying one of Zendesk's standard views only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The view ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The view's title. Dynamic content placeholders such as `{{dc.example}}` are kept " +
					"as written.",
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
				MarkdownDescription: "Whether agents see the view. Left as Zendesk has it when omitted; new views are " +
					"active.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether this is one of Zendesk's standard views, which destroy only removes from " +
					"state.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"conditions": schema.SingleNestedAttribute{
				Required: true,
				MarkdownDescription: "The tickets the view shows. Zendesk replaces both lists together, so both are " +
					"always sent; `any` left out is sent empty. See Zendesk's conditions reference for the fields and " +
					"operators views support; `GET /api/v2/views/definitions` lists the account's.",
				Attributes: map[string]schema.Attribute{
					"all": viewConditionList("Conditions that must all be met (logical AND), in order. At least one "+
						"must test `status`, `type`, `group_id`, `assignee_id` or `requester_id` (or `custom_status_id`).", true,
						listvalidator.SizeAtLeast(1), viewAllValidator{}),
					"any": viewConditionList("Conditions of which at least one must be met (logical OR), in order. "+
						"Time-based conditions, such as `NEW` or `updated_at`, are only allowed in `all`.", false,
						viewAnyValidator{}),
				},
			},
			"execution": schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "How the view shows tickets. Sent to Zendesk as `output`. Left as Zendesk has it " +
					"when omitted, and so is each attribute left out; Zendesk picks the columns, grouping and sorting " +
					"of a new view.",
				PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
				Validators:    []validator.Object{viewExecutionValidator{}},
				Attributes: map[string]schema.Attribute{
					"columns": schema.ListAttribute{
						ElementType: types.StringType,
						Optional:    true,
						Computed:    true,
						MarkdownDescription: "The columns shown, in order, at most 10: system columns by name, such as " +
							"`nice_id`, `description` (Subject), `requester`, `created`, `updated`, `status` or " +
							"`custom_status_id`, and custom ticket fields by ID. Zendesk may return `description` as " +
							"`subject`; the configured name is kept.",
						PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
						Validators: []validator.List{
							listvalidator.SizeBetween(1, 10),
							listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
						},
					},
					"group_by": viewSortColumnSchema("group"),
					"group_order": schema.StringAttribute{
						Optional: true,
						Computed: true,
						MarkdownDescription: "`asc` or `desc`. Left as Zendesk has it when omitted; Zendesk picks it " +
							"when `group_by` changes. `\"\"` when the view isn't grouped.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
						Validators:    []validator.String{stringvalidator.OneOf("asc", "desc")},
					},
					"sort_by": viewSortColumnSchema("sort"),
					"sort_order": schema.StringAttribute{
						Optional: true,
						Computed: true,
						MarkdownDescription: "`asc` or `desc`. Left as Zendesk has it when omitted; Zendesk picks it " +
							"when `sort_by` changes. `\"\"` when the view has no sort column.",
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
						Validators:    []validator.String{stringvalidator.OneOf("asc", "desc")},
					},
				},
			},
			"restriction": schema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "Who can use the view. Leave it out to share the view with every agent; removing " +
					"it from the configuration shares the view with every agent again.",
				Validators: []validator.Object{viewRestrictionValidator{}},
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "`Group` to share the view with groups, or `User` for one user's personal view.",
						Validators:          []validator.String{stringvalidator.OneOf("Group", "User")},
					},
					"ids": schema.SetAttribute{
						ElementType: types.StringType,
						Required:    true,
						MarkdownDescription: "The group IDs, such as `zendesk_group.example.id`, or the one user ID. " +
							"Personal views of other users aren't listed to the provider's user, so import those by ID.",
						Validators: []validator.Set{
							setvalidator.SizeAtLeast(1),
							setvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric ID")),
						},
					},
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func viewSortColumnSchema(kind string) schema.StringAttribute {
	verb := map[string]string{"group": "Groups", "sort": "Sorts"}[kind]
	return schema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: verb + " tickets by a column: a system column name, such as `status`, `priority` or " +
			"`updated`, or a custom ticket field ID. `description`, `subject`, `submitter` and `custom_status_id` " +
			"aren't supported. `\"\"` means none. Left as Zendesk has it when omitted.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		Validators:    []validator.String{stringvalidator.NoneOf("description", "subject", "submitter", "custom_status_id")},
	}
}

func (r *viewResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan lets Zendesk pick the order of a new group or sort column when
// the configuration leaves the order out, rather than keeping the old one.
func (r *viewResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var planObj, stateObj, cfgObj types.Object
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("execution"), &planObj)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("execution"), &stateObj)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("execution"), &cfgObj)...)
	if resp.Diagnostics.HasError() || !known(planObj) || !known(stateObj) {
		return
	}
	pa, sa := planObj.Attributes(), stateObj.Attributes()
	ca := map[string]attr.Value{}
	if known(cfgObj) {
		ca = cfgObj.Attributes()
	}
	out := make(map[string]attr.Value, len(pa))
	for k, v := range pa {
		out[k] = v
	}
	changed := false
	for _, kind := range []string{"group", "sort"} {
		pb, sb := ruleAttrString(pa, kind+"_by"), ruleAttrString(sa, kind+"_by")
		cfgOrder := ruleAttrString(ca, kind+"_order")
		if known(pb) && known(sb) && pb.ValueString() != sb.ValueString() && cfgOrder.IsNull() {
			out[kind+"_order"] = types.StringUnknown()
			changed = true
		}
	}
	if changed {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("execution"),
			types.ObjectValueMust(viewExecutionAttrTypes, out))...)
	}
}

// viewHint points invalid views at the documented rules.
func viewHint(err error) string {
	if zendesk.KindOf(err) == zendesk.KindInvalid {
		return "Zendesk rejected the view. At least one all condition must test status, type, group_id, " +
			"assignee_id or requester_id; check each condition against Zendesk's conditions reference " +
			"(GET /api/v2/views/definitions lists what the account supports). Columns, group_by and sort_by must be " +
			"view columns or custom ticket field IDs, and restricted groups and users must exist."
	}
	return ""
}

func (r *viewResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan viewModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	body := plan.body(ctx, nil, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	title := plan.Title.ValueString()
	v, err := createObject(ctx, r.client, zendesk.Views, zendesk.ViewWriteBody(body),
		func(v zendesk.View) bool { return v.DisplayTitle() == title },
		func(v zendesk.View) string { return v.CreatedAt },
		func(v zendesk.View) string { return zendesk.ID(v.ID) })
	if err == nil {
		v, err = zendesk.CompleteView(ctx, r.client, zendesk.ID(v.ID), v)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating view %q failed", title), err, viewHint(err))
		return
	}
	configured := plan
	plan.fromAPI(ctx, v, true, &resp.Diagnostics)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *viewResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state viewModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	v, err := zendesk.FindView(ctx, r.client, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("View %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading view %s failed", id), err)
		return
	}
	// After import, state has only the ID, so there is no prior form.
	state.fromAPI(ctx, v, state.Conditions != nil, &resp.Diagnostics)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *viewResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, state viewModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	body := plan.body(ctx, &state, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	id := plan.ID.ValueString()
	v, err := zendesk.UpdateView(ctx, r.client, id, body)
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating view %s failed", id), err, viewHint(err))
		return
	}
	configured := plan
	plan.fromAPI(ctx, v, true, &resp.Diagnostics)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *viewResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state viewModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if state.Default.ValueBool() {
		resp.Diagnostics.AddWarning("The standard view was only removed from state",
			fmt.Sprintf("View %s is one of Zendesk's standard views, which can't be restored once deleted, so it was "+
				"left as it is. Set active = false before removing it from the configuration to hide it.", id))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.Views, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting view %s failed", id), err)
	}
}

func (r *viewResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Views, req.ID, "zendesk_view",
		func(v zendesk.View) string { return v.DisplayTitle() },
		func(v zendesk.View) string { return zendesk.ID(v.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_view failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
