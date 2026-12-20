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
	_ resource.ResourceWithConfigure   = &viewOrderResource{}
	_ resource.ResourceWithImportState = &viewOrderResource{}
)

const viewOrderID = "view_order"

// NewViewOrderResource returns the zendesk_view_order resource.
func NewViewOrderResource() resource.Resource { return &viewOrderResource{} }

type viewOrderResource struct {
	client *zendesk.Client
}

type viewOrderModel struct {
	ID       types.String   `tfsdk:"id"`
	ViewIDs  []types.String `tfsdk:"view_ids"`
	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

func (r *viewOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_view_order"
}

func (r *viewOrderResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The order of shared views, as agents see them. A singleton: declare it once per " +
			"account. The listed views come first, in the order given; the other shared views follow in their " +
			"current relative order, active or not. Plan reports drift when the listed views aren't first in that " +
			"order.\n\n" +
			"Positions are set with Zendesk's update_many endpoint. The provider reuses the positions the shared " +
			"views already hold (made strictly increasing) and assigns them in the new order. Personal views keep " +
			"theirs and can't be listed.\n\n" +
			"Reference the views' `id` attributes so they're applied first. Destroying this resource only removes " +
			"it from state; the views keep their order.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Always `view_order`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"view_ids": schema.ListAttribute{
				ElementType: types.StringType,
				Required:    true,
				MarkdownDescription: "Shared view IDs in display order. They're placed first; views not listed " +
					"follow them. Each ID appears once.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric view ID")),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *viewOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// viewSharedViews lists the shared views in display order: position, then
// ID. Personal views are left out.
func viewSharedViews(ctx context.Context, c *zendesk.Client) ([]zendesk.View, []zendesk.View, error) {
	all, err := zendesk.List[zendesk.View](ctx, c, zendesk.Views)
	if err != nil {
		return nil, nil, err
	}
	var shared, personal []zendesk.View
	for _, v := range all {
		if !v.Complete {
			// The list entry lacks the restriction; a direct read has it.
			full, err := zendesk.Read[zendesk.View](ctx, c, zendesk.Views, zendesk.ID(v.ID))
			if err != nil {
				return nil, nil, err
			}
			v = *full
		}
		if v.Restriction != nil && v.Restriction.Type == "User" {
			personal = append(personal, v)
			continue
		}
		shared = append(shared, v)
	}
	pos := func(v zendesk.View) int64 { return v.Position }
	id := func(v zendesk.View) int64 { return v.ID }
	viewSortByPosition(shared, pos, id)
	return shared, personal, nil
}

func viewIDs(vs []zendesk.View) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = zendesk.ID(v.ID)
	}
	return out
}

// apply puts the listed views first, in order.
func (r *viewOrderResource) apply(ctx context.Context, m *viewOrderModel, diags *diag.Diagnostics) {
	const summary = "Ordering views failed"
	current, personal, err := viewSharedViews(ctx, r.client)
	if err != nil {
		addAPIError(diags, summary, err)
		return
	}
	byID := make(map[string]zendesk.View, len(current))
	for _, v := range current {
		byID[zendesk.ID(v.ID)] = v
	}
	isPersonal := map[string]bool{}
	for _, v := range personal {
		isPersonal[zendesk.ID(v.ID)] = true
	}
	want := ruleStrings(m.ViewIDs)
	var missing, personalIDs []string
	for _, id := range want {
		switch {
		case isPersonal[id]:
			personalIDs = append(personalIDs, id)
		case byID[id].ID == 0:
			missing = append(missing, id)
		}
	}
	if len(personalIDs) > 0 {
		diags.AddAttributeError(path.Root("view_ids"), "Personal views in view_ids",
			fmt.Sprintf("Views %s are personal views, which aren't ordered with the shared views. Remove them from "+
				"view_ids.", strings.Join(personalIDs, ", ")))
		return
	}
	if len(missing) > 0 {
		diags.AddAttributeError(path.Root("view_ids"), "Unknown views in view_ids",
			fmt.Sprintf("No shared view has the ID %s. Remove it from view_ids.", strings.Join(missing, ", ")))
		return
	}

	listed := make(map[string]bool, len(want))
	desired := make([]zendesk.View, 0, len(current))
	for _, id := range want {
		listed[id] = true
		desired = append(desired, byID[id])
	}
	for _, v := range current {
		if !listed[zendesk.ID(v.ID)] {
			desired = append(desired, v)
		}
	}
	held := make([]int64, len(current))
	for i, v := range current {
		held[i] = v.Position
	}
	positions := viewOrderPositions(held)
	first := -1
	for i, v := range desired {
		if v.Position != positions[i] {
			first = i
			break
		}
	}
	if first < 0 {
		return
	}
	// Every view from the first move on is sent, in order: when Zendesk
	// moves a view and renumbers the rest, one that was in place may not be
	// after earlier moves.
	updates := make([]map[string]any, 0, len(desired)-first)
	for i := first; i < len(desired); i++ {
		updates = append(updates, map[string]any{"id": desired[i].ID, "position": positions[i]})
	}
	for start := 0; start < len(updates); start += zendesk.MaxViewsPerUpdateMany {
		end := min(start+zendesk.MaxViewsPerUpdateMany, len(updates))
		if err := zendesk.UpdateManyViews(ctx, r.client, updates[start:end]); err != nil {
			addAPIError(diags, summary, err)
			return
		}
	}

	after, _, err := viewSharedViews(ctx, r.client)
	if err != nil {
		addAPIError(diags, "Checking the view order failed", err)
		return
	}
	if got := viewIDs(after); !viewHasPrefix(got, want) {
		diags.AddError(summary, fmt.Sprintf("Zendesk accepted the new positions, but the shared views are now in "+
			"this order: %s. Run apply again; if the order still doesn't hold, report it as a provider issue.",
			strings.Join(got, ", ")))
	}
}

func (r *viewOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan viewOrderModel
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
	plan.ID = types.StringValue(viewOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *viewOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state viewOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	current, _, err := viewSharedViews(ctx, r.client)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Reading the view order failed", err)
		return
	}
	got := viewIDs(current)
	want := ruleStrings(state.ViewIDs)
	switch {
	case state.ViewIDs == nil:
		// Imported: adopt the whole current order.
		state.ViewIDs = ruleStringList(got)
	case !viewHasPrefix(got, want):
		state.ViewIDs = ruleStringList(got[:min(len(want), len(got))])
	}
	state.ID = types.StringValue(viewOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *viewOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan viewOrderModel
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
	plan.ID = types.StringValue(viewOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete leaves the order as it is.
func (r *viewOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *viewOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) != viewOrderID {
		resp.Diagnostics.AddError("Importing zendesk_view_order failed",
			fmt.Sprintf("The import ID must be %q.", viewOrderID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), viewOrderID)...)
}
