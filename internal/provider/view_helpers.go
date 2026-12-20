// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

// viewRequiredFields are the fields of which a view's all conditions must
// test at least one.
// custom_status_id is accepted too, for accounts with custom statuses.
var viewRequiredFields = []string{"status", "type", "group_id", "assignee_id", "requester_id", "custom_status_id"}

// viewTimeFields are time-based conditions, which views allow only in all.
var viewTimeFields = map[string]bool{
	"NEW": true, "OPEN": true, "PENDING": true, "HOLD": true, "SOLVED": true, "CLOSED": true, "assigned_at": true,
	"updated_at": true, "requester_updated_at": true, "assignee_updated_at": true, "due_date": true,
	"until_due_date": true, "description_includes_word": true,
}

// viewColumnAliases are column names Zendesk may return for one another.
var viewColumnAliases = map[string]string{"description": "subject", "subject": "description"}

var viewExecutionAttrTypes = map[string]attr.Type{
	"columns":     types.ListType{ElemType: types.StringType},
	"group_by":    types.StringType,
	"group_order": types.StringType,
	"sort_by":     types.StringType,
	"sort_order":  types.StringType,
}

var viewRestrictionAttrTypes = map[string]attr.Type{
	"type": types.StringType,
	"ids":  types.SetType{ElemType: types.StringType},
}

type viewExecutionModel struct {
	Columns    types.List   `tfsdk:"columns"`
	GroupBy    types.String `tfsdk:"group_by"`
	GroupOrder types.String `tfsdk:"group_order"`
	SortBy     types.String `tfsdk:"sort_by"`
	SortOrder  types.String `tfsdk:"sort_order"`
}

type viewRestrictionModel struct {
	Type types.String `tfsdk:"type"`
	IDs  types.Set    `tfsdk:"ids"`
}

// viewConditionList is a list of conditions in the rule helpers' canonical
// form.
func viewConditionList(desc string, required bool, validators ...validator.List) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Required:            required,
		Optional:            !required,
		MarkdownDescription: desc,
		NestedObject:        ruleConditionObjectSchema(),
		Validators:          validators,
	}
}

// viewSameColumn reports whether two column names mean the same column.
func viewSameColumn(a, b string) bool {
	alias, ok := viewColumnAliases[a]
	return a == b || (ok && alias == b)
}

// viewKeepColumn returns the prior form of a column name when Zendesk
// returned an equivalent one.
func viewKeepColumn(api string, prior types.String) types.String {
	if known(prior) && viewSameColumn(prior.ValueString(), api) {
		return prior
	}
	return types.StringValue(api)
}

// viewExecutionFromAPI maps an execution to an object. prior (nil on
// import) keeps the configured form of equivalent column names.
func viewExecutionFromAPI(e zendesk.ViewExecution, prior *viewExecutionModel) types.Object {
	var p viewExecutionModel
	if prior != nil {
		p = *prior
	}
	var priorCols []types.String
	if known(p.Columns) {
		for _, el := range p.Columns.Elements() {
			s, _ := el.(types.String)
			priorCols = append(priorCols, s)
		}
	}
	cols := make([]attr.Value, len(e.Columns))
	for i, c := range e.Columns {
		pc := types.StringNull()
		if len(priorCols) == len(e.Columns) {
			pc = priorCols[i]
		}
		cols[i] = viewKeepColumn(c.ID, pc)
	}
	return types.ObjectValueMust(viewExecutionAttrTypes, map[string]attr.Value{
		"columns":     types.ListValueMust(types.StringType, cols),
		"group_by":    viewKeepColumn(e.GroupBy, p.GroupBy),
		"group_order": types.StringValue(e.GroupOrder),
		"sort_by":     viewKeepColumn(e.SortBy, p.SortBy),
		"sort_order":  types.StringValue(e.SortOrder),
	})
}

// viewRestrictionFromAPI maps a restriction to an object, null when every
// agent can use the view.
func viewRestrictionFromAPI(r *zendesk.ViewRestriction) types.Object {
	if r == nil || r.Type == "" {
		return types.ObjectNull(viewRestrictionAttrTypes)
	}
	ids := make([]attr.Value, len(r.IDs))
	for i, id := range r.IDs {
		ids[i] = types.StringValue(id)
	}
	return types.ObjectValueMust(viewRestrictionAttrTypes, map[string]attr.Value{
		"type": types.StringValue(r.Type),
		"ids":  types.SetValueMust(types.StringType, ids),
	})
}

// viewObjectAs decodes a known object into dst and reports whether it did.
func viewObjectAs(ctx context.Context, o types.Object, dst any, diags *diag.Diagnostics) bool {
	if !known(o) {
		return false
	}
	diags.Append(o.As(ctx, dst, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: false})...)
	return !diags.HasError()
}

// viewMergeKnown returns api with every value known in plan put back, so
// that an apply never contradicts the plan; a value Zendesk changed shows
// up as drift on the next plan.
func viewMergeKnown(plan, api types.Object) types.Object {
	if !known(plan) || !known(api) {
		if known(plan) {
			return plan
		}
		return api
	}
	pa, aa := plan.Attributes(), api.Attributes()
	out := make(map[string]attr.Value, len(aa))
	for k, v := range aa {
		if pv, ok := pa[k]; ok && !pv.IsUnknown() && !viewHasUnknown(pv) {
			out[k] = pv
		} else {
			out[k] = v
		}
	}
	return types.ObjectValueMust(api.AttributeTypes(context.Background()), out)
}

func viewHasUnknown(v attr.Value) bool {
	switch t := v.(type) {
	case types.List:
		for _, el := range t.Elements() {
			if el.IsUnknown() {
				return true
			}
		}
	case types.Set:
		for _, el := range t.Elements() {
			if el.IsUnknown() {
				return true
			}
		}
	}
	return false
}

// viewStringsOf returns the known strings of a list or set.
func viewStringsOf(elems []attr.Value) []string {
	out := make([]string, 0, len(elems))
	for _, el := range elems {
		if s, ok := el.(types.String); ok && known(s) {
			out = append(out, s.ValueString())
		}
	}
	return out
}

// viewAllValidator checks that a view's all conditions test one of the
// fields Zendesk requires. It waits until every field is known.
type viewAllValidator struct{}

func (viewAllValidator) Description(context.Context) string {
	return "at least one condition tests " + strings.Join(viewRequiredFields, ", ")
}

func (v viewAllValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (viewAllValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !known(req.ConfigValue) {
		return
	}
	for _, el := range req.ConfigValue.Elements() {
		o, ok := el.(types.Object)
		if !ok || !known(o) {
			return
		}
		f := ruleAttrString(o.Attributes(), "field")
		if f.IsUnknown() {
			return
		}
		for _, r := range viewRequiredFields {
			if f.ValueString() == r {
				return
			}
		}
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Missing a required view condition",
		"Zendesk requires at least one all condition that tests status, type, group_id, assignee_id or "+
			"requester_id (custom_status_id counts too), such as { field = \"status\", operator = \"less_than\", value = \"solved\" }.")
}

// viewAnyValidator rejects time-based conditions in any, which Zendesk
// allows only in all.
type viewAnyValidator struct{}

func (viewAnyValidator) Description(context.Context) string {
	return "no time-based conditions"
}

func (v viewAnyValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (viewAnyValidator) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if !known(req.ConfigValue) {
		return
	}
	for i, el := range req.ConfigValue.Elements() {
		o, ok := el.(types.Object)
		if !ok || !known(o) {
			continue
		}
		if f := ruleAttrString(o.Attributes(), "field"); known(f) && viewTimeFields[f.ValueString()] {
			resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(i).AtName("field"), "Time-based condition in any",
				fmt.Sprintf("Zendesk allows time-based conditions such as %s only in all. Move it to all.", f.ValueString()))
		}
	}
}

// viewExecutionValidator checks that an order is only set with a column to
// group or sort by.
type viewExecutionValidator struct{}

func (viewExecutionValidator) Description(context.Context) string {
	return "group_order and sort_order need group_by and sort_by"
}

func (v viewExecutionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (viewExecutionValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	attrs := req.ConfigValue.Attributes()
	for _, kind := range []string{"group", "sort"} {
		by, order := ruleAttrString(attrs, kind+"_by"), ruleAttrString(attrs, kind+"_order")
		if known(by) && by.ValueString() == "" && known(order) {
			resp.Diagnostics.AddAttributeError(req.Path.AtName(kind+"_order"), "Unexpected "+kind+"_order",
				fmt.Sprintf("%[1]s_by is \"\", so the view isn't %[1]sed and %[1]s_order has no effect. Remove "+
					"%[1]s_order, or set %[1]s_by.", kind))
		}
	}
}

// viewRestrictionValidator checks that a user restriction names one user.
type viewRestrictionValidator struct{}

func (viewRestrictionValidator) Description(context.Context) string {
	return "a User restriction has exactly one ID"
}

func (v viewRestrictionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (viewRestrictionValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	attrs := req.ConfigValue.Attributes()
	t := ruleAttrString(attrs, "type")
	ids, ok := attrs["ids"].(types.Set)
	if !known(t) || t.ValueString() != "User" || !ok || !known(ids) {
		return
	}
	if n := len(ids.Elements()); n != 1 {
		resp.Diagnostics.AddAttributeError(req.Path.AtName("ids"), "A User restriction has one user",
			fmt.Sprintf("A view restricted to a user names exactly one user, got %d IDs. Use type = \"Group\" to "+
				"share it with groups.", n))
	}
}

// viewOrderPositions returns the positions sorted objects hold, made
// strictly increasing.
func viewOrderPositions(held []int64) []int64 {
	out := make([]int64, len(held))
	for i, p := range held {
		if i > 0 && p <= out[i-1] {
			p = out[i-1] + 1
		}
		out[i] = p
	}
	return out
}

// viewHasPrefix reports whether ids starts with prefix.
func viewHasPrefix(ids, prefix []string) bool {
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

// viewSortByPosition sorts by position, then ID.
func viewSortByPosition[T any](items []T, pos func(T) int64, id func(T) int64) {
	sort.SliceStable(items, func(i, j int) bool {
		if pos(items[i]) != pos(items[j]) {
			return pos(items[i]) < pos(items[j])
		}
		return id(items[i]) < id(items[j])
	})
}

// viewSLAHint explains the errors Zendesk returns when SLA policies aren't
// on the account's plan.
func viewSLAHint(err error) string {
	switch zendesk.StatusOf(err) {
	case 403, 404:
		return "SLA policies need the Support Professional or Suite Growth plan or above, and an admin. Zendesk " +
			"returns 403 or 404 for them on other plans and to other users."
	}
	return ""
}

// viewFindSLAPolicy reads an SLA policy. A list that fails tells a
// plan-gated feature apart from a deleted policy, which a direct read then
// confirms.
func viewFindSLAPolicy(ctx context.Context, c *zendesk.Client, id string) (*zendesk.SLAPolicy, error) {
	items, err := zendesk.List[zendesk.SLAPolicy](ctx, c, zendesk.SLAPolicies)
	if err != nil {
		return nil, &viewListError{err}
	}
	for i := range items {
		if zendesk.ID(items[i].ID) == id {
			return &items[i], nil
		}
	}
	return zendesk.Read[zendesk.SLAPolicy](ctx, c, zendesk.SLAPolicies, id)
}

// viewListError marks a failed list, so its 404 isn't read as a deleted
// object.
type viewListError struct{ err error }

func (e *viewListError) Error() string { return e.err.Error() }

// viewAPIError returns the client error of a failed list.
func viewAPIError(err error) error {
	if le, ok := err.(*viewListError); ok {
		return le.err
	}
	return err
}
