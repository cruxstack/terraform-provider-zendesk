// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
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
	_ resource.ResourceWithConfigure   = &customStatusResource{}
	_ resource.ResourceWithImportState = &customStatusResource{}
	_ resource.ResourceWithModifyPlan  = &customStatusResource{}
)

var acctStatusCategories = []string{"new", "open", "pending", "hold", "solved"}

const acctCustomStatusHint = "Custom ticket statuses must be activated in the account's ticket settings, and managing " +
	"them needs an admin."

// NewCustomStatusResource returns the zendesk_custom_status resource.
func NewCustomStatusResource() resource.Resource { return &customStatusResource{} }

type customStatusResource struct {
	client *zendesk.Client
}

type customStatusModel struct {
	ID                 types.String   `tfsdk:"id"`
	StatusCategory     types.String   `tfsdk:"status_category"`
	AgentLabel         types.String   `tfsdk:"agent_label"`
	EndUserLabel       types.String   `tfsdk:"end_user_label"`
	Description        types.String   `tfsdk:"description"`
	EndUserDescription types.String   `tfsdk:"end_user_description"`
	Active             types.Bool     `tfsdk:"active"`
	Default            types.Bool     `tfsdk:"default"`
	Timeouts           timeouts.Value `tfsdk:"timeouts"`
}

func (m *customStatusModel) fromAPI(s *zendesk.CustomStatus) {
	m.ID = types.StringValue(zendesk.ID(s.ID))
	m.StatusCategory = types.StringValue(s.StatusCategory)
	m.AgentLabel = types.StringValue(acctRawOr(s.RawAgentLabel, s.AgentLabel))
	m.EndUserLabel = types.StringValue(acctRawOr(s.RawEndUserLabel, s.EndUserLabel))
	m.Description = types.StringValue(acctRawOr(s.RawDescription, s.Description))
	m.EndUserDescription = types.StringValue(acctRawOr(s.RawEndUserDescription, s.EndUserDescription))
	m.Active = types.BoolValue(s.Active)
	m.Default = types.BoolValue(s.Default)
}

func (m *customStatusModel) body(create bool) map[string]any {
	body := map[string]any{"agent_label": m.AgentLabel.ValueString()}
	if create {
		body["status_category"] = m.StatusCategory.ValueString()
		// Zendesk requires end_user_label on create.
		body["end_user_label"] = m.AgentLabel.ValueString()
	}
	putString(body, "end_user_label", m.EndUserLabel)
	putString(body, "description", m.Description)
	putString(body, "end_user_description", m.EndUserDescription)
	putBool(body, "active", m.Active)
	return body
}

// acctStatusLabel is the label a configuration would hold for s.
func acctStatusLabel(s zendesk.CustomStatus) string { return acctRawOr(s.RawAgentLabel, s.AgentLabel) }

func (r *customStatusResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_custom_status"
}

func (r *customStatusResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A custom ticket status. Custom ticket statuses must be activated in the account. Optional " +
			"attributes left out of the configuration keep the value Zendesk has.\n\n" +
			"Destroying a custom status deactivates it (`active = false`) rather than deleting it, because Zendesk " +
			"refuses to delete a status that open tickets still use, and deletion loses it from ticket history. A " +
			"category's default status is always active, so destroying it only removes it from state. Creating a " +
			"status whose label and category match an inactive status reactivates that status instead of adding a " +
			"duplicate.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The custom status ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status_category": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The system status the custom status belongs to: `new`, `open`, `pending`, `hold` " +
					"or `solved`. Zendesk can't change it, so changing it replaces the status. The `hold` category needs " +
					"the On-hold status turned on.",
				Validators:    []validator.String{stringvalidator.OneOf(acctStatusCategories...)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"agent_label": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The label agents see, up to 48 characters, or a dynamic content placeholder such as " +
					"`{{dc.awaiting_vendor}}`. Labels identify statuses on import, so keep them unique.",
				Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"end_user_label": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The label end users see, up to 48 characters, or a dynamic content placeholder. " +
					"Left as Zendesk has it when omitted.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "When agents should use the status. Left as Zendesk has it when omitted; set `\"\"` " +
					"to clear it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"end_user_description": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The description end users see. Left as Zendesk has it when omitted; set `\"\"` to " +
					"clear it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether agents can use the status. Left as Zendesk has it when omitted; new " +
					"statuses are active. A category's default status can't be deactivated.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed: true,
				MarkdownDescription: "Whether this is its category's default status. The default is changed in Zendesk, " +
					"not here.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *customStatusResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *customStatusResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state customStatusModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(plan.StatusCategory) && !plan.StatusCategory.Equal(state.StatusCategory) && plan.AgentLabel.Equal(state.AgentLabel) {
		resp.Diagnostics.AddAttributeWarning(path.Root("status_category"), "The old status keeps its label",
			fmt.Sprintf("A new category replaces custom status %s, which Zendesk only deactivates and which keeps the "+
				"label %q. If Zendesk refuses the label for the new status, change agent_label too.",
				state.ID.ValueString(), state.AgentLabel.ValueString()))
	}
	if state.Default.ValueBool() && known(plan.Active) && !plan.Active.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("active"), "Zendesk can't deactivate a default status",
			fmt.Sprintf("Custom status %s is the default for the %q category, which is always active. Make another "+
				"status the category's default in Zendesk first, or keep active = true.",
				state.ID.ValueString(), state.StatusCategory.ValueString()))
	}
}

func (r *customStatusResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan customStatusModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	label, category := plan.AgentLabel.ValueString(), plan.StatusCategory.ValueString()
	summary := fmt.Sprintf("Creating custom status %q failed", label)

	statuses, err := zendesk.List[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses)
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, summary, err, acctCustomStatusHint)
		return
	}
	var activeIDs, inactiveIDs []string
	for _, s := range statuses {
		if acctStatusLabel(s) != label || s.StatusCategory != category {
			continue
		}
		if s.Active || s.Default {
			activeIDs = append(activeIDs, zendesk.ID(s.ID))
		} else {
			inactiveIDs = append(inactiveIDs, zendesk.ID(s.ID))
		}
	}
	sort.Strings(activeIDs)
	sort.Strings(inactiveIDs)
	if len(activeIDs) > 0 {
		resp.Diagnostics.AddError(summary, fmt.Sprintf("An active custom status labeled %q already exists in the %q "+
			"category (ID %s).\n\n%s", label, category, strings.Join(activeIDs, ", "), importHint("zendesk_custom_status", activeIDs[0])))
		return
	}

	var s *zendesk.CustomStatus
	if len(inactiveIDs) == 1 {
		// A destroyed status is only deactivated: bring it back.
		body := plan.body(false)
		if !known(plan.Active) {
			body["active"] = true
		}
		s, err = zendesk.Update[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, inactiveIDs[0], body)
		if err == nil && s == nil {
			s, err = zendesk.Read[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, inactiveIDs[0])
		}
		if err == nil {
			resp.Diagnostics.AddWarning("Reactivated an existing custom status",
				fmt.Sprintf("Custom status %s, labeled %q in the %q category, was inactive. It was reactivated and is "+
					"now managed here, instead of creating a duplicate.", inactiveIDs[0], label, category))
		}
	} else {
		s, err = createObject(ctx, r.client, zendesk.CustomStatuses, plan.body(true),
			func(s zendesk.CustomStatus) bool { return acctStatusLabel(s) == label && s.StatusCategory == category },
			func(s zendesk.CustomStatus) string { return s.CreatedAt },
			func(s zendesk.CustomStatus) string { return zendesk.ID(s.ID) })
		if err != nil && len(inactiveIDs) > 1 {
			resp.Diagnostics.AddError(summary, fmt.Sprintf("Inactive custom statuses %s have the same label and "+
				"category. Import the one to keep.\n\n%s", strings.Join(inactiveIDs, ", "), explain(err)))
			return
		}
	}
	if err != nil {
		if zendesk.KindOf(err) == zendesk.KindInvalid {
			var same []string
			for _, o := range statuses {
				if strings.EqualFold(acctStatusLabel(o), label) {
					same = append(same, fmt.Sprintf("%d (%s, active %t)", o.ID, o.StatusCategory, o.Active))
				}
			}
			if len(same) > 0 {
				resp.Diagnostics.AddError(summary, fmt.Sprintf("Custom statuses %s already use the label %q, and "+
					"Zendesk may require unique labels. Change agent_label, or import the existing status.\n\n%s",
					strings.Join(same, ", "), label, explain(err)))
				return
			}
		}
		acctAddAPIError(&resp.Diagnostics, summary, err, acctCustomStatusHint)
		return
	}
	plan.fromAPI(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *customStatusResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state customStatusModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	s, err := zendesk.Find[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, state.ID.ValueString())
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Custom status %s", state.ID.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading custom status %s failed", state.ID.ValueString()), err)
		return
	}
	state.fromAPI(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *customStatusResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan customStatusModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	s, err := zendesk.Update[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, id, plan.body(false))
	if err == nil && s == nil {
		s, err = zendesk.Read[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating custom status %s failed", id), err)
		return
	}
	plan.fromAPI(s)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *customStatusResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state customStatusModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if state.Default.ValueBool() {
		resp.Diagnostics.AddWarning("The default status was only removed from state", fmt.Sprintf("Custom status %s "+
			"is the default for the %q category, which Zendesk keeps active.", id, state.StatusCategory.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	_, err := zendesk.Update[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, id, map[string]any{"active": false})
	if err == nil || zendesk.IsNotFound(err) {
		return
	}
	// It may have become its category's default since the last refresh.
	if s, rerr := zendesk.Read[zendesk.CustomStatus](ctx, r.client, zendesk.CustomStatuses, id); rerr == nil && s.Default {
		resp.Diagnostics.AddWarning("The default status was only removed from state", fmt.Sprintf("Custom status %s "+
			"is now the default for the %q category, which Zendesk keeps active.", id, s.StatusCategory))
		return
	}
	addAPIError(&resp.Diagnostics, fmt.Sprintf("Deactivating custom status %s failed", id), err)
}

func (r *customStatusResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	// A placeholder matches the label as configured; text matches the label
	// agents see.
	nameOf := func(s zendesk.CustomStatus) string { return s.AgentLabel }
	if strings.Contains(req.ID, "{{") {
		nameOf = acctStatusLabel
	}
	id, err := resolveImportID(ctx, r.client, zendesk.CustomStatuses, req.ID, "zendesk_custom_status", nameOf,
		func(s zendesk.CustomStatus) string { return zendesk.ID(s.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_custom_status failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
