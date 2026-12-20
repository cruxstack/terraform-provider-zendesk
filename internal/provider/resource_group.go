// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"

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
	_ resource.ResourceWithConfigure   = &groupResource{}
	_ resource.ResourceWithImportState = &groupResource{}
	_ resource.ResourceWithModifyPlan  = &groupResource{}
)

// NewGroupResource returns the zendesk_group resource.
func NewGroupResource() resource.Resource { return &groupResource{} }

type groupResource struct {
	client *zendesk.Client
}

type groupModel struct {
	ID          types.String   `tfsdk:"id"`
	Name        types.String   `tfsdk:"name"`
	Description types.String   `tfsdk:"description"`
	IsPublic    types.Bool     `tfsdk:"is_public"`
	Default     types.Bool     `tfsdk:"default"`
	Timeouts    timeouts.Value `tfsdk:"timeouts"`
}

func (m *groupModel) fromAPI(g *zendesk.Group) {
	m.ID = types.StringValue(zendesk.ID(g.ID))
	m.Name = types.StringValue(g.Name)
	m.Description = types.StringValue(g.Description)
	m.IsPublic = types.BoolValue(g.IsPublic)
	m.Default = types.BoolValue(g.Default)
}

func (m *groupModel) body() map[string]any {
	body := map[string]any{"name": m.Name.ValueString()}
	putString(body, "description", m.Description)
	putBool(body, "is_public", m.IsPublic)
	return body
}

func (r *groupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_group"
}

func (r *groupResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An agent group. Optional attributes left out of the configuration keep the value Zendesk " +
			"has. Membership isn't managed here. Destroying the account's default group only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The group ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The group's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"is_public": schema.BoolAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "Whether the group is public. Zendesk can't make a private group public, so changing " +
					"`false` to `true` fails at plan time. Left as Zendesk has it when omitted; new groups are public.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is the account's default group.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *groupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *groupResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if known(plan.IsPublic) && plan.IsPublic.ValueBool() && known(state.IsPublic) && !state.IsPublic.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("is_public"), "Zendesk can't make a private group public",
			"The group is private. Keep is_public = false, or create a new public group.")
	}
}

func (r *groupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	name := plan.Name.ValueString()
	g, err := createObject(ctx, r.client, zendesk.Groups, plan.body(),
		func(g zendesk.Group) bool { return g.Name == name },
		func(g zendesk.Group) string { return g.CreatedAt },
		func(g zendesk.Group) string { return zendesk.ID(g.ID) })
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Creating group %q failed", name), err)
		return
	}
	plan.fromAPI(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *groupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	g, err := zendesk.Find[zendesk.Group](ctx, r.client, zendesk.Groups, state.ID.ValueString())
	if zendesk.IsNotFound(err) || (err == nil && g.Deleted) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Group %s", state.ID.ValueString()))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading group %s failed", state.ID.ValueString()), err)
		return
	}
	state.fromAPI(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *groupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan groupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	g, err := zendesk.Update[zendesk.Group](ctx, r.client, zendesk.Groups, id, plan.body())
	if err == nil && g == nil {
		g, err = zendesk.Read[zendesk.Group](ctx, r.client, zendesk.Groups, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating group %s failed", id), err)
		return
	}
	plan.fromAPI(g)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *groupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state groupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.Default.ValueBool() {
		resp.Diagnostics.AddWarning("The default group was only removed from state",
			fmt.Sprintf("Group %s is the account's default group, which Zendesk doesn't delete.", state.ID.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.Groups, state.ID.ValueString()); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting group %s failed", state.ID.ValueString()), err)
	}
}

func (r *groupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.Groups, req.ID, "zendesk_group",
		func(g zendesk.Group) string { return g.Name },
		func(g zendesk.Group) string { return zendesk.ID(g.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_group failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
