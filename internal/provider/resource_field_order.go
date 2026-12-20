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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure   = &contentFieldOrderResource{}
	_ resource.ResourceWithImportState = &contentFieldOrderResource{}
)

// contentFieldOrderSpec describes one field order resource.
type contentFieldOrderSpec struct {
	// name is the singleton ID and type name suffix, such as
	// "ticket_field_order".
	name string
	// attr lists the IDs, such as "ticket_field_ids".
	attr string
	// what names one field in messages, such as "ticket field".
	what    string
	reorder zendesk.FieldReorder
	// about describes where the order shows.
	about string
}

var (
	contentTicketFieldOrder = contentFieldOrderSpec{
		name: "ticket_field_order", attr: "ticket_field_ids", what: "ticket field", reorder: zendesk.TicketFieldReorder,
		about: "The order of ticket fields, system fields included, which Zendesk uses wherever fields are listed. " +
			"On accounts with several ticket forms, each form sets the order of its own fields on the ticket page.",
	}
	contentUserFieldOrder = contentFieldOrderSpec{
		name: "user_field_order", attr: "user_field_ids", what: "user field", reorder: zendesk.UserFieldReorder,
		about: "The order of custom user fields on user profiles.",
	}
	contentOrganizationFieldOrder = contentFieldOrderSpec{
		name: "organization_field_order", attr: "organization_field_ids", what: "organization field",
		reorder: zendesk.OrganizationFieldReorder,
		about:   "The order of custom organization fields on organization pages.",
	}
)

// NewTicketFieldOrderResource returns the zendesk_ticket_field_order
// resource.
func NewTicketFieldOrderResource() resource.Resource {
	return &contentFieldOrderResource{spec: contentTicketFieldOrder}
}

// NewUserFieldOrderResource returns the zendesk_user_field_order resource.
func NewUserFieldOrderResource() resource.Resource {
	return &contentFieldOrderResource{spec: contentUserFieldOrder}
}

// NewOrganizationFieldOrderResource returns the
// zendesk_organization_field_order resource.
func NewOrganizationFieldOrderResource() resource.Resource {
	return &contentFieldOrderResource{spec: contentOrganizationFieldOrder}
}

type contentFieldOrderResource struct {
	client *zendesk.Client
	spec   contentFieldOrderSpec
}

func (r *contentFieldOrderResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.name
}

func (r *contentFieldOrderResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: r.spec.about + " A singleton: declare it once per account. The listed fields come " +
			"first, in the listed order; every other field follows in its current relative order. A plan shows " +
			"drift when the listed fields aren't first in that order. Destroying it only removes it from state and " +
			"leaves the order as it is. Reordering needs an admin.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: fmt.Sprintf("Always `%s`.", r.spec.name),
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			r.spec.attr: schema.ListAttribute{
				Required:    true,
				ElementType: types.StringType,
				MarkdownDescription: fmt.Sprintf("The IDs of the %ss to put first, in order. Fields left out keep "+
					"their relative order after these. Every ID must be an existing %s, listed once.", r.spec.what, r.spec.what),
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.RegexMatches(numericRE, "must be a numeric field ID")),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *contentFieldOrderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

// contentFieldIDs lists field IDs as a list value.
func contentFieldIDs(ids []int64) types.List {
	vals := make([]string, len(ids))
	for i, id := range ids {
		vals[i] = zendesk.ID(id)
	}
	l, _ := types.ListValueFrom(context.Background(), types.StringType, vals)
	return l
}

// get reads the ID list and timeouts from a plan or state.
func (r *contentFieldOrderResource) get(ctx context.Context, src interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}, diags *diag.Diagnostics) (types.List, timeouts.Value) {
	var ids types.List
	var to timeouts.Value
	diags.Append(src.GetAttribute(ctx, path.Root(r.spec.attr), &ids)...)
	diags.Append(src.GetAttribute(ctx, path.Root("timeouts"), &to)...)
	return ids, to
}

func (r *contentFieldOrderResource) set(ctx context.Context, st *tfsdk.State, ids types.List, diags *diag.Diagnostics) {
	diags.Append(st.SetAttribute(ctx, path.Root("id"), r.spec.name)...)
	diags.Append(st.SetAttribute(ctx, path.Root(r.spec.attr), ids)...)
}

// apply puts the listed fields first, then every other field in its
// current relative order. The whole order is always sent, so it doesn't
// depend on how Zendesk places fields left out of the request.
func (r *contentFieldOrderResource) apply(ctx context.Context, ids types.List, diags *diag.Diagnostics) {
	plural := r.spec.what + "s"
	fields, err := zendesk.ListFieldPositions(ctx, r.client, r.spec.reorder)
	if err != nil {
		addAPIError(diags, "Listing "+plural+" failed", err)
		return
	}
	exists := make(map[int64]bool, len(fields))
	current := make([]int64, len(fields))
	for i, f := range fields {
		exists[f.ID] = true
		current[i] = f.ID
	}
	var listed []int64
	var missing []string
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
	}
	if len(missing) > 0 {
		diags.AddAttributeError(path.Root(r.spec.attr), fmt.Sprintf("Unknown %ss in %s", r.spec.what, r.spec.attr),
			fmt.Sprintf("No %s has the ID %s. Remove it from %s.", r.spec.what, strings.Join(missing, ", "), r.spec.attr))
		return
	}
	if contentHasPrefix(current, listed) {
		return
	}
	if err := zendesk.ReorderFields(ctx, r.client, r.spec.reorder, contentNewOrder(current, listed)); err != nil {
		addAPIError(diags, "Reordering "+plural+" failed", err)
		return
	}
	after, err := zendesk.ListFieldPositions(ctx, r.client, r.spec.reorder)
	if err != nil {
		addAPIError(diags, "Checking the order of "+plural+" failed", err)
		return
	}
	got := make([]int64, len(after))
	for i, f := range after {
		got[i] = f.ID
	}
	if !contentHasPrefix(got, listed) {
		diags.AddError("Reordering "+plural+" failed", fmt.Sprintf("Zendesk accepted the new order, but the %s are "+
			"now in this order: %s. Run apply again; if the order still doesn't hold, report it as a provider issue.",
			plural, contentJoinIDs(got)))
	}
}

func (r *contentFieldOrderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	ids, to := r.get(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, to.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	r.apply(ctx, ids, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.State.Raw = req.Plan.Raw
	r.set(ctx, &resp.State, ids, &resp.Diagnostics)
}

func (r *contentFieldOrderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	ids, to := r.get(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, to.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	fields, err := zendesk.ListFieldPositions(ctx, r.client, r.spec.reorder)
	if err != nil {
		addAPIError(&resp.Diagnostics, "Listing "+r.spec.what+"s failed", err)
		return
	}
	current := make([]int64, len(fields))
	for i, f := range fields {
		current[i] = f.ID
	}
	if !known(ids) {
		// An import starts from the account's whole order.
		ids = contentFieldIDs(current)
	} else if first := contentFieldIDs(current[:min(len(ids.Elements()), len(current))]); !first.Equal(ids) {
		ids = first
	}
	r.set(ctx, &resp.State, ids, &resp.Diagnostics)
}

func (r *contentFieldOrderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	ids, to := r.get(ctx, req.Plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, to.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	r.apply(ctx, ids, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.State.Raw = req.Plan.Raw
	r.set(ctx, &resp.State, ids, &resp.Diagnostics)
}

// Delete only removes the resource from state; the order stays as it is.
func (r *contentFieldOrderResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *contentFieldOrderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) != r.spec.name {
		resp.Diagnostics.AddError("Importing zendesk_"+r.spec.name+" failed",
			fmt.Sprintf("The import ID must be %q.", r.spec.name))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), r.spec.name)...)
}
