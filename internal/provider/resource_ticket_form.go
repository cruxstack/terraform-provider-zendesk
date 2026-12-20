// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ resource.ResourceWithConfigure      = &ticketFormResource{}
	_ resource.ResourceWithImportState    = &ticketFormResource{}
	_ resource.ResourceWithModifyPlan     = &ticketFormResource{}
	_ resource.ResourceWithValidateConfig = &ticketFormResource{}
)

const fieldFormPlanHint = "Ticket forms need the Suite Growth plan or above, or Support Enterprise."

var fieldFormStatusTypes = []string{"ALL_STATUSES", "SOME_STATUSES", "NO_STATUSES"}

var fieldFormStatusesAttrTypes = map[string]attr.Type{
	"type":     types.StringType,
	"statuses": types.SetType{ElemType: types.StringType},
}

func fieldFormChildAttrTypes(agent bool) map[string]attr.Type {
	m := map[string]attr.Type{
		"id":          types.StringType,
		"is_required": types.BoolType,
	}
	if agent {
		m["required_on_statuses"] = types.ObjectType{AttrTypes: fieldFormStatusesAttrTypes}
	}
	return m
}

func fieldFormConditionType(agent bool) types.ObjectType {
	return types.ObjectType{AttrTypes: map[string]attr.Type{
		"parent_field_id": types.StringType,
		"value":           types.StringType,
		"child_fields":    types.ListType{ElemType: types.ObjectType{AttrTypes: fieldFormChildAttrTypes(agent)}},
	}}
}

// NewTicketFormResource returns the zendesk_ticket_form resource.
func NewTicketFormResource() resource.Resource { return &ticketFormResource{} }

type ticketFormResource struct {
	client *zendesk.Client
}

type ticketFormModel struct {
	ID                 types.String   `tfsdk:"id"`
	Name               types.String   `tfsdk:"name"`
	DisplayName        types.String   `tfsdk:"display_name"`
	EndUserVisible     types.Bool     `tfsdk:"end_user_visible"`
	Active             types.Bool     `tfsdk:"active"`
	InAllBrands        types.Bool     `tfsdk:"in_all_brands"`
	RestrictedBrandIDs types.Set      `tfsdk:"restricted_brand_ids"`
	Default            types.Bool     `tfsdk:"default"`
	TicketFieldIDs     types.List     `tfsdk:"ticket_field_ids"`
	AgentConditions    types.List     `tfsdk:"agent_conditions"`
	EndUserConditions  types.List     `tfsdk:"end_user_conditions"`
	Timeouts           timeouts.Value `tfsdk:"timeouts"`
}

type fieldFormConditionModel struct {
	ParentFieldID types.String `tfsdk:"parent_field_id"`
	Value         types.String `tfsdk:"value"`
	ChildFields   types.List   `tfsdk:"child_fields"`
}

type fieldFormAgentChildModel struct {
	ID                 types.String `tfsdk:"id"`
	IsRequired         types.Bool   `tfsdk:"is_required"`
	RequiredOnStatuses types.Object `tfsdk:"required_on_statuses"`
}

type fieldFormEndUserChildModel struct {
	ID         types.String `tfsdk:"id"`
	IsRequired types.Bool   `tfsdk:"is_required"`
}

type fieldFormStatusesModel struct {
	Type     types.String `tfsdk:"type"`
	Statuses types.Set    `tfsdk:"statuses"`
}

// fieldFormInfo is what the form resource needs to know about ticket
// fields.
type fieldFormInfo struct {
	system   map[int64]bool
	checkbox map[int64]bool
}

// fieldFormFieldInfo lists ticket fields, to tell system and checkbox
// fields apart. A failed list is an error in diags.
func fieldFormFieldInfo(ctx context.Context, c *zendesk.Client, diags *diag.Diagnostics) fieldFormInfo {
	info := fieldFormInfo{system: map[int64]bool{}, checkbox: map[int64]bool{}}
	fields, err := zendesk.List[zendesk.TicketField](ctx, c, zendesk.TicketFields)
	if err != nil {
		addAPIError(diags, "Listing ticket fields failed", err)
		return info
	}
	for _, f := range fields {
		if !f.IsRemovable() {
			info.system[f.ID] = true
		}
		if f.Type == "checkbox" {
			info.checkbox[f.ID] = true
		}
	}
	return info
}

// fieldFormFieldIDs maps the form's field IDs to state. Zendesk adds system
// fields to every form; when the prior list leaves some out and matches
// what Zendesk returns once those are dropped, the prior list is kept.
func fieldFormFieldIDs(api []int64, prior types.List, system map[int64]bool) types.List {
	actual := fieldIDList(api)
	if !known(prior) {
		return actual
	}
	var priorIDs []string
	inPrior := map[string]bool{}
	for _, el := range prior.Elements() {
		s, ok := el.(types.String)
		if !ok || !known(s) {
			return actual
		}
		priorIDs = append(priorIDs, s.ValueString())
		inPrior[s.ValueString()] = true
	}
	var filtered []string
	for _, id := range api {
		s := zendesk.ID(id)
		if system[id] && !inPrior[s] {
			continue
		}
		filtered = append(filtered, s)
	}
	if len(filtered) != len(priorIDs) {
		return actual
	}
	for i := range filtered {
		if filtered[i] != priorIDs[i] {
			return actual
		}
	}
	return prior
}

// fieldFormValue renders a condition value: strings as is, booleans and
// numbers as their JSON text.
func fieldFormValue(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	return string(raw)
}

func fieldFormConditionsState(api []zendesk.TicketFormCondition, agent bool) types.List {
	childType := types.ObjectType{AttrTypes: fieldFormChildAttrTypes(agent)}
	conds := make([]attr.Value, 0, len(api))
	for _, c := range api {
		children := make([]attr.Value, 0, len(c.ChildFields))
		for _, ch := range c.ChildFields {
			m := map[string]attr.Value{
				"id":          types.StringValue(zendesk.ID(ch.ID)),
				"is_required": types.BoolValue(ch.IsRequired),
			}
			if agent {
				ros := types.ObjectNull(fieldFormStatusesAttrTypes)
				if ch.RequiredOnStatuses != nil && ch.RequiredOnStatuses.Type != "" {
					statuses := types.SetNull(types.StringType)
					if ch.RequiredOnStatuses.Type == "SOME_STATUSES" && len(ch.RequiredOnStatuses.Statuses) > 0 {
						vals := make([]attr.Value, 0, len(ch.RequiredOnStatuses.Statuses))
						for _, s := range ch.RequiredOnStatuses.Statuses {
							vals = append(vals, types.StringValue(s))
						}
						statuses = types.SetValueMust(types.StringType, vals)
					}
					ros = types.ObjectValueMust(fieldFormStatusesAttrTypes, map[string]attr.Value{
						"type":     types.StringValue(ch.RequiredOnStatuses.Type),
						"statuses": statuses,
					})
				}
				m["required_on_statuses"] = ros
			}
			children = append(children, types.ObjectValueMust(childType.AttrTypes, m))
		}
		conds = append(conds, types.ObjectValueMust(fieldFormConditionType(agent).AttrTypes, map[string]attr.Value{
			"parent_field_id": types.StringValue(zendesk.ID(c.ParentFieldID)),
			"value":           types.StringValue(fieldFormValue(c.Value)),
			"child_fields":    types.ListValueMust(childType, children),
		}))
	}
	return types.ListValueMust(fieldFormConditionType(agent), conds)
}

// fieldFormConditionsBody builds the whole conditions array. A value for a
// checkbox parent is sent as a boolean.
func fieldFormConditionsBody(ctx context.Context, l types.List, agent bool, info fieldFormInfo, attrName string, diags *diag.Diagnostics) []map[string]any {
	var conds []fieldFormConditionModel
	diags.Append(l.ElementsAs(ctx, &conds, false)...)
	out := make([]map[string]any, 0, len(conds))
	for _, c := range conds {
		parent, err := zendesk.ParseID(c.ParentFieldID.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root(attrName), "Invalid parent_field_id", err.Error())
			continue
		}
		item := map[string]any{"parent_field_id": parent}
		v := c.Value.ValueString()
		if (v == "true" || v == "false") && info.checkbox[parent] {
			item["value"] = v == "true"
		} else {
			item["value"] = v
		}
		children := []map[string]any{}
		if agent {
			var kids []fieldFormAgentChildModel
			diags.Append(c.ChildFields.ElementsAs(ctx, &kids, false)...)
			for _, k := range kids {
				child := fieldFormChildBody(k.ID, k.IsRequired, attrName, diags)
				if child == nil {
					continue
				}
				if known(k.RequiredOnStatuses) {
					var ros fieldFormStatusesModel
					diags.Append(k.RequiredOnStatuses.As(ctx, &ros, basetypes.ObjectAsOptions{})...)
					r := map[string]any{"type": ros.Type.ValueString()}
					if known(ros.Statuses) {
						var statuses []string
						diags.Append(ros.Statuses.ElementsAs(ctx, &statuses, false)...)
						r["statuses"] = statuses
					}
					child["required_on_statuses"] = r
				}
				children = append(children, child)
			}
		} else {
			var kids []fieldFormEndUserChildModel
			diags.Append(c.ChildFields.ElementsAs(ctx, &kids, false)...)
			for _, k := range kids {
				if child := fieldFormChildBody(k.ID, k.IsRequired, attrName, diags); child != nil {
					children = append(children, child)
				}
			}
		}
		item["child_fields"] = children
		out = append(out, item)
	}
	return out
}

func fieldFormChildBody(id types.String, isRequired types.Bool, attrName string, diags *diag.Diagnostics) map[string]any {
	n, err := zendesk.ParseID(id.ValueString())
	if err != nil {
		diags.AddAttributeError(path.Root(attrName), "Invalid child field id", err.Error())
		return nil
	}
	child := map[string]any{"id": n}
	putBool(child, "is_required", isRequired)
	return child
}

// fieldFormFillConditions copies the computed parts of planned child
// fields (is_required and required_on_statuses, when not configured) from
// the state child with the same ID under the condition with the same
// parent field and value.
func fieldFormFillConditions(ctx context.Context, plan, state types.List) types.List {
	if !known(plan) || !known(state) {
		return plan
	}
	condKey := func(attrs map[string]attr.Value) (string, bool) {
		p, ok1 := attrs["parent_field_id"].(types.String)
		v, ok2 := attrs["value"].(types.String)
		if !ok1 || !ok2 || !known(p) || !known(v) {
			return "", false
		}
		return p.ValueString() + "\x00" + v.ValueString(), true
	}
	prior := map[string]map[string]map[string]attr.Value{}
	for _, el := range state.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			continue
		}
		attrs := obj.Attributes()
		key, ok := condKey(attrs)
		kids, ok2 := attrs["child_fields"].(types.List)
		if !ok || !ok2 || !known(kids) {
			continue
		}
		byID := map[string]map[string]attr.Value{}
		for _, k := range kids.Elements() {
			ko, ok := k.(types.Object)
			if !ok || !known(ko) {
				continue
			}
			ka := ko.Attributes()
			if id, ok := ka["id"].(types.String); ok && known(id) {
				byID[id.ValueString()] = ka
			}
		}
		prior[key] = byID
	}
	changed := false
	conds := make([]attr.Value, 0, len(plan.Elements()))
	for _, el := range plan.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			conds = append(conds, el)
			continue
		}
		attrs := obj.Attributes()
		key, ok := condKey(attrs)
		kids, ok2 := attrs["child_fields"].(types.List)
		byID, ok3 := prior[key]
		if !ok || !ok2 || !ok3 || !known(kids) {
			conds = append(conds, el)
			continue
		}
		newKids := make([]attr.Value, 0, len(kids.Elements()))
		for _, k := range kids.Elements() {
			ko, ok := k.(types.Object)
			if !ok || !known(ko) {
				newKids = append(newKids, k)
				continue
			}
			ka := ko.Attributes()
			id, ok := ka["id"].(types.String)
			pa, ok2 := byID[id.ValueString()]
			if !ok || !known(id) || !ok2 {
				newKids = append(newKids, k)
				continue
			}
			na := make(map[string]attr.Value, len(ka))
			for n, v := range ka {
				na[n] = v
			}
			// An unconfigured flag keeps its state, unless the other one
			// changes: Zendesk may derive one from the other.
			for _, pair := range [][2]string{{"is_required", "required_on_statuses"}, {"required_on_statuses", "is_required"}} {
				n, other := pair[0], pair[1]
				v, ov := ka[n], ka[other]
				if v == nil || !v.IsUnknown() || (ov != nil && !ov.IsUnknown() && !ov.Equal(pa[other])) {
					continue
				}
				if pv, ok := pa[n]; ok {
					na[n] = pv
					changed = true
				}
			}
			newKids = append(newKids, types.ObjectValueMust(ko.AttributeTypes(ctx), na))
		}
		na := make(map[string]attr.Value, len(attrs))
		for n, v := range attrs {
			na[n] = v
		}
		na["child_fields"] = types.ListValueMust(kids.ElementType(ctx), newKids)
		conds = append(conds, types.ObjectValueMust(obj.AttributeTypes(ctx), na))
	}
	if !changed {
		return plan
	}
	return types.ListValueMust(plan.ElementType(ctx), conds)
}

// fieldFormValidateConditions checks required_on_statuses.
func fieldFormValidateConditions(ctx context.Context, l types.List, diags *diag.Diagnostics) {
	if !known(l) {
		return
	}
	var conds []fieldFormConditionModel
	diags.Append(l.ElementsAs(ctx, &conds, false)...)
	for _, c := range conds {
		if !known(c.ChildFields) {
			continue
		}
		var kids []fieldFormAgentChildModel
		diags.Append(c.ChildFields.ElementsAs(ctx, &kids, false)...)
		for _, k := range kids {
			if !known(k.RequiredOnStatuses) {
				continue
			}
			var ros fieldFormStatusesModel
			diags.Append(k.RequiredOnStatuses.As(ctx, &ros, basetypes.ObjectAsOptions{})...)
			if !known(ros.Type) {
				continue
			}
			some := ros.Type.ValueString() == "SOME_STATUSES"
			switch {
			case some && ros.Statuses.IsNull():
				diags.AddAttributeError(path.Root("agent_conditions"), "statuses is required for SOME_STATUSES",
					fmt.Sprintf("Child field %s: list the statuses on which the field is required.", k.ID.ValueString()))
			case !some && known(ros.Statuses):
				diags.AddAttributeError(path.Root("agent_conditions"), "statuses is only for SOME_STATUSES",
					fmt.Sprintf("Child field %s: remove statuses, or set type = \"SOME_STATUSES\".", k.ID.ValueString()))
			}
		}
	}
}

// fieldFormKeepOrder returns api in prior's order when both hold the same
// conditions, and each condition's child fields in prior's order when both
// hold the same IDs. Zendesk may return them in another order, which has no
// effect.
func fieldFormKeepOrder(api []zendesk.TicketFormCondition, prior types.List) []zendesk.TicketFormCondition {
	if !known(prior) || len(prior.Elements()) != len(api) {
		return api
	}
	byKey := make(map[string]zendesk.TicketFormCondition, len(api))
	for _, c := range api {
		k := zendesk.ID(c.ParentFieldID) + "\x00" + fieldFormValue(c.Value)
		if _, dup := byKey[k]; dup {
			return api
		}
		byKey[k] = c
	}
	out := make([]zendesk.TicketFormCondition, 0, len(api))
	for _, el := range prior.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			return api
		}
		a := obj.Attributes()
		p, _ := a["parent_field_id"].(types.String)
		v, _ := a["value"].(types.String)
		k := p.ValueString() + "\x00" + v.ValueString()
		c, ok := byKey[k]
		if !known(p) || !known(v) || !ok {
			return api
		}
		delete(byKey, k)
		if kids, ok := a["child_fields"].(types.List); ok && known(kids) {
			c.ChildFields = fieldFormKeepChildOrder(c.ChildFields, kids)
		}
		out = append(out, c)
	}
	return out
}

func fieldFormKeepChildOrder(api []zendesk.TicketFormChildField, prior types.List) []zendesk.TicketFormChildField {
	if len(prior.Elements()) != len(api) {
		return api
	}
	byID := make(map[string]zendesk.TicketFormChildField, len(api))
	for _, ch := range api {
		byID[zendesk.ID(ch.ID)] = ch
	}
	out := make([]zendesk.TicketFormChildField, 0, len(api))
	for _, el := range prior.Elements() {
		obj, ok := el.(types.Object)
		if !ok || !known(obj) {
			return api
		}
		id, _ := obj.Attributes()["id"].(types.String)
		ch, ok := byID[id.ValueString()]
		if !known(id) || !ok {
			return api
		}
		delete(byID, id.ValueString())
		out = append(out, ch)
	}
	return out
}

func (m *ticketFormModel) fromAPI(f *zendesk.TicketForm, info fieldFormInfo) {
	m.ID = types.StringValue(zendesk.ID(f.ID))
	m.Name = types.StringValue(fieldRawOr(f.RawName, f.Name))
	m.DisplayName = types.StringValue(fieldRawOrPtr(f.RawDisplayName, f.DisplayName))
	m.EndUserVisible = types.BoolValue(f.EndUserVisible)
	m.Active = types.BoolValue(f.Active)
	m.InAllBrands = types.BoolValue(f.InAllBrands)
	// Zendesk may list every brand for a form in all brands; state keeps
	// the set empty then.
	brands := make([]attr.Value, 0, len(f.RestrictedBrandIDs))
	for _, id := range f.RestrictedBrandIDs {
		if !f.InAllBrands {
			brands = append(brands, types.StringValue(zendesk.ID(id)))
		}
	}
	m.RestrictedBrandIDs = types.SetValueMust(types.StringType, brands)
	m.Default = types.BoolValue(f.Default)
	m.TicketFieldIDs = fieldFormFieldIDs(f.TicketFieldIDs, m.TicketFieldIDs, info.system)
	m.AgentConditions = fieldFormConditionsState(fieldFormKeepOrder(f.AgentConditions, m.AgentConditions), true)
	m.EndUserConditions = fieldFormConditionsState(fieldFormKeepOrder(f.EndUserConditions, m.EndUserConditions), false)
}

func (m *ticketFormModel) brandIDs(ctx context.Context, diags *diag.Diagnostics) []int64 {
	var ids []string
	diags.Append(m.RestrictedBrandIDs.ElementsAs(ctx, &ids, false)...)
	out := make([]int64, 0, len(ids))
	for _, s := range ids {
		n, err := zendesk.ParseID(s)
		if err != nil {
			diags.AddAttributeError(path.Root("restricted_brand_ids"), "Invalid brand ID", err.Error())
			continue
		}
		out = append(out, n)
	}
	return out
}

func (m *ticketFormModel) createBody(ctx context.Context, info fieldFormInfo, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{"name": m.Name.ValueString()}
	putString(body, "display_name", m.DisplayName)
	putBool(body, "end_user_visible", m.EndUserVisible)
	putBool(body, "active", m.Active)
	putBool(body, "in_all_brands", m.InAllBrands)
	if known(m.RestrictedBrandIDs) {
		body["restricted_brand_ids"] = m.brandIDs(ctx, diags)
	}
	if known(m.TicketFieldIDs) {
		body["ticket_field_ids"] = fieldIDsFromList(m.TicketFieldIDs, "ticket_field_ids", diags)
	}
	if known(m.AgentConditions) {
		body["agent_conditions"] = fieldFormConditionsBody(ctx, m.AgentConditions, true, info, "agent_conditions", diags)
	}
	if known(m.EndUserConditions) {
		body["end_user_conditions"] = fieldFormConditionsBody(ctx, m.EndUserConditions, false, info, "end_user_conditions", diags)
	}
	return body
}

// updateBody sends the values that differ from state, arrays whole.
func (m *ticketFormModel) updateBody(ctx context.Context, state *ticketFormModel, info fieldFormInfo, diags *diag.Diagnostics) map[string]any {
	body := map[string]any{}
	fieldPutChangedString(body, "name", m.Name, state.Name)
	fieldPutChangedString(body, "display_name", m.DisplayName, state.DisplayName)
	fieldPutChangedBool(body, "end_user_visible", m.EndUserVisible, state.EndUserVisible)
	fieldPutChangedBool(body, "active", m.Active, state.Active)
	fieldPutChangedBool(body, "in_all_brands", m.InAllBrands, state.InAllBrands)
	if known(m.RestrictedBrandIDs) && !m.RestrictedBrandIDs.Equal(state.RestrictedBrandIDs) {
		body["restricted_brand_ids"] = m.brandIDs(ctx, diags)
	}
	if known(m.TicketFieldIDs) && !m.TicketFieldIDs.Equal(state.TicketFieldIDs) {
		body["ticket_field_ids"] = fieldIDsFromList(m.TicketFieldIDs, "ticket_field_ids", diags)
	}
	if known(m.AgentConditions) && !m.AgentConditions.Equal(state.AgentConditions) {
		body["agent_conditions"] = fieldFormConditionsBody(ctx, m.AgentConditions, true, info, "agent_conditions", diags)
	}
	if known(m.EndUserConditions) && !m.EndUserConditions.Equal(state.EndUserConditions) {
		body["end_user_conditions"] = fieldFormConditionsBody(ctx, m.EndUserConditions, false, info, "end_user_conditions", diags)
	}
	return body
}

func (r *ticketFormResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ticket_form"
}

func fieldFormConditionsSchema(agent bool) schema.ListNestedAttribute {
	child := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "The ID of the ticket field the condition shows.",
		},
		"is_required": schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether the child field is required when shown. Left as Zendesk has it when " +
				"omitted.",
		},
	}
	desc := "Conditions for end users in the help center: each shows child fields when a parent field has a value."
	if agent {
		desc = "Conditions for agents: each shows child fields when a parent field has a value."
		child["required_on_statuses"] = schema.SingleNestedAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "The ticket statuses on which the child field is required. Left as Zendesk has " +
				"it when omitted.",
			Attributes: map[string]schema.Attribute{
				"type": schema.StringAttribute{
					Required:            true,
					MarkdownDescription: "`ALL_STATUSES`, `SOME_STATUSES` or `NO_STATUSES`.",
					Validators:          []validator.String{stringvalidator.OneOf(fieldFormStatusTypes...)},
				},
				"statuses": schema.SetAttribute{
					Optional:    true,
					ElementType: types.StringType,
					MarkdownDescription: "For `SOME_STATUSES` only, and required with it: the statuses, such as " +
						"`new`, `open`, `pending`, `hold` and `solved`.",
					Validators: []validator.Set{setvalidator.SizeAtLeast(1)},
				},
			},
		}
	}
	return schema.ListNestedAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: desc + " Left as Zendesk has it when omitted; set `[]` to remove every condition. " +
			"Every update sends the whole list.",
		NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"parent_field_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The ID of the ticket field whose value triggers the condition.",
			},
			"value": schema.StringAttribute{
				Required: true,
				MarkdownDescription: "The parent field value that shows the child fields: an option's `value` for " +
					"a drop-down parent, or `\"true\"` or `\"false\"` for a checkbox parent.",
			},
			"child_fields": schema.ListNestedAttribute{
				Required:            true,
				MarkdownDescription: "The fields the condition shows.",
				NestedObject:        schema.NestedAttributeObject{Attributes: child},
				Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
			},
		}},
		PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
	}
}

func (r *ticketFormResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	optBool := func(desc string) schema.BoolAttribute {
		return schema.BoolAttribute{
			Optional:            true,
			Computed:            true,
			MarkdownDescription: desc,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A ticket form. Optional attributes left out of the configuration keep the value " +
			"Zendesk has. The order of forms is managed by `zendesk_ticket_form_order`, not here. Destroying the " +
			"default form only removes it from state. " + fieldFormPlanHint,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The form ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The form's name agents see. A dynamic content placeholder is kept as written.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"display_name": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "The name end users see. Left as Zendesk has it when omitted; set `\"\"` to " +
					"clear it.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"end_user_visible": optBool("Whether end users can choose the form. Left as Zendesk has it when omitted."),
			"active":           optBool("Whether the form is active. Left as Zendesk has it when omitted."),
			"in_all_brands": optBool("Whether the form is available in every brand. Left as Zendesk has it when " +
				"omitted, or `false` when `restricted_brand_ids` lists brands."),
			"restricted_brand_ids": schema.SetAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				MarkdownDescription: "The IDs of the brands the form is limited to when `in_all_brands` is `false`. " +
					"Left as Zendesk has it when omitted. Empty while `in_all_brands` is `true`.",
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"default": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is the account's default form.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"ticket_field_ids": schema.ListAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				MarkdownDescription: "The IDs of the form's ticket fields, in the order tickets show them. Left as " +
					"Zendesk has it when omitted. Zendesk adds system fields (such as subject and description) to " +
					"every form. They can be left out: when Zendesk's list, with the left-out system fields " +
					"removed, matches this list in order, this list is kept in state and no change is planned. " +
					"List system fields only to set their position.",
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				Validators:    []validator.List{listvalidator.UniqueValues()},
			},
			"agent_conditions":    fieldFormConditionsSchema(true),
			"end_user_conditions": fieldFormConditionsSchema(false),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *ticketFormResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *ticketFormResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg ticketFormModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fieldFormValidateConditions(ctx, cfg.AgentConditions, &resp.Diagnostics)
	if known(cfg.InAllBrands) && cfg.InAllBrands.ValueBool() && known(cfg.RestrictedBrandIDs) && len(cfg.RestrictedBrandIDs.Elements()) > 0 {
		resp.Diagnostics.AddAttributeError(path.Root("restricted_brand_ids"), "restricted_brand_ids is only for forms limited to some brands",
			"Set in_all_brands = false to limit the form to these brands, or remove restricted_brand_ids.")
	}
}

func (r *ticketFormResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	// Brands configured without in_all_brands limit the form to them.
	var cfgAll types.Bool
	var cfgBrandIDs types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("in_all_brands"), &cfgAll)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("restricted_brand_ids"), &cfgBrandIDs)...)
	if cfgAll.IsNull() && known(cfgBrandIDs) && len(cfgBrandIDs.Elements()) > 0 {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("in_all_brands"), types.BoolValue(false))...)
	}
	if req.State.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	var plan, state ticketFormModel
	resp.Diagnostics.Append(resp.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Unconfigured brand IDs follow in_all_brands: empty while the form is
	// in every brand, and Zendesk's choice when it no longer is.
	var cfgBrands types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("restricted_brand_ids"), &cfgBrands)...)
	if cfgBrands.IsNull() && known(plan.InAllBrands) {
		switch {
		case plan.InAllBrands.ValueBool() && len(plan.RestrictedBrandIDs.Elements()) > 0:
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("restricted_brand_ids"),
				types.SetValueMust(types.StringType, []attr.Value{}))...)
		case !plan.InAllBrands.ValueBool() && state.InAllBrands.ValueBool():
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("restricted_brand_ids"),
				types.SetUnknown(types.StringType))...)
		}
	}
	if l := fieldFormFillConditions(ctx, plan.AgentConditions, state.AgentConditions); !l.Equal(plan.AgentConditions) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("agent_conditions"), l)...)
	}
	if l := fieldFormFillConditions(ctx, plan.EndUserConditions, state.EndUserConditions); !l.Equal(plan.EndUserConditions) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("end_user_conditions"), l)...)
	}
	// After an import, state lists the system fields the configuration
	// leaves out. Keep state when only those differ.
	if known(plan.TicketFieldIDs) && known(state.TicketFieldIDs) && !plan.TicketFieldIDs.Equal(state.TicketFieldIDs) && r.client != nil {
		var diags diag.Diagnostics
		stateIDs := fieldIDsFromList(state.TicketFieldIDs, "ticket_field_ids", &diags)
		info := fieldFormFieldInfo(ctx, r.client, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
		if !diags.HasError() && fieldFormFieldIDs(stateIDs, plan.TicketFieldIDs, info.system).Equal(plan.TicketFieldIDs) {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("ticket_field_ids"), state.TicketFieldIDs)...)
		}
	}
}

func (r *ticketFormResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan ticketFormModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	info := fieldFormFieldInfo(ctx, r.client, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.createBody(ctx, info, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	name := plan.Name.ValueString()
	f, err := createObject(ctx, r.client, zendesk.TicketForms, body,
		func(f zendesk.TicketForm) bool { return f.Name == name || fieldRawOr(f.RawName, f.Name) == name },
		func(f zendesk.TicketForm) string { return f.CreatedAt },
		func(f zendesk.TicketForm) string { return zendesk.ID(f.ID) })
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Creating ticket form %q failed", name), fieldPlanHint(err, fieldFormPlanHint))
		return
	}
	plan.fromAPI(f, info)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ticketFormResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state ticketFormModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	f, err := zendesk.Find[zendesk.TicketForm](ctx, r.client, zendesk.TicketForms, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("Ticket form %s", id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError(fmt.Sprintf("Reading ticket form %s failed", id), fieldPlanHint(err, fieldFormPlanHint))
		return
	}
	info := fieldFormFieldInfo(ctx, r.client, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	state.fromAPI(f, info)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *ticketFormResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, state ticketFormModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	info := fieldFormFieldInfo(ctx, r.client, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	body := plan.updateBody(ctx, &state, info, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	var f *zendesk.TicketForm
	var err error
	if len(body) > 0 {
		f, err = zendesk.Update[zendesk.TicketForm](ctx, r.client, zendesk.TicketForms, id, body)
	}
	if err == nil && f == nil {
		f, err = zendesk.Read[zendesk.TicketForm](ctx, r.client, zendesk.TicketForms, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating ticket form %s failed", id), err)
		return
	}
	plan.fromAPI(f, info)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ticketFormResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state ticketFormModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if state.Default.ValueBool() {
		resp.Diagnostics.AddWarning("The default ticket form was only removed from state",
			fmt.Sprintf("Ticket form %s is the account's default form, which Zendesk doesn't delete.", id))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, zendesk.TicketForms, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting ticket form %s failed", id), err)
	}
}

func (r *ticketFormResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	id, err := resolveImportID(ctx, r.client, zendesk.TicketForms, req.ID, "zendesk_ticket_form",
		func(f zendesk.TicketForm) string { return f.Name },
		func(f zendesk.TicketForm) string { return zendesk.ID(f.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing zendesk_ticket_form failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
