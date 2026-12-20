// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	ruleCustomFieldRE = regexp.MustCompile(`^custom_fields_([0-9]+)$`)
	ruleFieldNameRE   = regexp.MustCompile(`^\S+$`)
	ruleOperatorRE    = regexp.MustCompile(`^[a-z_]+$`)
)

const ruleWebhookField = "notification_webhook"

// ruleListValueFields are actions whose value Zendesk stores as a list.
var ruleListValueFields = map[string]string{
	"notification_user":   "[recipient, subject, body]",
	"notification_group":  "[recipient, subject, body]",
	"notification_target": "[target_id, message]",
}

// ruleResolveStringID turns an import ID into the ID of an object whose IDs
// are strings: an existing ID is returned as is, and anything else is
// matched against nameOf, exactly first and then without case.
func ruleResolveStringID[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, raw, what string, nameOf, idOf func(T) string) (string, error) {
	raw = strings.TrimSpace(raw)
	items, err := zendesk.List[T](ctx, c, coll)
	if err != nil {
		return "", err
	}
	for _, it := range items {
		if idOf(it) == raw {
			return raw, nil
		}
	}
	if id, ok, err := matchOne(items, raw, what, nameOf, idOf, true); ok || err != nil {
		return id, err
	}
	if id, ok, err := matchOne(items, raw, what, nameOf, idOf, false); ok || err != nil {
		return id, err
	}
	return "", fmt.Errorf("no %s has the ID or name %q", what, raw)
}

// ruleAddAPIError is addAPIError with a hint about a known Zendesk rule
// put first, when there is one.
func ruleAddAPIError(diags *diag.Diagnostics, summary string, err error, hint string) {
	if hint == "" {
		addAPIError(diags, summary, err)
		return
	}
	diags.AddError(summary, hint+"\n\n"+explain(err))
}

// ruleErrorCode returns Zendesk's error code, such as "RecordInvalid".
func ruleErrorCode(err error) string {
	var e *zendesk.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// ruleValueKind classifies a raw JSON value.
type ruleValueKind int

const (
	ruleValueNone ruleValueKind = iota
	ruleValueScalar
	ruleValueArray
)

// ruleDecodeValue reads a condition or action value: nothing, a scalar
// (as text) or an array (as texts).
func ruleDecodeValue(raw json.RawMessage) (ruleValueKind, string, []string) {
	s := bytes.TrimSpace(raw)
	if len(s) == 0 || string(s) == "null" {
		return ruleValueNone, "", nil
	}
	if s[0] == '[' {
		var items []json.RawMessage
		if json.Unmarshal(s, &items) == nil {
			out := make([]string, len(items))
			for i, it := range items {
				out[i] = ruleText(it)
			}
			return ruleValueArray, "", out
		}
	}
	return ruleValueScalar, ruleText(s), nil
}

// ruleText converts a JSON value to the string a configuration uses:
// strings as is, numbers and booleans as their literal text, null as "",
// and objects or arrays as compact JSON.
func ruleText(raw json.RawMessage) string {
	s := bytes.TrimSpace(raw)
	if len(s) == 0 || string(s) == "null" {
		return ""
	}
	var str string
	if json.Unmarshal(s, &str) == nil {
		return str
	}
	if s[0] == '{' || s[0] == '[' {
		var buf bytes.Buffer
		if json.Compact(&buf, s) == nil {
			return buf.String()
		}
	}
	return string(s)
}

// ruleJSONEqual reports whether two strings hold equal JSON documents.
func ruleJSONEqual(a, b string) bool {
	var va, vb any
	if json.Unmarshal([]byte(a), &va) != nil || json.Unmarshal([]byte(b), &vb) != nil {
		return false
	}
	return reflect.DeepEqual(va, vb)
}

// ruleIsSet reports whether a configuration value is present: unknown
// counts, because it will be known later. Conflicts are only reported
// between known values, since an unknown value may turn out null.
func ruleIsSet(v attr.Value) bool { return v != nil && !v.IsNull() }

func ruleAttrString(attrs map[string]attr.Value, name string) types.String {
	if v, ok := attrs[name].(types.String); ok {
		return v
	}
	return types.StringNull()
}

func ruleStringList(items []string) []types.String {
	out := make([]types.String, len(items))
	for i, s := range items {
		out[i] = types.StringValue(s)
	}
	return out
}

func ruleStrings(items []types.String) []string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = v.ValueString()
	}
	return out
}

// ruleFieldName is the field name sent to Zendesk.
func ruleFieldName(field, customFieldID types.String) string {
	if known(customFieldID) {
		return "custom_fields_" + customFieldID.ValueString()
	}
	return field.ValueString()
}

// ruleSplitField maps a Zendesk field name to field and custom_field_id.
func ruleSplitField(name string) (types.String, types.String) {
	if m := ruleCustomFieldRE.FindStringSubmatch(name); m != nil {
		return types.StringNull(), types.StringValue(m[1])
	}
	return types.StringValue(name), types.StringNull()
}

// ruleValueFromAPI maps a raw value to value or values. An array becomes
// values and anything else value. prior is the value in state or plan, used
// only to keep an equivalent form: "" for nothing, or a one-element list for
// a scalar and the reverse.
func ruleValueFromAPI(raw json.RawMessage, pv types.String, pvs []types.String, hasPrior bool) (types.String, []types.String) {
	kind, s, elems := ruleDecodeValue(raw)
	switch kind {
	case ruleValueNone:
		if hasPrior && known(pv) && pv.ValueString() == "" {
			return types.StringValue(""), nil
		}
		if hasPrior && pvs != nil && len(pvs) == 0 {
			return types.StringNull(), []types.String{}
		}
		return types.StringNull(), nil
	case ruleValueScalar:
		if hasPrior && len(pvs) == 1 && known(pvs[0]) && pvs[0].ValueString() == s {
			return types.StringNull(), ruleStringList([]string{s})
		}
		if hasPrior && s == "" && pv.IsNull() {
			if pvs != nil && len(pvs) == 0 {
				return types.StringNull(), []types.String{}
			}
			if pvs == nil {
				return types.StringNull(), nil
			}
		}
		return types.StringValue(s), nil
	default:
		if hasPrior && len(elems) == 1 && known(pv) && pv.ValueString() == elems[0] {
			return pv, nil
		}
		if hasPrior && len(elems) == 0 && pvs == nil {
			if known(pv) && pv.ValueString() == "" {
				return pv, nil
			}
			if pv.IsNull() {
				return types.StringNull(), nil
			}
		}
		return types.StringNull(), ruleStringList(elems)
	}
}

// ruleOptionalText maps a raw operator to a string, keeping "" or null as
// the prior value has it when Zendesk returns nothing.
func ruleOptionalText(raw json.RawMessage, prior types.String, hasPrior bool) types.String {
	kind, s, _ := ruleDecodeValue(raw)
	switch kind {
	case ruleValueNone:
		if hasPrior && known(prior) && prior.ValueString() == "" {
			return types.StringValue("")
		}
		return types.StringNull()
	case ruleValueScalar:
		if hasPrior && s == "" && prior.IsNull() {
			return types.StringNull()
		}
		return types.StringValue(s)
	default:
		return types.StringValue(ruleText(raw))
	}
}

// Conditions.

type ruleConditionsModel struct {
	All []ruleConditionModel `tfsdk:"all"`
	Any []ruleConditionModel `tfsdk:"any"`
}

type ruleConditionModel struct {
	Field         types.String   `tfsdk:"field"`
	CustomFieldID types.String   `tfsdk:"custom_field_id"`
	Operator      types.String   `tfsdk:"operator"`
	Value         types.String   `tfsdk:"value"`
	Values        []types.String `tfsdk:"values"`
}

func ruleConditionsSchema(what string) schema.SingleNestedAttribute {
	list := func(desc string) schema.ListNestedAttribute {
		return schema.ListNestedAttribute{
			Optional:            true,
			MarkdownDescription: desc,
			NestedObject:        ruleConditionObjectSchema(),
		}
	}
	return schema.SingleNestedAttribute{
		Required: true,
		MarkdownDescription: "When the " + what + " fires. Zendesk replaces conditions and actions together, so " +
			"both lists are always sent complete; a list left out is sent empty. See Zendesk's conditions reference " +
			"for the fields and operators available.",
		Attributes: map[string]schema.Attribute{
			"all": list("Conditions that must all be met (logical AND), in order."),
			"any": list("Conditions of which at least one must be met (logical OR), in order."),
		},
	}
}

func ruleConditionObjectSchema() schema.NestedAttributeObject {
	return schema.NestedAttributeObject{
		Validators: []validator.Object{ruleConditionValidator{}},
		Attributes: map[string]schema.Attribute{
			"field": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The field to test, such as `status`, `priority`, `current_tags` or " +
					"`requester.custom_fields.plan`. Set exactly one of `field` and `custom_field_id`; custom ticket " +
					"fields use `custom_field_id`, not `custom_fields_<id>`.",
			},
			"custom_field_id": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The ID of a custom ticket field to test. Sent to Zendesk as " +
					"`custom_fields_<id>`. Set exactly one of `field` and `custom_field_id`.",
			},
			"operator": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The comparison, such as `is`, `is_not`, `less_than`, `includes` or `changed`. " +
					"Leave it out for fields that take no operator, such as `update_type` or `comment_is_public`.",
			},
			"value": schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "The value to compare with, as a string (numbers and booleans too, such as " +
					"`\"296220096\"` or `\"true\"`). Conflicts with `values`. Use `values` when Zendesk stores a list. " +
					"Leave both out for operators that take no value, such as `changed` or `present`.",
			},
			"values": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: "The value as a list of strings, for conditions Zendesk stores as a list, such as " +
					"`custom_status_id` with `includes`. Conflicts with `value`.",
			},
		},
	}
}

func (m ruleConditionModel) apiBody() map[string]any {
	b := map[string]any{"field": ruleFieldName(m.Field, m.CustomFieldID)}
	if known(m.Operator) {
		b["operator"] = m.Operator.ValueString()
	}
	switch {
	case known(m.Value):
		b["value"] = m.Value.ValueString()
	case m.Values != nil:
		b["value"] = ruleStrings(m.Values)
	}
	return b
}

func ruleConditionListBody(items []ruleConditionModel) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, c := range items {
		out = append(out, c.apiBody())
	}
	return out
}

// apiBody always has both lists, so Zendesk never keeps stale conditions.
func (m *ruleConditionsModel) apiBody() map[string]any {
	if m == nil {
		return map[string]any{"all": []map[string]any{}, "any": []map[string]any{}}
	}
	return map[string]any{"all": ruleConditionListBody(m.All), "any": ruleConditionListBody(m.Any)}
}

// ruleConditionsFromAPI maps conditions to the model. prior (state or plan,
// nil on import) keeps equivalent forms and null versus empty lists.
func ruleConditionsFromAPI(api zendesk.RuleConditions, prior *ruleConditionsModel) *ruleConditionsModel {
	var pAll, pAny []ruleConditionModel
	hasPrior := prior != nil
	if hasPrior {
		pAll, pAny = prior.All, prior.Any
	}
	return &ruleConditionsModel{
		All: ruleConditionListFromAPI(api.All, pAll, hasPrior),
		Any: ruleConditionListFromAPI(api.Any, pAny, hasPrior),
	}
}

func ruleConditionListFromAPI(api []zendesk.RuleCondition, prior []ruleConditionModel, hasPrior bool) []ruleConditionModel {
	if len(api) == 0 {
		if hasPrior && prior != nil {
			return []ruleConditionModel{}
		}
		return nil
	}
	out := make([]ruleConditionModel, len(api))
	for i, c := range api {
		var p *ruleConditionModel
		if i < len(prior) {
			p = &prior[i]
		}
		out[i] = ruleConditionFromAPI(c, p)
	}
	return out
}

func ruleConditionFromAPI(c zendesk.RuleCondition, p *ruleConditionModel) ruleConditionModel {
	m := ruleConditionModel{}
	m.Field, m.CustomFieldID = ruleSplitField(c.Field)
	pOp, pVal := types.StringNull(), types.StringNull()
	var pVals []types.String
	if p != nil {
		pOp, pVal, pVals = p.Operator, p.Value, p.Values
	}
	m.Operator = ruleOptionalText(c.Operator, pOp, p != nil)
	m.Value, m.Values = ruleValueFromAPI(c.Value, pVal, pVals, p != nil)
	return m
}

// ruleConditionValidator enforces the canonical form of a condition, so
// reading it back gives the configuration.
type ruleConditionValidator struct{}

func (ruleConditionValidator) Description(context.Context) string {
	return "exactly one of field and custom_field_id; value and values are mutually exclusive"
}

func (v ruleConditionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (ruleConditionValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	attrs := req.ConfigValue.Attributes()
	ruleCheckField(req.Path, attrs, resp)
	ruleCheckValueExclusive(req.Path, attrs, resp)
	if op := ruleAttrString(attrs, "operator"); known(op) && !ruleOperatorRE.MatchString(op.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path.AtName("operator"), "Invalid operator",
			fmt.Sprintf("%q isn't a Zendesk operator: operators are lowercase words joined by underscores, such as "+
				"is, is_not, less_than or includes.", op.ValueString()))
	}
}

func ruleCheckField(p path.Path, attrs map[string]attr.Value, resp *validator.ObjectResponse) {
	field, cf := ruleAttrString(attrs, "field"), ruleAttrString(attrs, "custom_field_id")
	switch {
	case known(field) && known(cf):
		resp.Diagnostics.AddAttributeError(p.AtName("custom_field_id"), "Conflicting field and custom_field_id",
			"Set field for a standard field, or custom_field_id for a custom ticket field, not both.")
	case !ruleIsSet(field) && !ruleIsSet(cf):
		resp.Diagnostics.AddAttributeError(p, "Missing field",
			"Set field for a standard field, or custom_field_id for a custom ticket field.")
	}
	if known(field) {
		f := field.ValueString()
		if m := ruleCustomFieldRE.FindStringSubmatch(f); m != nil {
			resp.Diagnostics.AddAttributeError(p.AtName("field"), "Use custom_field_id for custom ticket fields",
				fmt.Sprintf("Replace field = %q with custom_field_id = %q. The provider sends it as %q, and reading "+
					"it back only matches the configuration in this form.", f, m[1], f))
		} else if !ruleFieldNameRE.MatchString(f) {
			resp.Diagnostics.AddAttributeError(p.AtName("field"), "Invalid field",
				fmt.Sprintf("%q isn't a Zendesk field name: field names aren't empty and have no spaces.", f))
		}
	}
	if known(cf) && !numericRE.MatchString(cf.ValueString()) {
		resp.Diagnostics.AddAttributeError(p.AtName("custom_field_id"), "Invalid custom_field_id",
			fmt.Sprintf("%q isn't a custom ticket field ID: use the field's numeric ID, such as "+
				"zendesk_ticket_field.example.id.", cf.ValueString()))
	}
}

func ruleCheckValueExclusive(p path.Path, attrs map[string]attr.Value, resp *validator.ObjectResponse) {
	if known(attrs["value"]) && known(attrs["values"]) {
		resp.Diagnostics.AddAttributeError(p.AtName("values"), "Conflicting value and values",
			"Set value for a single value or values for a list, not both. Use values when Zendesk stores a list.")
	}
}

// Actions.

type ruleActionModel struct {
	Field         types.String   `tfsdk:"field"`
	CustomFieldID types.String   `tfsdk:"custom_field_id"`
	Value         types.String   `tfsdk:"value"`
	Values        []types.String `tfsdk:"values"`
	WebhookID     types.String   `tfsdk:"webhook_id"`
	Body          types.String   `tfsdk:"body"`
}

func ruleActionsSchema(what string) schema.ListNestedAttribute {
	return schema.ListNestedAttribute{
		Required: true,
		MarkdownDescription: "What the " + what + " does, in order. Zendesk replaces conditions and actions together, " +
			"so the full list is always sent. See Zendesk's actions reference for the fields available.",
		NestedObject: schema.NestedAttributeObject{
			Validators: []validator.Object{ruleActionValidator{}},
			Attributes: map[string]schema.Attribute{
				"field": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The field to set or the notification to send, such as `status`, `group_id`, " +
						"`set_tags`, `notification_user` or `notification_webhook`. Set exactly one of `field` and " +
						"`custom_field_id`; custom ticket fields use `custom_field_id`, not `custom_fields_<id>`.",
				},
				"custom_field_id": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The ID of a custom ticket field to set. Sent to Zendesk as " +
						"`custom_fields_<id>`. Set exactly one of `field` and `custom_field_id`.",
				},
				"value": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The value to set, as a string (numbers and booleans too). Conflicts with " +
						"`values`. Not used with `notification_webhook`.",
				},
				"values": schema.ListAttribute{
					ElementType: types.StringType,
					Optional:    true,
					MarkdownDescription: "The value as a list of strings, for actions Zendesk stores as a list: " +
						"`notification_user` and `notification_group` take `[recipient, subject, body]`, and " +
						"`notification_target` takes `[target_id, message]`. Conflicts with `value`.",
				},
				"webhook_id": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The webhook to call, for `field = \"notification_webhook\"` only, where it's " +
						"required. The webhook must subscribe to `conditional_ticket_events`.",
				},
				"body": schema.StringAttribute{
					Optional: true,
					MarkdownDescription: "The request body sent to the webhook, for `field = \"notification_webhook\"` " +
						"only, where it's required. Placeholders such as `{{ticket.id}}` are allowed; `jsonencode()` " +
						"helps build JSON bodies.",
				},
			},
		},
	}
}

func (m ruleActionModel) apiBody() map[string]any {
	b := map[string]any{"field": ruleFieldName(m.Field, m.CustomFieldID)}
	switch {
	case known(m.Field) && m.Field.ValueString() == ruleWebhookField:
		b["value"] = []string{m.WebhookID.ValueString(), m.Body.ValueString()}
	case known(m.Value):
		b["value"] = m.Value.ValueString()
	case m.Values != nil:
		b["value"] = ruleStrings(m.Values)
	}
	return b
}

func ruleActionListBody(items []ruleActionModel) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, a := range items {
		out = append(out, a.apiBody())
	}
	return out
}

// ruleActionsFromAPI maps actions to the model; prior works as for
// conditions.
func ruleActionsFromAPI(api []zendesk.RuleAction, prior []ruleActionModel, hasPrior bool) []ruleActionModel {
	if len(api) == 0 {
		if hasPrior && prior != nil {
			return []ruleActionModel{}
		}
		return nil
	}
	out := make([]ruleActionModel, len(api))
	for i, a := range api {
		var p *ruleActionModel
		if i < len(prior) {
			p = &prior[i]
		}
		out[i] = ruleActionFromAPI(a, p)
	}
	return out
}

func ruleActionFromAPI(a zendesk.RuleAction, p *ruleActionModel) ruleActionModel {
	m := ruleActionModel{
		Value:     types.StringNull(),
		WebhookID: types.StringNull(),
		Body:      types.StringNull(),
	}
	m.Field, m.CustomFieldID = ruleSplitField(a.Field)
	if a.Field == ruleWebhookField {
		if kind, _, elems := ruleDecodeValue(a.Value); kind == ruleValueArray && len(elems) == 2 {
			m.WebhookID = types.StringValue(elems[0])
			body := elems[1]
			if p != nil && known(p.Body) && p.Body.ValueString() != body && ruleJSONEqual(p.Body.ValueString(), body) {
				body = p.Body.ValueString()
			}
			m.Body = types.StringValue(body)
			return m
		}
	}
	pVal := types.StringNull()
	var pVals []types.String
	if p != nil {
		pVal, pVals = p.Value, p.Values
	}
	m.Value, m.Values = ruleValueFromAPI(a.Value, pVal, pVals, p != nil)
	return m
}

// ruleActionValidator enforces the canonical form of an action.
type ruleActionValidator struct{}

func (ruleActionValidator) Description(context.Context) string {
	return "exactly one of field and custom_field_id; value and values are mutually exclusive; " +
		"notification_webhook takes webhook_id and body"
}

func (v ruleActionValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (ruleActionValidator) ValidateObject(_ context.Context, req validator.ObjectRequest, resp *validator.ObjectResponse) {
	if !known(req.ConfigValue) {
		return
	}
	attrs := req.ConfigValue.Attributes()
	ruleCheckField(req.Path, attrs, resp)
	ruleCheckValueExclusive(req.Path, attrs, resp)

	field := ruleAttrString(attrs, "field")
	webhookID, body := ruleAttrString(attrs, "webhook_id"), ruleAttrString(attrs, "body")
	if field.IsUnknown() {
		return
	}
	f := field.ValueString()
	if f == ruleWebhookField {
		if !ruleIsSet(webhookID) {
			resp.Diagnostics.AddAttributeError(req.Path.AtName("webhook_id"), "Missing webhook_id",
				"A notification_webhook action needs webhook_id, the webhook to call.")
		}
		if !ruleIsSet(body) {
			resp.Diagnostics.AddAttributeError(req.Path.AtName("body"), "Missing body",
				"A notification_webhook action needs body, the request body to send.")
		}
		if known(attrs["value"]) || known(attrs["values"]) {
			resp.Diagnostics.AddAttributeError(req.Path.AtName("value"), "Use webhook_id and body",
				"A notification_webhook action takes webhook_id and body instead of value or values. The provider "+
					"sends them to Zendesk as value = [webhook_id, body].")
		}
		return
	}
	for _, a := range []struct {
		name string
		v    types.String
	}{{"webhook_id", webhookID}, {"body", body}} {
		if known(a.v) {
			resp.Diagnostics.AddAttributeError(req.Path.AtName(a.name), "Unexpected "+a.name,
				a.name+" is only used with field = \"notification_webhook\".")
		}
	}
	if shape, ok := ruleListValueFields[f]; ok && known(attrs["value"]) {
		resp.Diagnostics.AddAttributeError(req.Path.AtName("value"), "Use values for "+f,
			fmt.Sprintf("Zendesk stores the value of %s as a list: set values = %s instead of value.", f, shape))
	}
}
