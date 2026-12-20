// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	fieldOptionValueRE = regexp.MustCompile(`^\S+$`)
	fieldKeyRE         = regexp.MustCompile(`^[A-Za-z0-9_]*[A-Za-z_][A-Za-z0-9_]*$`)
)

// fieldOption is one custom field option. Default and AllowSolving are
// used by ticket fields only.
type fieldOption struct {
	ID           types.String
	Name         types.String
	Value        types.String
	Default      types.Bool
	AllowSolving types.Bool
}

func fieldOptionAttrTypes(ticket bool) map[string]attr.Type {
	m := map[string]attr.Type{
		"id":    types.StringType,
		"name":  types.StringType,
		"value": types.StringType,
	}
	if ticket {
		m["default"] = types.BoolType
		m["allow_solving"] = types.BoolType
	}
	return m
}

func fieldOptionObjectType(ticket bool) types.ObjectType {
	return types.ObjectType{AttrTypes: fieldOptionAttrTypes(ticket)}
}

// fieldOptionsSchema is the custom_field_options attribute. owners names
// the objects whose values Zendesk clears when an option is removed.
func fieldOptionsSchema(ticket bool, optionTypes []string, owners string) schema.ListNestedAttribute {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "The option ID, assigned by Zendesk.",
		},
		"name": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "The name agents see. A dynamic content placeholder such as `{{dc.plan_gold}}` " +
				"is kept as written.",
			Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
		},
		"value": schema.StringAttribute{
			Required: true,
			MarkdownDescription: "The tag stored when the option is selected. Must be unique within the field, " +
				"lowercase and contain no whitespace. Options are matched by value: changing an option's value " +
				"removes the old option and adds a new one.",
			Validators: []validator.String{
				stringvalidator.RegexMatches(fieldOptionValueRE, "must not be empty or contain whitespace"),
				fieldLowercaseValidator{},
			},
		},
	}
	if ticket {
		attrs["default"] = schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether the option is the field's default value. Left as Zendesk has it when " +
				"omitted; new options aren't the default.",
		}
		attrs["allow_solving"] = schema.BoolAttribute{
			Optional: true,
			Computed: true,
			MarkdownDescription: "Whether a ticket can be solved with this option selected when the field is " +
				"required to solve. Left as Zendesk has it when omitted.",
		}
	}
	quoted := make([]string, len(optionTypes))
	for i, t := range optionTypes {
		quoted[i] = "`" + t + "`"
	}
	return schema.ListNestedAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: fmt.Sprintf("The options of a %s field, in display order. Required when creating "+
			"such a field and not allowed for other types. Left as Zendesk has it when omitted. Every update sends "+
			"the whole list, and existing options are matched by `value` and kept with their IDs. Zendesk deletes "+
			"options left out of the list and clears their values from %s; the plan warns about each removed value.",
			strings.Join(quoted, ", "), owners),
		NestedObject:  schema.NestedAttributeObject{Attributes: attrs},
		Validators:    []validator.List{listvalidator.SizeAtLeast(1)},
		PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
	}
}

// fieldOptionsFromList reads the options in a known list.
func fieldOptionsFromList(l types.List) []fieldOption {
	if !known(l) {
		return nil
	}
	out := make([]fieldOption, 0, len(l.Elements()))
	for _, el := range l.Elements() {
		obj, ok := el.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			continue
		}
		a := obj.Attributes()
		o := fieldOption{
			ID:           types.StringUnknown(),
			Name:         types.StringUnknown(),
			Value:        types.StringUnknown(),
			Default:      types.BoolNull(),
			AllowSolving: types.BoolNull(),
		}
		if v, ok := a["id"].(types.String); ok {
			o.ID = v
		}
		if v, ok := a["name"].(types.String); ok {
			o.Name = v
		}
		if v, ok := a["value"].(types.String); ok {
			o.Value = v
		}
		if v, ok := a["default"].(types.Bool); ok {
			o.Default = v
		}
		if v, ok := a["allow_solving"].(types.Bool); ok {
			o.AllowSolving = v
		}
		out = append(out, o)
	}
	return out
}

// fieldOptionsToList builds the custom_field_options value.
func fieldOptionsToList(opts []fieldOption, ticket bool) types.List {
	vals := make([]attr.Value, 0, len(opts))
	for _, o := range opts {
		m := map[string]attr.Value{"id": o.ID, "name": o.Name, "value": o.Value}
		if ticket {
			m["default"] = o.Default
			m["allow_solving"] = o.AllowSolving
		}
		vals = append(vals, types.ObjectValueMust(fieldOptionAttrTypes(ticket), m))
	}
	return types.ListValueMust(fieldOptionObjectType(ticket), vals)
}

// fieldOptionsFromAPI converts Zendesk options. The raw name keeps dynamic
// content placeholders.
func fieldOptionsFromAPI(api []zendesk.CustomFieldOption) []fieldOption {
	out := make([]fieldOption, 0, len(api))
	for _, o := range api {
		out = append(out, fieldOption{
			ID:           types.StringValue(zendesk.ID(o.ID)),
			Name:         types.StringValue(fieldRawOr(o.RawName, o.Name)),
			Value:        types.StringValue(o.Value),
			Default:      types.BoolValue(o.Default != nil && *o.Default),
			AllowSolving: boolOrNull(o.AllowSolving),
		})
	}
	return out
}

// fieldOptionsState is the state value of a field's options: null for a
// type without options when Zendesk returns none.
func fieldOptionsState(api []zendesk.CustomFieldOption, fieldType string, optionTypes []string, ticket bool) types.List {
	if len(api) == 0 && !fieldContains(optionTypes, fieldType) {
		return types.ListNull(fieldOptionObjectType(ticket))
	}
	return fieldOptionsToList(fieldOptionsFromAPI(api), ticket)
}

// fieldOptionIDs maps option values to IDs.
func fieldOptionIDs(l types.List) map[string]int64 {
	out := map[string]int64{}
	for _, o := range fieldOptionsFromList(l) {
		if !known(o.Value) || !known(o.ID) {
			continue
		}
		if n, err := zendesk.ParseID(o.ID.ValueString()); err == nil {
			out[o.Value.ValueString()] = n
		}
	}
	return out
}

// fieldOptionsBody builds the whole options array for a request. Options
// whose value already exists carry its ID, so Zendesk updates them in place.
func fieldOptionsBody(opts []fieldOption, ids map[string]int64, ticket bool) []map[string]any {
	out := make([]map[string]any, 0, len(opts))
	for _, o := range opts {
		item := map[string]any{"name": o.Name.ValueString(), "value": o.Value.ValueString()}
		if id, ok := ids[o.Value.ValueString()]; ok {
			item["id"] = id
		}
		if ticket {
			putBool(item, "default", o.Default)
			putBool(item, "allow_solving", o.AllowSolving)
		}
		out = append(out, item)
	}
	return out
}

// fieldPlanOptions fills the computed parts of planned options from the
// state option with the same value, and returns the values the plan
// removes.
func fieldPlanOptions(plan, state types.List, ticket bool) (types.List, []string) {
	if !known(plan) {
		return plan, nil
	}
	prior := map[string]fieldOption{}
	for _, o := range fieldOptionsFromList(state) {
		if known(o.Value) {
			prior[o.Value.ValueString()] = o
		}
	}
	opts := fieldOptionsFromList(plan)
	// A configured default takes it from the others, whatever state says.
	newDefault := false
	for _, o := range opts {
		if known(o.Default) && o.Default.ValueBool() {
			newDefault = true
		}
	}
	kept := map[string]bool{}
	allKnown := true
	for i, o := range opts {
		if !known(o.Value) {
			opts[i].ID = types.StringUnknown()
			allKnown = false
			continue
		}
		kept[o.Value.ValueString()] = true
		p, ok := prior[o.Value.ValueString()]
		if !ok {
			opts[i].ID = types.StringUnknown()
			continue
		}
		opts[i].ID = p.ID
		if o.Default.IsUnknown() {
			opts[i].Default = p.Default
			if newDefault {
				opts[i].Default = types.BoolValue(false)
			}
		}
		if o.AllowSolving.IsUnknown() {
			opts[i].AllowSolving = p.AllowSolving
		}
	}
	var removed []string
	for v := range prior {
		if allKnown && !kept[v] {
			removed = append(removed, v)
		}
	}
	sort.Strings(removed)
	newPlan := fieldOptionsToList(opts, ticket)
	if newPlan.Equal(plan) {
		return plan, removed
	}
	return newPlan, removed
}

// fieldOptionsChanged reports whether the planned options differ from
// state.
func fieldOptionsChanged(plan, state types.List) bool {
	return known(plan) && !plan.Equal(state)
}

// fieldValidateOptionValues reports duplicate option values.
func fieldValidateOptionValues(l types.List, diags *diag.Diagnostics) {
	seen := map[string]bool{}
	for _, o := range fieldOptionsFromList(l) {
		if !known(o.Value) {
			continue
		}
		v := o.Value.ValueString()
		if seen[v] {
			diags.AddAttributeError(path.Root("custom_field_options"), "Duplicate option value",
				fmt.Sprintf("The value %q is used by more than one option. Each option needs a unique value.", v))
		}
		seen[v] = true
	}
}

// fieldTypeRules checks the attributes that only some field types accept.
type fieldTypeRules struct {
	Type                   types.String
	Options                types.List
	Tag                    types.String
	RegexpForValidation    types.String
	RelationshipTargetType types.String
	RelationshipFilter     types.String
	OptionTypes            []string
	LookupTypes            []string
}

// validate runs on every plan.
func (r fieldTypeRules) validate(diags *diag.Diagnostics) {
	fieldValidateOptionValues(r.Options, diags)
	if !known(r.Type) {
		return
	}
	t := r.Type.ValueString()
	if known(r.Options) && len(r.Options.Elements()) > 0 && !fieldContains(r.OptionTypes, t) {
		diags.AddAttributeError(path.Root("custom_field_options"), "Options aren't allowed for this type",
			fmt.Sprintf("Only fields of type %s have options; this field's type is %q.", strings.Join(r.OptionTypes, ", "), t))
	}
	if known(r.Tag) && r.Tag.ValueString() != "" && t != "checkbox" {
		diags.AddAttributeError(path.Root("tag"), "tag is for checkbox fields only",
			fmt.Sprintf("This field's type is %q.", t))
	}
	if known(r.RegexpForValidation) && r.RegexpForValidation.ValueString() != "" && t != "regexp" {
		diags.AddAttributeError(path.Root("regexp_for_validation"), "regexp_for_validation is for regexp fields only",
			fmt.Sprintf("This field's type is %q.", t))
	}
	if !fieldContains(r.LookupTypes, t) {
		if known(r.RelationshipTargetType) {
			diags.AddAttributeError(path.Root("relationship_target_type"), "relationship_target_type is for lookup fields only",
				fmt.Sprintf("This field's type is %q.", t))
		}
		if known(r.RelationshipFilter) {
			diags.AddAttributeError(path.Root("relationship_filter"), "relationship_filter is for lookup fields only",
				fmt.Sprintf("This field's type is %q.", t))
		}
	}
}

// validateCreate checks what a new field of the type needs. It runs on
// configuration values, since omitted values are unknown in a create plan.
func (r fieldTypeRules) validateCreate(diags *diag.Diagnostics) {
	if !known(r.Type) {
		return
	}
	t := r.Type.ValueString()
	if fieldContains(r.OptionTypes, t) && r.Options.IsNull() {
		diags.AddAttributeError(path.Root("custom_field_options"), "Options are required for this type",
			fmt.Sprintf("Zendesk requires at least one option when creating a field of type %q.", t))
	}
	if fieldContains(r.LookupTypes, t) && r.RelationshipTargetType.IsNull() {
		diags.AddAttributeError(path.Root("relationship_target_type"), "relationship_target_type is required for this type",
			fmt.Sprintf("Set the object type that a field of type %q references, such as \"zen:user\".", t))
	}
}

// fieldWarnRemovedOptions warns about option values a plan deletes.
func fieldWarnRemovedOptions(diags *diag.Diagnostics, what, owners string, removed []string) {
	if len(removed) == 0 {
		return
	}
	quoted := make([]string, len(removed))
	for i, v := range removed {
		quoted[i] = fmt.Sprintf("%q", v)
	}
	diags.AddAttributeWarning(path.Root("custom_field_options"), fmt.Sprintf("Options will be removed from %s", what),
		fmt.Sprintf("This apply deletes the options with the values %s. Zendesk then clears these values from %s "+
			"that use them, and the change can't be undone by adding the options back.", strings.Join(quoted, ", "), owners))
}

func fieldContains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// fieldRawOr returns raw when Zendesk sent it, else val. Raw values keep
// dynamic content placeholders as configured.
func fieldRawOr(raw *string, val string) string {
	if raw != nil && *raw != "" {
		return *raw
	}
	return val
}

// fieldRawOrPtr is fieldRawOr for nullable values.
func fieldRawOrPtr(raw, val *string) string {
	if raw != nil && *raw != "" {
		return *raw
	}
	if val != nil {
		return *val
	}
	return ""
}

// fieldString maps a nullable string to state, null as "", so configuring
// "" to clear a value plans no diff.
func fieldString(p *string) types.String {
	if p == nil {
		return types.StringValue("")
	}
	return types.StringValue(*p)
}

// fieldStringOrNull maps a nullable string to state, "" as null.
func fieldStringOrNull(p *string) types.String {
	if p == nil || *p == "" {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

// fieldJSONCanonical decodes JSON for comparison; null and {} are equal.
func fieldJSONCanonical(b []byte) (any, bool) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return map[string]any{}, true
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, false
	}
	return v, true
}

// fieldJSONState maps a JSON object from Zendesk to state. A prior value
// that encodes the same JSON is kept, so formatting never plans a diff.
func fieldJSONState(raw json.RawMessage, prior types.String) types.String {
	if known(prior) {
		a, okA := fieldJSONCanonical(raw)
		b, okB := fieldJSONCanonical([]byte(prior.ValueString()))
		if okA && okB && reflect.DeepEqual(a, b) {
			return prior
		}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return types.StringNull()
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return types.StringValue(string(trimmed))
	}
	return types.StringValue(buf.String())
}

// fieldPutJSON sets body[key] to the JSON in v when v is known.
func fieldPutJSON(body map[string]any, key string, v types.String) {
	if known(v) {
		body[key] = json.RawMessage(v.ValueString())
	}
}

// fieldJSONObjectValidator requires a JSON object.
type fieldJSONObjectValidator struct{}

func (fieldJSONObjectValidator) Description(context.Context) string { return "must be a JSON object" }

func (v fieldJSONObjectValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (fieldJSONObjectValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(req.ConfigValue.ValueString()), &m); err != nil || m == nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON object",
			"The value must be a JSON object, such as the output of jsonencode({ all = [...] }).")
	}
}

// fieldLowercaseValidator requires a lowercase value, as Zendesk stores
// tags.
type fieldLowercaseValidator struct{}

func (fieldLowercaseValidator) Description(context.Context) string { return "must be lowercase" }

func (v fieldLowercaseValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (fieldLowercaseValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if !known(req.ConfigValue) {
		return
	}
	if v := req.ConfigValue.ValueString(); v != strings.ToLower(v) {
		resp.Diagnostics.AddAttributeError(req.Path, "Value must be lowercase",
			fmt.Sprintf("%q must be lowercase: Zendesk stores tags in lowercase, so %q would never match.", v, strings.ToLower(v)))
	}
}

// fieldRelationshipSchemas returns the lookup attributes shared by every
// field resource.
func fieldRelationshipSchemas(lookupTypes string) (schema.StringAttribute, schema.StringAttribute) {
	target := schema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: "For " + lookupTypes + " fields: the type of object the field references, such as " +
			"`zen:user`, `zen:organization`, `zen:ticket` or `zen:custom_object:<key>`. Required when creating " +
			"such a field and not allowed for other types. Changing it replaces the field.",
		PlanModifiers: []planmodifier.String{
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.RequiresReplaceIfConfigured(),
		},
		Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
	}
	filter := schema.StringAttribute{
		Optional: true,
		Computed: true,
		MarkdownDescription: "For " + lookupTypes + " fields: a JSON-encoded filter that limits the records " +
			"offered, in the conditions format, such as `jsonencode({ all = [{ field = \"role\", operator = " +
			"\"is\", value = \"Agent\" }] })`. Left as Zendesk has it when omitted. Formatting differences don't " +
			"plan changes.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), fieldJSONPlanModifier{}},
		Validators:    []validator.String{fieldJSONObjectValidator{}},
	}
	return target, filter
}

// fieldIDList maps IDs to a list of strings.
func fieldIDList(ids []int64) types.List {
	vals := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		vals = append(vals, types.StringValue(zendesk.ID(id)))
	}
	return types.ListValueMust(types.StringType, vals)
}

// fieldIDsFromList parses a known list of string IDs.
func fieldIDsFromList(l types.List, attrName string, diags *diag.Diagnostics) []int64 {
	out := make([]int64, 0, len(l.Elements()))
	for _, el := range l.Elements() {
		s, ok := el.(types.String)
		if !ok || !known(s) {
			continue
		}
		n, err := zendesk.ParseID(s.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root(attrName), "Invalid ID in "+attrName, err.Error())
			continue
		}
		out = append(out, n)
	}
	return out
}

// fieldPlanHint adds a hint for errors Zendesk returns when a feature
// isn't on the account's plan.
func fieldPlanHint(err error, feature string) string {
	msg := explain(err)
	switch zendesk.StatusOf(err) {
	case 403, 404:
		return msg + "\n\n" + feature
	}
	return msg
}

// fieldJSONPlanModifier keeps the state value when the configured JSON
// encodes the same object, so formatting never plans a change.
type fieldJSONPlanModifier struct{}

func (fieldJSONPlanModifier) Description(context.Context) string {
	return "Keeps the state value when the configured JSON is equivalent."
}

func (m fieldJSONPlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (fieldJSONPlanModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !known(req.PlanValue) || !known(req.StateValue) {
		return
	}
	a, okA := fieldJSONCanonical([]byte(req.PlanValue.ValueString()))
	b, okB := fieldJSONCanonical([]byte(req.StateValue.ValueString()))
	if okA && okB && reflect.DeepEqual(a, b) {
		resp.PlanValue = req.StateValue
	}
}

// fieldPutChangedString sets body[key] when the planned value is known and
// differs from state.
func fieldPutChangedString(body map[string]any, key string, plan, state types.String) {
	if known(plan) && !plan.Equal(state) {
		body[key] = plan.ValueString()
	}
}

// fieldPutChangedBool sets body[key] when the planned value is known and differs
// from state.
func fieldPutChangedBool(body map[string]any, key string, plan, state types.Bool) {
	if known(plan) && !plan.Equal(state) {
		body[key] = plan.ValueBool()
	}
}

// fieldPutChangedJSON sets body[key] when the planned JSON is known and differs
// from state. An empty object is sent as null, which clears the value.
func fieldPutChangedJSON(body map[string]any, key string, plan, state types.String) {
	if known(plan) && !plan.Equal(state) {
		if v, ok := fieldJSONCanonical([]byte(plan.ValueString())); ok && reflect.DeepEqual(v, map[string]any{}) {
			body[key] = nil
			return
		}
		body[key] = json.RawMessage(plan.ValueString())
	}
}

// fieldProfileKind describes user fields or organization fields, which
// share one implementation.
type fieldProfileKind struct {
	// suffix is the type name after the provider name, such as "_user_field".
	suffix string
	// noun names one object in messages, such as "user field".
	noun string
	// owners names the objects that hold field values, such as "users".
	owners      string
	coll        zendesk.Collection
	fieldTypes  []string
	optionTypes []string
}

func (k fieldProfileKind) resourceType() string { return "zendesk" + k.suffix }

var (
	fieldProfileLookupTypes = []string{"lookup"}
	// fieldProfileOptionTypes are every type Zendesk may report for a field
	// with options.
	fieldProfileOptionTypes = []string{"dropdown", "tagger", "multiselect"}
)

var (
	_ resource.ResourceWithConfigure      = &fieldProfileResource{}
	_ resource.ResourceWithImportState    = &fieldProfileResource{}
	_ resource.ResourceWithModifyPlan     = &fieldProfileResource{}
	_ resource.ResourceWithValidateConfig = &fieldProfileResource{}
)

type fieldProfileResource struct {
	kind   fieldProfileKind
	client *zendesk.Client
}

type fieldProfileModel struct {
	ID                     types.String   `tfsdk:"id"`
	Key                    types.String   `tfsdk:"key"`
	Type                   types.String   `tfsdk:"type"`
	Title                  types.String   `tfsdk:"title"`
	Description            types.String   `tfsdk:"description"`
	Active                 types.Bool     `tfsdk:"active"`
	RegexpForValidation    types.String   `tfsdk:"regexp_for_validation"`
	Tag                    types.String   `tfsdk:"tag"`
	CustomFieldOptions     types.List     `tfsdk:"custom_field_options"`
	RelationshipTargetType types.String   `tfsdk:"relationship_target_type"`
	RelationshipFilter     types.String   `tfsdk:"relationship_filter"`
	System                 types.Bool     `tfsdk:"system"`
	Timeouts               timeouts.Value `tfsdk:"timeouts"`
}

// fieldProfileSameType treats "dropdown" and "tagger" as one type, since
// Zendesk documents them as the same drop-down field.
func fieldProfileSameType(a, b string) bool {
	if a == b {
		return true
	}
	drop := func(s string) bool { return s == "dropdown" || s == "tagger" }
	return drop(a) && drop(b)
}

// fieldProfileTypePlanModifier keeps the state type when the configured
// type is an equivalent name for it, so it plans no replacement.
type fieldProfileTypePlanModifier struct{}

func (fieldProfileTypePlanModifier) Description(context.Context) string {
	return "Treats dropdown and tagger as the same type."
}

func (m fieldProfileTypePlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (fieldProfileTypePlanModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if known(req.PlanValue) && known(req.StateValue) &&
		fieldProfileSameType(req.PlanValue.ValueString(), req.StateValue.ValueString()) {
		resp.PlanValue = req.StateValue
	}
}

func (m *fieldProfileModel) fromAPI(f *zendesk.UserField, k fieldProfileKind) {
	priorType := m.Type
	m.ID = types.StringValue(zendesk.ID(f.ID))
	m.Key = types.StringValue(f.Key)
	m.Type = types.StringValue(f.Type)
	if known(priorType) && fieldProfileSameType(priorType.ValueString(), f.Type) {
		m.Type = priorType
	}
	m.Title = types.StringValue(fieldRawOr(f.RawTitle, f.Title))
	m.Description = types.StringValue(fieldRawOrPtr(f.RawDescription, f.Description))
	m.Active = types.BoolValue(f.Active)
	m.RegexpForValidation = fieldString(f.RegexpForValidation)
	m.Tag = fieldString(f.Tag)
	m.CustomFieldOptions = fieldOptionsState(f.CustomFieldOptions, f.Type, fieldProfileOptionTypes, false)
	m.RelationshipTargetType = fieldStringOrNull(f.RelationshipTargetType)
	m.RelationshipFilter = fieldJSONState(f.RelationshipFilter, m.RelationshipFilter)
	m.System = types.BoolValue(f.System)
}

func (m *fieldProfileModel) rules(k fieldProfileKind) fieldTypeRules {
	return fieldTypeRules{
		Type:                   m.Type,
		Options:                m.CustomFieldOptions,
		Tag:                    m.Tag,
		RegexpForValidation:    m.RegexpForValidation,
		RelationshipTargetType: m.RelationshipTargetType,
		RelationshipFilter:     m.RelationshipFilter,
		OptionTypes:            k.optionTypes,
		LookupTypes:            fieldProfileLookupTypes,
	}
}

// createBody sends every known value the field's type accepts.
func (m *fieldProfileModel) createBody(k fieldProfileKind) map[string]any {
	t := m.Type.ValueString()
	body := map[string]any{
		"key":   m.Key.ValueString(),
		"type":  t,
		"title": m.Title.ValueString(),
	}
	putString(body, "description", m.Description)
	putBool(body, "active", m.Active)
	if t == "regexp" {
		putString(body, "regexp_for_validation", m.RegexpForValidation)
	}
	if t == "checkbox" {
		putString(body, "tag", m.Tag)
	}
	if fieldContains(fieldProfileLookupTypes, t) {
		putString(body, "relationship_target_type", m.RelationshipTargetType)
		fieldPutJSON(body, "relationship_filter", m.RelationshipFilter)
	}
	if fieldContains(k.optionTypes, t) && known(m.CustomFieldOptions) {
		body["custom_field_options"] = fieldOptionsBody(fieldOptionsFromList(m.CustomFieldOptions), nil, false)
	}
	return body
}

// updateBody sends the values that differ from state. System fields only
// accept changes to active.
func (m *fieldProfileModel) updateBody(state *fieldProfileModel) map[string]any {
	body := map[string]any{}
	fieldPutChangedBool(body, "active", m.Active, state.Active)
	if state.System.ValueBool() {
		return body
	}
	t := state.Type.ValueString()
	fieldPutChangedString(body, "title", m.Title, state.Title)
	fieldPutChangedString(body, "description", m.Description, state.Description)
	if t == "regexp" {
		fieldPutChangedString(body, "regexp_for_validation", m.RegexpForValidation, state.RegexpForValidation)
	}
	if t == "checkbox" {
		fieldPutChangedString(body, "tag", m.Tag, state.Tag)
	}
	if fieldContains(fieldProfileLookupTypes, t) {
		fieldPutChangedJSON(body, "relationship_filter", m.RelationshipFilter, state.RelationshipFilter)
	}
	if fieldOptionsChanged(m.CustomFieldOptions, state.CustomFieldOptions) {
		body["custom_field_options"] = fieldOptionsBody(fieldOptionsFromList(m.CustomFieldOptions),
			fieldOptionIDs(state.CustomFieldOptions), false)
	}
	return body
}

func (r *fieldProfileResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.kind.suffix
}

func (r *fieldProfileResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	k := r.kind
	quoted := make([]string, len(k.fieldTypes))
	for i, t := range k.fieldTypes {
		quoted[i] = "`" + t + "`"
	}
	target, filter := fieldRelationshipSchemas("`lookup`")
	resp.Schema = schema.Schema{
		MarkdownDescription: fmt.Sprintf("A custom %s. Optional attributes left out of the configuration keep the "+
			"value Zendesk has. Position isn't managed. Destroying a system field only removes it from state.", k.noun),
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The field ID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"key": schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("The unique key that identifies the field in the API and in "+
					"placeholders. Letters, numbers and underscores, not only numbers. Changing it replaces the "+
					"field, which deletes its values from %s.", k.owners),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{
					stringvalidator.RegexMatches(fieldKeyRE, "must contain only letters, numbers and underscores, and not only numbers"),
				},
			},
			"type": schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("The field type: one of %s. Changing it replaces the field, which "+
					"deletes its values from %s.", strings.Join(quoted, ", "), k.owners),
				PlanModifiers: []planmodifier.String{fieldProfileTypePlanModifier{}, stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.OneOf(k.fieldTypes...)},
			},
			"title": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The title agents see. A dynamic content placeholder is kept as written.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Description of the field's purpose. Left as Zendesk has it when omitted; set `\"\"` to clear it.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Whether the field is available. Left as Zendesk has it when omitted; new fields are active.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"regexp_for_validation": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: "For `regexp` fields: the pattern values must match. Not allowed for other types. " +
					"Left as Zendesk has it when omitted.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"tag": schema.StringAttribute{
				Optional: true,
				Computed: true,
				MarkdownDescription: fmt.Sprintf("For `checkbox` fields: a lowercase tag added to %s when the box is "+
					"checked. Not allowed for other types. Left as Zendesk has it when omitted; set `\"\"` to clear it.", k.owners),
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{fieldLowercaseValidator{}},
			},
			"custom_field_options":     fieldOptionsSchema(false, k.optionTypes, k.owners),
			"relationship_target_type": target,
			"relationship_filter":      filter,
			"system": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Whether this is a system field, whose settings other than `active` can't change.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{Create: true, Read: true, Update: true, Delete: true}),
		},
	}
}

func (r *fieldProfileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *fieldProfileResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg fieldProfileModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cfg.rules(r.kind).validate(&resp.Diagnostics)
}

func (r *fieldProfileResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if req.State.Raw.IsNull() {
		var cfg fieldProfileModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
		if !resp.Diagnostics.HasError() {
			cfg.rules(r.kind).validateCreate(&resp.Diagnostics)
		}
		return
	}
	var plan, state fieldProfileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.System.ValueBool() {
		changed := []struct {
			name string
			yes  bool
		}{
			{"title", known(plan.Title) && !plan.Title.Equal(state.Title)},
			{"description", known(plan.Description) && !plan.Description.Equal(state.Description)},
			{"regexp_for_validation", known(plan.RegexpForValidation) && !plan.RegexpForValidation.Equal(state.RegexpForValidation)},
			{"tag", known(plan.Tag) && !plan.Tag.Equal(state.Tag)},
			{"custom_field_options", fieldOptionsChanged(plan.CustomFieldOptions, state.CustomFieldOptions)},
			{"relationship_filter", known(plan.RelationshipFilter) && !plan.RelationshipFilter.Equal(state.RelationshipFilter)},
		}
		for _, c := range changed {
			if c.yes {
				resp.Diagnostics.AddAttributeError(path.Root(c.name), "System fields can't be changed",
					fmt.Sprintf("%s %s is a system field: Zendesk only allows changing active.", r.kind.noun, state.ID.ValueString()))
			}
		}
	}
	opts, removed := fieldPlanOptions(plan.CustomFieldOptions, state.CustomFieldOptions, false)
	if !opts.Equal(plan.CustomFieldOptions) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("custom_field_options"), opts)...)
	}
	fieldWarnRemovedOptions(&resp.Diagnostics, fmt.Sprintf("%s %q", r.kind.noun, state.Key.ValueString()), r.kind.owners, removed)
}

func (r *fieldProfileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan fieldProfileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Create, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	key := plan.Key.ValueString()
	f, err := createObject(ctx, r.client, r.kind.coll, plan.createBody(r.kind),
		func(f zendesk.UserField) bool { return f.Key == key },
		func(f zendesk.UserField) string { return f.CreatedAt },
		func(f zendesk.UserField) string { return zendesk.ID(f.ID) })
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Creating %s %q failed", r.kind.noun, key), err)
		return
	}
	plan.fromAPI(f, r.kind)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *fieldProfileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state fieldProfileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Read, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	f, err := zendesk.Find[zendesk.UserField](ctx, r.client, r.kind.coll, id)
	if zendesk.IsNotFound(err) {
		removedWarning(&resp.Diagnostics, fmt.Sprintf("The %s %s", r.kind.noun, id))
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Reading %s %s failed", r.kind.noun, id), err)
		return
	}
	state.fromAPI(f, r.kind)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *fieldProfileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var plan, state fieldProfileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := withTimeout(ctx, plan.Timeouts.Update, defaultTimeout, &resp.Diagnostics)
	defer cancel()

	id := state.ID.ValueString()
	var f *zendesk.UserField
	var err error
	if body := plan.updateBody(&state); len(body) > 0 {
		f, err = zendesk.Update[zendesk.UserField](ctx, r.client, r.kind.coll, id, body)
	}
	if err == nil && f == nil {
		f, err = zendesk.Read[zendesk.UserField](ctx, r.client, r.kind.coll, id)
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Updating %s %s failed", r.kind.noun, id), err)
		return
	}
	plan.fromAPI(f, r.kind)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *fieldProfileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	var state fieldProfileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if state.System.ValueBool() {
		resp.Diagnostics.AddWarning(fmt.Sprintf("The system %s was only removed from state", r.kind.noun),
			fmt.Sprintf("The %s %s (%s) is a system field, which Zendesk doesn't delete.", r.kind.noun, id, state.Key.ValueString()))
		return
	}
	ctx, cancel := withTimeout(ctx, state.Timeouts.Delete, defaultTimeout, &resp.Diagnostics)
	defer cancel()
	if err := zendesk.Delete(ctx, r.client, r.kind.coll, id); err != nil {
		addAPIError(&resp.Diagnostics, fmt.Sprintf("Deleting %s %s failed", r.kind.noun, id), err)
	}
}

func (r *fieldProfileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !requireClient(r.client, &resp.Diagnostics) {
		return
	}
	what := r.kind.resourceType()
	id, err := resolveImportID(ctx, r.client, r.kind.coll, req.ID, what,
		func(f zendesk.UserField) string { return f.Key },
		func(f zendesk.UserField) string { return zendesk.ID(f.ID) })
	if err != nil {
		resp.Diagnostics.AddError("Importing "+what+" failed", explain(err))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
