// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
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
	_ resource.ResourceWithConfigure   = &ticketFormOrderResource{}
	_ resource.ResourceWithImportState = &ticketFormOrderResource{}
)

const fieldFormOrderID = "ticket_form_order"

// NewTicketFormOrderResource returns the zendesk_ticket_form_order resource.
func NewTicketFormOrderResource() resource.Resource { return &ticketFormOrderResource{} }

type ticketFormOrderResource struct {
	client *zendesk.Client
}

type ticketFormOrderModel struct {
	ID            types.String   `tfsdk:"id"`
	TicketFormIDs types.List     `tfsdk:"ticket_form_ids"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

func (r *ticketFormOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ticket_form_order"
}

func (r *ticketFormOrderResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The order of ticket forms, which agents and end users see in the form menu. A " +
			"singleton: declare it once per account. The listed forms come first, in the listed order; every " +
			"other form follows in its current relative order. A plan shows drift when the listed forms aren't " +
			"first in that order. Destroying it only removes it from state and leaves the order as it is. " +
			fieldFormPlanHint,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Always `ticket_form_order`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"ticket_form_ids": schema.ListAttribute{
				Required:    true,
				ElementType: types.StringType,
				MarkdownDescription: "The IDs of the forms to put first, in order. Forms left out keep their " +
					"relative order after these. Every ID must be an existing form.",
				Validators: []validator.List{listvalidator.SizeAtLeast(1), listvalidator.UniqueValues()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *ticketFormOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *ticketFormOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan ticketFormOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if summary, detail := fieldFormOrderApply(ctx, r.client, plan.TicketFormIDs); summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	plan.ID = types.StringValue(fieldFormOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ticketFormOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state ticketFormOrderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	forms, err := zendesk.ListTicketFormsInOrder(ctx, r.client)
	if err != nil {
		resp.Diagnostics.AddError("Listing ticket forms failed", fieldPlanHint(err, fieldFormPlanHint))
		return
	}
	current := make([]int64, len(forms))
	for i, f := range forms {
		current[i] = f.ID
	}
	state.ID = types.StringValue(fieldFormOrderID)
	if !known(state.TicketFormIDs) {
		// An import starts from the account's whole order.
		state.TicketFormIDs = fieldIDList(current)
	} else {
		n := len(state.TicketFormIDs.Elements())
		if n > len(current) {
			n = len(current)
		}
		if first := fieldIDList(current[:n]); !first.Equal(state.TicketFormIDs) {
			state.TicketFormIDs = first
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ticketFormOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan ticketFormOrderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if summary, detail := fieldFormOrderApply(ctx, r.client, plan.TicketFormIDs); summary != "" {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	plan.ID = types.StringValue(fieldFormOrderID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only removes the resource from state; the order stays as it is.
func (r *ticketFormOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *ticketFormOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) != fieldFormOrderID {
		resp.Diagnostics.AddError("Importing zendesk_ticket_form_order failed",
			fmt.Sprintf("The import ID must be %q.", fieldFormOrderID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), fieldFormOrderID)...)
}

// fieldFormOrderApply puts the listed forms first, then every other form in
// its current relative order. It returns an error summary and detail, or
// two empty strings.
func fieldFormOrderApply(ctx context.Context, c *zendesk.Client, ids types.List) (string, string) {
	forms, err := zendesk.ListTicketFormsInOrder(ctx, c)
	if err != nil {
		return "Listing ticket forms failed", fieldPlanHint(err, fieldFormPlanHint)
	}
	exists := make(map[int64]bool, len(forms))
	for _, f := range forms {
		exists[f.ID] = true
	}
	var listed []int64
	var missing []string
	inList := map[int64]bool{}
	for _, el := range ids.Elements() {
		s, ok := el.(types.String)
		if !ok || !known(s) {
			continue
		}
		n, err := zendesk.ParseID(s.ValueString())
		if err != nil || !exists[n] {
			missing = append(missing, s.ValueString())
			continue
		}
		listed = append(listed, n)
		inList[n] = true
	}
	if len(missing) > 0 {
		return "Unknown ticket forms in ticket_form_ids",
			fmt.Sprintf("No ticket form has the ID %s. Remove it from ticket_form_ids.", strings.Join(missing, ", "))
	}
	order := append([]int64(nil), listed...)
	for _, f := range forms {
		if !inList[f.ID] {
			order = append(order, f.ID)
		}
	}
	if err := zendesk.ReorderTicketForms(ctx, c, order); err != nil {
		return "Reordering ticket forms failed", explain(err)
	}
	return "", ""
}
