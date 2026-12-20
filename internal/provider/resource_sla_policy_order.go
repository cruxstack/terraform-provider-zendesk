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
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.ResourceWithConfigure   = &slaPolicyOrderResource{}
	_ resource.ResourceWithImportState = &slaPolicyOrderResource{}
)

const viewSLAOrderID = "sla_policy_order"

// NewSLAPolicyOrderResource returns the zendesk_sla_policy_order resource.
func NewSLAPolicyOrderResource() resource.Resource { return &slaPolicyOrderResource{} }

type slaPolicyOrderResource struct {
	client *zendesk.Client
}

type slaPolicyOrderModel struct {
	ID           types.String   `tfsdk:"id"`
	SLAPolicyIDs []types.String `tfsdk:"sla_policy_ids"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

func (r *slaPolicyOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sla_policy_order"
}

func (r *slaPolicyOrderResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The order SLA policies are matched in: Zendesk applies the first policy whose filter " +
			"a ticket matches. A singleton: declare it once per account. The listed policies come first, in the " +
			"order given; the others follow in their current relative order. Plan reports drift when the listed " +
			"policies aren't first in that order.\n\n" +
			"The order is set with Zendesk's reorder endpoint, which is sent every policy. Reference the policies' " +
			"`id` attributes so they're applied first. Destroying this resource only removes it from state; the " +
			"policies keep their order. Needs the Support Professional or Suite Growth plan or above.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Always `sla_policy_order`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"sla_policy_ids": schema.ListAttribute{
				ElementType: types.StringType,
				Required:    true,
				MarkdownDescription: "SLA policy IDs in matching order. They're placed first; policies not listed " +
					"follow them. Each ID appears once.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric SLA policy ID")),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *slaPolicyOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// viewSLAPoliciesInOrder lists policies in matching order: position, then
// ID.
func viewSLAPoliciesInOrder(ctx context.Context, c *zendesk.Client) ([]zendesk.SLAPolicy, error) {
	ps, err := zendesk.List[zendesk.SLAPolicy](ctx, c, zendesk.SLAPolicies)
	if err != nil {
		return nil, err
	}
	viewSortByPosition(ps, func(p zendesk.SLAPolicy) int64 { return p.Position }, func(p zendesk.SLAPolicy) int64 { return p.ID })
	return ps, nil
}

func viewSLAIDs(ps []zendesk.SLAPolicy) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = zendesk.ID(p.ID)
	}
	return out
}

// apply sends every policy, the listed ones first.
func (r *slaPolicyOrderResource) apply(ctx context.Context, m *slaPolicyOrderModel, diags *diag.Diagnostics) {
	const summary = "Ordering SLA policies failed"
	current, err := viewSLAPoliciesInOrder(ctx, r.client)
	if err != nil {
		ruleAddAPIError(diags, summary, err, viewSLAHint(err))
		return
	}
	exists := make(map[string]bool, len(current))
	for _, p := range current {
		exists[zendesk.ID(p.ID)] = true
	}
	want := ruleStrings(m.SLAPolicyIDs)
	var missing []string
	listed := make(map[string]bool, len(want))
	order := make([]int64, 0, len(current))
	for _, id := range want {
		if !exists[id] {
			missing = append(missing, id)
			continue
		}
		listed[id] = true
		n, _ := zendesk.ParseID(id)
		order = append(order, n)
	}
	if len(missing) > 0 {
		diags.AddAttributeError(path.Root("sla_policy_ids"), "Unknown SLA policies in sla_policy_ids",
			fmt.Sprintf("No SLA policy has the ID %s. Remove it from sla_policy_ids.", strings.Join(missing, ", ")))
		return
	}
	if viewHasPrefix(viewSLAIDs(current), want) {
		return
	}
	for _, p := range current {
		if !listed[zendesk.ID(p.ID)] {
			order = append(order, p.ID)
		}
	}
	if err := zendesk.ReorderSLAPolicies(ctx, r.client, order); err != nil {
		ruleAddAPIError(diags, summary, err, viewSLAHint(err))
	}
}

func (r *slaPolicyOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan slaPolicyOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = types.StringValue(viewSLAOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *slaPolicyOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state slaPolicyOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	current, err := viewSLAPoliciesInOrder(ctx, r.client)
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, "Reading the SLA policy order failed", err, viewSLAHint(err))
		return
	}
	got := viewSLAIDs(current)
	want := ruleStrings(state.SLAPolicyIDs)
	switch {
	case state.SLAPolicyIDs == nil:
		// Imported: adopt the whole current order.
		state.SLAPolicyIDs = ruleStringList(got)
	case !viewHasPrefix(got, want):
		state.SLAPolicyIDs = ruleStringList(got[:min(len(want), len(got))])
	}
	state.ID = types.StringValue(viewSLAOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *slaPolicyOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan slaPolicyOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	r.apply(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = types.StringValue(viewSLAOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete leaves the order as it is.
func (r *slaPolicyOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *slaPolicyOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) != viewSLAOrderID {
		resp.Diagnostics.AddError("Importing zendesk_sla_policy_order failed",
			fmt.Sprintf("The import ID must be %q.", viewSLAOrderID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), viewSLAOrderID)...)
}
