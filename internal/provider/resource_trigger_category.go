// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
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
	_ resource.ResourceWithConfigure   = &triggerCategoryResource{}
	_ resource.ResourceWithImportState = &triggerCategoryResource{}
)

// NewTriggerCategoryResource returns the zendesk_trigger_category resource.
func NewTriggerCategoryResource() resource.Resource { return &triggerCategoryResource{} }

type triggerCategoryResource struct {
	client *zendesk.Client
}

type triggerCategoryModel struct {
	ID       types.String   `tfsdk:"id"`
	Name     types.String   `tfsdk:"name"`
	Timeouts timeouts.Value `tfsdk:"timeouts"`
}

func (m *triggerCategoryModel) fromAPI(t *zendesk.TriggerCategory) {
	m.ID = types.StringValue(t.ID)
	m.Name = types.StringValue(t.Name)
}

func (r *triggerCategoryResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_trigger_category"
}

func (r *triggerCategoryResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A ticket trigger category, which groups triggers. Trigger categories must be turned on " +
			"for the account. The category's position isn't managed. Zendesk refuses to delete a category that still " +
			"has active triggers: move, deactivate or delete them first (triggers that reference the category are " +
			"destroyed first).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The category ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The category's name.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *triggerCategoryResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// ruleCategoryHint explains the trigger category errors Zendesk documents.
func ruleCategoryHint(err error) string {
	switch ruleErrorCode(err) {
	case "TriggerCategoriesNotEnabled":
		return "Trigger categories aren't turned on for the account. An admin can turn them on in Admin Center, on " +
			"the ticket triggers page."
	case "ProductLimitExceeded":
		return "The account has reached its limit of trigger categories. Delete unused categories first."
	case "TriggerCategoryNotEmpty":
		return "Zendesk doesn't delete a category that still has active triggers. Move those triggers to another " +
			"category, deactivate them or delete them, then destroy the category again."
	}
	return ""
}

// ruleCreateCategory creates a category. Zendesk updates categories with
// PATCH, so an ambiguous create is resolved here rather than by
// createObject: a single category with the name, created since the attempt
// began, is adopted as is (the name is its only managed attribute).
func ruleCreateCategory(ctx context.Context, c *zendesk.Client, name string) (*zendesk.TriggerCategory, error) {
	started := time.Now().Add(-adoptWindow)
	body := map[string]any{"name": name}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		t, err := zendesk.Create[zendesk.TriggerCategory](ctx, c, zendesk.TriggerCategories, body)
		if err == nil {
			return t, nil
		}
		lastErr = err
		if !zendesk.IsAmbiguous(err) {
			return nil, err
		}
		c.Invalidate(zendesk.TriggerCategories.Kind)
		items, lerr := zendesk.List[zendesk.TriggerCategory](ctx, c, zendesk.TriggerCategories)
		if lerr != nil {
			return nil, errors.Join(err, fmt.Errorf("looking for the category the failed create may have made: %w", lerr))
		}
		var found []zendesk.TriggerCategory
		for _, it := range items {
			if it.Name != name {
				continue
			}
			if ts, terr := time.Parse(time.RFC3339, it.CreatedAt); terr == nil && ts.Before(started) {
				continue
			}
			found = append(found, it)
		}
		switch {
		case len(found) == 1:
			return &found[0], nil
		case len(found) > 1:
			ids := make([]string, len(found))
			for i, f := range found {
				ids[i] = f.ID
			}
			sort.Strings(ids)
			return nil, errors.Join(err, fmt.Errorf("the create may have succeeded, and %d categories named %q were "+
				"created since (IDs %s). Delete the extra ones, then import the one to keep", len(found), name,
				strings.Join(ids, ", ")))
		}
	}
	return nil, lastErr
}

func (r *triggerCategoryResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerCategoryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	name := plan.Name.ValueString()
	t, err := ruleCreateCategory(ctx, r.client, name)
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Creating trigger category %q failed", name), err, ruleCategoryHint(err))
		return
	}
	plan.fromAPI(t)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *triggerCategoryResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state triggerCategoryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	t, err := zendesk.Find[zendesk.TriggerCategory](ctx, r.client, zendesk.TriggerCategories, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Trigger category %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Reading trigger category %s failed", id), err, ruleCategoryHint(err))
		return
	}
	state.fromAPI(t)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *triggerCategoryResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan triggerCategoryModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := plan.ID.ValueString()
	t, err := zendesk.PatchTriggerCategory(ctx, r.client, id, map[string]any{"name": plan.Name.ValueString()})
	if err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Updating trigger category %s failed", id), err, ruleCategoryHint(err))
		return
	}
	plan.fromAPI(t)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *triggerCategoryResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state triggerCategoryModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	id := state.ID.ValueString()
	if err := zendesk.Delete(ctx, r.client, zendesk.TriggerCategories, id); err != nil {
		ruleAddAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting trigger category %q failed", state.Name.ValueString()),
			err, ruleCategoryHint(err))
	}
}

func (r *triggerCategoryResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := ruleResolveStringID(ctx, r.client, zendesk.TriggerCategories, req.ID, "zendesk_trigger_category",
		func(t zendesk.TriggerCategory) string { return t.Name },
		func(t zendesk.TriggerCategory) string { return t.ID })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_trigger_category failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
