// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &slaPolicyResource{}
	_ resource.ResourceWithImportState = &slaPolicyResource{}
	_ resource.ResourceWithModifyPlan  = &slaPolicyResource{}
)

// viewSLAPriorities and viewSLAMetrics are the documented values.
var (
	viewSLAPriorities = []string{"low", "normal", "high", "urgent"}
	viewSLAMetrics    = []string{
		"agent_work_time", "first_reply_time", "next_reply_time", "pausable_update_time", "periodic_update_time",
		"requester_wait_time", "total_resolution_time",
	}
)

// NewSLAPolicyResource returns the zendesk_sla_policy resource.
func NewSLAPolicyResource() resource.Resource { return &slaPolicyResource{} }

type slaPolicyResource struct {
	client *zendesk.Client
}

type slaPolicyModel struct {
	ID            types.String         `tfsdk:"id"`
	Title         types.String         `tfsdk:"title"`
	Description   types.String         `tfsdk:"description"`
	Filter        *ruleConditionsModel `tfsdk:"filter"`
	PolicyMetrics []viewSLAMetricModel `tfsdk:"policy_metrics"`
	Timeouts      timeouts.Value       `tfsdk:"timeouts"`
}

type viewSLAMetricModel struct {
	Priority      types.String `tfsdk:"priority"`
	Metric        types.String `tfsdk:"metric"`
	Target        types.Int64  `tfsdk:"target"`
	BusinessHours types.Bool   `tfsdk:"business_hours"`
}

func (m viewSLAMetricModel) key() string {
	return m.Priority.ValueString() + "/" + m.Metric.ValueString()
}

// fromAPI maps a policy to the model. The model's filter and metrics are
// the prior values that keep equivalent forms and the configured order of
// the metrics; hasPrior is false on import.
func (m *slaPolicyModel) fromAPI(p *zendesk.SLAPolicy, hasPrior bool) {
	var priorFilter *ruleConditionsModel
	var priorMetrics []viewSLAMetricModel
	if hasPrior {
		priorFilter, priorMetrics = m.Filter, m.PolicyMetrics
	}
	m.ID = types.StringValue(zendesk.ID(p.ID))
	m.Title = types.StringValue(p.Title)
	m.Description = types.StringValue(p.Description)
	m.Filter = ruleConditionsFromAPI(p.Filter, priorFilter)
	m.PolicyMetrics = viewSLAMetricsFromAPI(p.PolicyMetrics, priorMetrics)
}

// viewSLAMetricsFromAPI maps metrics, in the prior order when Zendesk
// returned the same priority and metric pairs in another order.
func viewSLAMetricsFromAPI(api []zendesk.SLAPolicyMetric, prior []viewSLAMetricModel) []viewSLAMetricModel {
	out := make([]viewSLAMetricModel, len(api))
	for i, a := range api {
		out[i] = viewSLAMetricModel{
			Priority:      types.StringValue(a.Priority),
			Metric:        types.StringValue(a.Metric),
			Target:        types.Int64Value(a.Target),
			BusinessHours: types.BoolValue(a.BusinessHours),
		}
	}
	if len(prior) != len(out) {
		return out
	}
	byKey := make(map[string]viewSLAMetricModel, len(out))
	for _, o := range out {
		byKey[o.key()] = o
	}
	if len(byKey) != len(out) {
		return out
	}
	ordered := make([]viewSLAMetricModel, 0, len(out))
	for _, p := range prior {
		o, ok := byKey[p.key()]
		if !ok {
			return out
		}
		ordered = append(ordered, o)
	}
	return ordered
}

// keepConfigured puts the planned title, filter and known metric values
// back after an apply, so that a value Zendesk normalizes shows up as drift
// on the next plan rather than as an inconsistent result.
func (m *slaPolicyModel) keepConfigured(plan *slaPolicyModel) {
	m.Title = plan.Title
	m.Filter = plan.Filter
	byKey := make(map[string]viewSLAMetricModel, len(m.PolicyMetrics))
	for _, a := range m.PolicyMetrics {
		byKey[a.key()] = a
	}
	out := make([]viewSLAMetricModel, len(plan.PolicyMetrics))
	for i, p := range plan.PolicyMetrics {
		out[i] = p
		if !known(p.BusinessHours) {
			out[i].BusinessHours = types.BoolValue(byKey[p.key()].BusinessHours.ValueBool())
		}
	}
	m.PolicyMetrics = out
}

// body always carries the complete filter and metrics: Zendesk replaces
// them whole. Position is never sent.
func (m *slaPolicyModel) body() map[string]any {
	metrics := make([]map[string]any, 0, len(m.PolicyMetrics))
	for _, pm := range m.PolicyMetrics {
		b := map[string]any{
			"priority": pm.Priority.ValueString(),
			"metric":   pm.Metric.ValueString(),
			"target":   pm.Target.ValueInt64(),
		}
		putBool(b, "business_hours", pm.BusinessHours)
		metrics = append(metrics, b)
	}
	body := map[string]any{
		"title":          m.Title.ValueString(),
		"filter":         m.Filter.apiBody(),
		"policy_metrics": metrics,
	}
	putString(body, "description", m.Description)
	return body
}

func (r *slaPolicyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sla_policy"
}

func (r *slaPolicyResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A service level agreement policy: the reply and resolution targets, per priority, of " +
			"the tickets that match its filter. Needs the Support Professional or Suite Growth plan or above; " +
			"Zendesk returns 403 or 404 on other plans.\n\n" +
			"The filter and the metrics are always sent complete, because Zendesk replaces them whole. Each filter " +
			"condition has one canonical form, checked at plan time: custom ticket fields use `custom_field_id`, and " +
			"a single value uses `value` and a list `values`. Values are sent as strings.\n\n" +
			"The policy's position isn't managed here; use `zendesk_sla_policy_order`. Optional attributes left out " +
			"of the configuration keep the value Zendesk has.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The SLA policy ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"title": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The policy's title.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"filter": schema.SingleNestedAttribute{
				Required: true,
				MarkdownDescription: "The tickets the policy applies to. Both lists are always sent; a list left out is " +
					"sent empty, and a filter with no conditions matches every ticket. See Zendesk's conditions " +
					"reference for the fields SLA policies support; `GET /api/v2/slas/policies/definitions` lists the " +
					"account's.",
				Attributes: map[string]schema.Attribute{
					"all": viewConditionList("Conditions that must all be met (logical AND), in order.", false),
					"any": viewConditionList("Conditions of which at least one must be met (logical OR), in order.", false),
				},
			},
			"policy_metrics": schema.ListNestedAttribute{
				Required: true,
				MarkdownDescription: "The targets, one per priority and metric. Zendesk replaces them whole, so the " +
					"full list is always sent; `[]` removes every target. When Zendesk returns them in another order, " +
					"the configured order is kept.",
				Validators: []validator.List{viewMetricsUniqueValidator{}},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"priority": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The ticket priority the target applies to: `low`, `normal`, `high` or `urgent`.",
							Validators:          []validator.String{stringvalidator.OneOf(viewSLAPriorities...)},
						},
						"metric": schema.StringAttribute{
							Required: true,
							MarkdownDescription: "What is measured: `agent_work_time`, `first_reply_time`, " +
								"`next_reply_time`, `pausable_update_time`, `periodic_update_time`, " +
								"`requester_wait_time` or `total_resolution_time`.",
							Validators: []validator.String{stringvalidator.OneOf(viewSLAMetrics...)},
						},
						"target": schema.Int64Attribute{
							Required:            true,
							MarkdownDescription: "The target, in minutes.",
							Validators:          []validator.Int64{int64validator.AtLeast(1)},
						},
						"business_hours": schema.BoolAttribute{
							Optional: true,
							Computed: true,
							MarkdownDescription: "Whether the target is measured in business hours rather than " +
								"calendar hours. Left as Zendesk has it for the same priority and metric when omitted; " +
								"Zendesk measures a new target in calendar hours.",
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

func (r *slaPolicyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan keeps an omitted business_hours as Zendesk has it for the same
// priority and metric, wherever that metric moves in the list.
func (r *slaPolicyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var planList types.List
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("policy_metrics"), &planList)...)
	if resp.Diagnostics.HasError() || !known(planList) {
		return
	}
	var plan, state []viewSLAMetricModel
	resp.Diagnostics.Append(planList.ElementsAs(ctx, &plan, false)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("policy_metrics"), &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	byKey := make(map[string]types.Bool, len(state))
	for _, s := range state {
		byKey[s.key()] = s.BusinessHours
	}
	changed := false
	for i := range plan {
		if !plan[i].BusinessHours.IsUnknown() || !known(plan[i].Priority) || !known(plan[i].Metric) {
			continue
		}
		if v, ok := byKey[plan[i].key()]; ok && known(v) {
			plan[i].BusinessHours = v
			changed = true
		}
	}
	if changed {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("policy_metrics"), plan)...)
	}
}

func viewSLAHintOrInvalid(err error) string {
	if h := viewSLAHint(err); h != "" {
		return h
	}
	if zendesk.KindOf(err) == zendesk.KindInvalid {
		return "Zendesk rejected the SLA policy. Check each filter condition against Zendesk's conditions reference " +
			"(GET /api/v2/slas/policies/definitions lists what the account supports), and each metric's priority, " +
			"metric and target."
	}
	return ""
}

func (r *slaPolicyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan slaPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	title := plan.Title.ValueString()
	p, err := createObject(ctx, r.client, zendesk.SLAPolicies, plan.body(),
		func(p zendesk.SLAPolicy) bool { return p.Title == title },
		func(p zendesk.SLAPolicy) string { return p.CreatedAt },
		func(p zendesk.SLAPolicy) string { return zendesk.ID(p.ID) })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating SLA policy %q failed", title), err, viewSLAHintOrInvalid(err))
		return
	}
	configured := plan
	plan.fromAPI(p, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *slaPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state slaPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	p, err := viewFindSLAPolicy(ctx, r.client, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("SLA policy %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		err = viewAPIError(err)
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Reading SLA policy %s failed", id), err, viewSLAHint(err))
		return
	}
	// After import, state has only the ID, so there is no prior form.
	state.fromAPI(p, state.Filter != nil)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *slaPolicyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan slaPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	p, err := zendesk.Update[zendesk.SLAPolicy](ctx, r.client, zendesk.SLAPolicies, id, plan.body())
	if err == nil && p == nil {
		p, err = zendesk.Read[zendesk.SLAPolicy](ctx, r.client, zendesk.SLAPolicies, id)
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating SLA policy %s failed", id), err, viewSLAHintOrInvalid(err))
		return
	}
	configured := plan
	plan.fromAPI(p, true)
	plan.keepConfigured(&configured)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *slaPolicyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state slaPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	if err := zendesk.Delete(ctx, r.client, zendesk.SLAPolicies, id); err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting SLA policy %s failed", id), err, viewSLAHint(err))
	}
}

func (r *slaPolicyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.SLAPolicies, req.ID, "zendesk_sla_policy",
		func(p zendesk.SLAPolicy) string { return p.Title },
		func(p zendesk.SLAPolicy) string { return zendesk.ID(p.ID) })
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, "Importing zendesk_sla_policy failed", err, viewSLAHint(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// viewMetricsUniqueValidator checks that each priority and metric pair
// appears once.
type viewMetricsUniqueValidator struct{}

func (viewMetricsUniqueValidator) Description(context.Context) string {
	return "each priority and metric pair appears once"
}

func (v viewMetricsUniqueValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (viewMetricsUniqueValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !known(req.ConfigValue) {
		return
	}
	seen := map[string]bool{}
	for i, el := range req.ConfigValue.Elements() {
		o, ok := el.(types.Object)
		if !ok || !known(o) {
			continue
		}
		p, m := ruleAttrString(o.Attributes(), "priority"), ruleAttrString(o.Attributes(), "metric")
		if !known(p) || !known(m) {
			continue
		}
		k := p.ValueString() + "/" + m.ValueString()
		if seen[k] {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i), "Duplicate policy metric",
				fmt.Sprintf("%s for %s priority is set more than once. Keep one target per priority and metric.",
					m.ValueString(), p.ValueString()))
		}
		seen[k] = true
	}
}
