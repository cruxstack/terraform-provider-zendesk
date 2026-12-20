// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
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
	_ resource.ResourceWithConfigure   = &triggerOrderResource{}
	_ resource.ResourceWithImportState = &triggerOrderResource{}
)

// NewTriggerOrderResource returns the zendesk_trigger_order resource.
func NewTriggerOrderResource() resource.Resource { return &triggerOrderResource{} }

type triggerOrderResource struct {
	client *zendesk.Client
}

type triggerOrderModel struct {
	ID         types.String   `tfsdk:"id"`
	CategoryID types.String   `tfsdk:"category_id"`
	TriggerIDs []types.String `tfsdk:"trigger_ids"`
	Timeouts   timeouts.Value `tfsdk:"timeouts"`
}

func (r *triggerOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trigger_order"
}

func (r *triggerOrderResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The firing order of triggers within one trigger category. The listed triggers come " +
			"first in the category, in the order given; the category's other triggers follow in their current " +
			"relative order. Plan reports drift when the listed triggers aren't first in that order.\n\n" +
			"Positions are set with Zendesk's update_many endpoint. The provider reuses the positions the " +
			"category's triggers already hold (made strictly increasing) and assigns them in the new order, so " +
			"triggers in other categories keep theirs. Zendesk's reorder endpoint isn't used: it needs every active " +
			"trigger in the account and refuses to run once the account has more than one category.\n\n" +
			"Every listed trigger must already be in the category: set its `category_id`, and reference the " +
			"triggers' `id` attributes so they're applied first. Manage each category with one " +
			"`zendesk_trigger_order` at most. Destroying this resource only removes it from state; the triggers keep " +
			"their order.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The category ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"category_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The trigger category whose order this manages. Changing it replaces the resource.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"trigger_ids": schema.ListAttribute{
				ElementType: types.StringType,
				Required:    true,
				MarkdownDescription: "Trigger IDs in firing order. They're placed first in the category; triggers " +
					"not listed follow them. Each ID appears once.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric trigger ID")),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *triggerOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ruleCategoryTriggers lists a category's triggers in firing order:
// position, then ID.
func ruleCategoryTriggers(ctx context.Context, c *zendesk.Client, categoryID string) ([]zendesk.Trigger, error) {
	ts, err := zendesk.ListTriggersInCategory(ctx, c, categoryID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(ts, func(i, j int) bool {
		if ts[i].Position != ts[j].Position {
			return ts[i].Position < ts[j].Position
		}
		return ts[i].ID < ts[j].ID
	})
	return ts, nil
}

func ruleTriggerIDs(ts []zendesk.Trigger) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = zendesk.ID(t.ID)
	}
	return out
}

func ruleHasPrefix(ids, prefix []string) bool {
	if len(prefix) > len(ids) {
		return false
	}
	for i := range prefix {
		if ids[i] != prefix[i] {
			return false
		}
	}
	return true
}

// ruleOrderPositions returns the positions sorted triggers hold, made
// strictly increasing.
func ruleOrderPositions(sorted []zendesk.Trigger) []int64 {
	out := make([]int64, len(sorted))
	for i, t := range sorted {
		p := t.Position
		if i > 0 && p <= out[i-1] {
			p = out[i-1] + 1
		}
		out[i] = p
	}
	return out
}

// apply puts the listed triggers first in the category, in order.
func (r *triggerOrderResource) apply(ctx context.Context, m *triggerOrderModel, diags *diag.Diagnostics) {
	cat := m.CategoryID.ValueString()
	summary := fmt.Sprintf("Ordering the triggers of category %s failed", cat)
	if _, err := zendesk.Find[zendesk.TriggerCategory](ctx, r.client, zendesk.TriggerCategories, cat); err != nil {
		hint := ruleCategoryHint(err)
		if zendesk.IsNotFound(err) {
			hint = "The trigger category doesn't exist. Check category_id."
		}
		ruleAddAPIError(diags, summary, err, hint)
		return
	}
	current, err := ruleCategoryTriggers(ctx, r.client, cat)
	if err != nil {
		addAPIError(diags, summary, err)
		return
	}
	byID := make(map[string]zendesk.Trigger, len(current))
	for _, t := range current {
		byID[zendesk.ID(t.ID)] = t
	}
	want := ruleStrings(m.TriggerIDs)
	var missing []string
	for _, id := range want {
		if _, ok := byID[id]; !ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		diags.AddAttributeError(path.Root("trigger_ids"), "Triggers outside the category",
			fmt.Sprintf("Triggers %s aren't in category %s. Set their category_id to %q, or remove them from "+
				"trigger_ids.", strings.Join(missing, ", "), cat, cat))
		return
	}

	listed := make(map[string]bool, len(want))
	desired := make([]zendesk.Trigger, 0, len(current))
	for _, id := range want {
		listed[id] = true
		desired = append(desired, byID[id])
	}
	for _, t := range current {
		if !listed[zendesk.ID(t.ID)] {
			desired = append(desired, t)
		}
	}
	positions := ruleOrderPositions(current)
	first := -1
	for i, t := range desired {
		if t.Position != positions[i] {
			first = i
			break
		}
	}
	if first < 0 {
		return
	}
	// Every trigger from the first move on is sent, in order: when Zendesk
	// moves a trigger and renumbers the rest, one that was in place may not
	// be after earlier moves.
	updates := make([]map[string]any, 0, len(desired)-first)
	for i := first; i < len(desired); i++ {
		updates = append(updates, map[string]any{"id": desired[i].ID, "position": positions[i]})
	}
	for start := 0; start < len(updates); start += zendesk.MaxTriggersPerUpdateMany {
		end := min(start+zendesk.MaxTriggersPerUpdateMany, len(updates))
		if err := zendesk.UpdateManyTriggers(ctx, r.client, updates[start:end]); err != nil {
			addAPIError(diags, summary, err)
			return
		}
	}

	after, err := ruleCategoryTriggers(ctx, r.client, cat)
	if err != nil {
		addAPIError(diags, "Checking the trigger order failed", err)
		return
	}
	if got := ruleTriggerIDs(after); !ruleHasPrefix(got, want) {
		diags.AddError(summary, fmt.Sprintf("Zendesk accepted the new positions, but the category's triggers are now "+
			"in this order: %s. Run apply again; if the order still doesn't hold, report it as a provider issue.",
			strings.Join(got, ", ")))
	}
}

func (r *triggerOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerOrderModel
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
	plan.ID = plan.CategoryID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *triggerOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state triggerOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	cat := state.CategoryID.ValueString()
	if cat == "" {
		cat = state.ID.ValueString()
	}
	if _, err := zendesk.Find[zendesk.TriggerCategory](ctx, r.client, zendesk.TriggerCategories, cat); err != nil {
		if zendesk.IsNotFound(err) {
			removedWarning(&resp.Diagnostics, fmt.Sprintf("Trigger category %s", cat))
			resp.State.RemoveResource(ctx)
			return
		}
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Reading trigger category %s failed", cat), err, ruleCategoryHint(err))
		return
	}
	current, err := ruleCategoryTriggers(ctx, r.client, cat)
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading the triggers of category %s failed", cat), err)
		return
	}
	got := ruleTriggerIDs(current)
	want := ruleStrings(state.TriggerIDs)
	switch {
	case state.TriggerIDs == nil:
		// Imported: adopt the whole current order.
		state.TriggerIDs = ruleStringList(got)
	case !ruleHasPrefix(got, want):
		state.TriggerIDs = ruleStringList(got[:min(len(want), len(got))])
	}
	state.ID = types.StringValue(cat)
	state.CategoryID = types.StringValue(cat)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *triggerOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerOrderModel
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
	plan.ID = plan.CategoryID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete leaves the order as it is.
func (r *triggerOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *triggerOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := ruleResolveStringID(ctx, r.client, zendesk.TriggerCategories, req.ID, "zendesk_trigger_category",
		func(t zendesk.TriggerCategory) string { return t.Name },
		func(t zendesk.TriggerCategory) string { return t.ID })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_trigger_order failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("category_id"), id)...)
}
