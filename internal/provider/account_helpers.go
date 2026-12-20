// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

// acctAddAPIError adds an API error. When Zendesk answered 403 or 404 and
// hint is set, the hint comes first: those statuses usually mean a plan or
// permission gate rather than a missing object.
func acctAddAPIError(diags *diag.Diagnostics, summary string, err error, hint string) {
	k := zendesk.KindOf(err)
	if hint != "" && (k == zendesk.KindForbidden || k == zendesk.KindNotFound) {
		diags.AddError(summary, hint+"\n\n"+explain(err))
		return
	}
	addAPIError(diags, summary, err)
}

// acctRawOr returns raw when set, else plain. Zendesk sends the dynamic
// content placeholder in raw fields, which is what a configuration holds.
func acctRawOr(raw, plain string) string {
	if raw != "" {
		return raw
	}
	return plain
}

// acctStringOrEmpty maps a missing string to "".
func acctStringOrEmpty(p *string) types.String {
	if p == nil {
		return types.StringValue("")
	}
	return types.StringValue(*p)
}

// acctSpaceList splits a space-separated value, such as IP ranges, into a
// list. A missing or blank value is an empty list.
func acctSpaceList(p *string) types.List {
	vals := []attr.Value{}
	if p != nil {
		for _, s := range strings.Fields(*p) {
			vals = append(vals, types.StringValue(s))
		}
	}
	return types.ListValueMust(types.StringType, vals)
}

// acctIDList turns integer IDs into a list of string IDs.
func acctIDList(ids []int64) types.List {
	vals := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		vals = append(vals, types.StringValue(zendesk.ID(id)))
	}
	return types.ListValueMust(types.StringType, vals)
}

// acctFieldKind is the type of a setting or permission.
type acctFieldKind int

const (
	acctBoolField acctFieldKind = iota
	acctStringField
	// acctIDField is an integer ID, a string in state.
	acctIDField
)

// acctField is one key of a Zendesk JSON object (an account settings group
// or a role's configuration), managed as an Optional and Computed
// attribute: left out of the configuration, it keeps Zendesk's value.
type acctField struct {
	key  string
	kind acctFieldKind
	// desc says what the value does, as a sentence.
	desc string
	// oneOf lists the allowed values of a string.
	oneOf []string
	// validators are further plan-time checks of a string.
	validators []validator.String
	// rawKey names a sibling key with the value's dynamic content
	// placeholders, read in preference to key.
	rawKey string
	// same reports whether Zendesk's value, in obj, stands for the
	// configured value v, for settings Zendesk normalizes.
	same func(v string, obj map[string]any) bool
}

// acctFieldAttrs returns the schema attributes of fields.
func acctFieldAttrs(fields []acctField) map[string]schema.Attribute {
	out := make(map[string]schema.Attribute, len(fields))
	for _, f := range fields {
		desc := f.desc
		if len(f.oneOf) > 0 {
			desc += " One of " + acctQuotedList(f.oneOf, "or") + "."
		}
		desc += " Left as Zendesk has it when omitted."
		if f.kind == acctBoolField {
			out[f.key] = schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: desc,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			}
			continue
		}
		vals := append([]validator.String(nil), f.validators...)
		if len(f.oneOf) > 0 {
			vals = append(vals, stringvalidator.OneOf(f.oneOf...))
		}
		if f.kind == acctIDField {
			vals = append(vals, stringvalidator.RegexMatches(numericRE, "must be a numeric ID"))
		}
		out[f.key] = schema.StringAttribute{
			Optional:            true,
			Computed:            true,
			MarkdownDescription: desc,
			Validators:          vals,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		}
	}
	return out
}

// acctFieldTypes returns the attribute types of fields.
func acctFieldTypes(fields []acctField) map[string]attr.Type {
	out := make(map[string]attr.Type, len(fields))
	for _, f := range fields {
		if f.kind == acctBoolField {
			out[f.key] = types.BoolType
		} else {
			out[f.key] = types.StringType
		}
	}
	return out
}

// acctFieldValue reads f from a Zendesk object. A value Zendesk normalized
// from prior keeps prior. Missing or mistyped values are null.
func acctFieldValue(f acctField, obj map[string]any, prior attr.Value) attr.Value {
	v := obj[f.key]
	if f.rawKey != "" {
		if raw, ok := obj[f.rawKey].(string); ok && raw != "" {
			v = raw
		}
	}
	switch f.kind {
	case acctBoolField:
		if b, ok := acctToBool(v); ok {
			return types.BoolValue(b)
		}
		return types.BoolNull()
	case acctIDField:
		if id := acctToID(v); id != "" {
			return types.StringValue(id)
		}
		return types.StringNull()
	}
	s, ok := v.(string)
	if !ok {
		return types.StringNull()
	}
	if p, ok := prior.(types.String); ok && known(p) && p.ValueString() != s && f.same != nil && f.same(p.ValueString(), obj) {
		return p
	}
	return types.StringValue(s)
}

// acctFieldValues reads every field from a Zendesk object; prior supplies
// the values Zendesk may have normalized.
func acctFieldValues(fields []acctField, obj map[string]any, prior types.Object) map[string]attr.Value {
	out := make(map[string]attr.Value, len(fields))
	for _, f := range fields {
		out[f.key] = acctFieldValue(f, obj, acctAttr(prior, f.key))
	}
	return out
}

// acctFieldsBody returns the fields cfg sets, with their planned values,
// as Zendesk takes them.
func acctFieldsBody(fields []acctField, cfg, plan types.Object) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		if c := acctAttr(cfg, f.key); c == nil || c.IsNull() {
			continue
		}
		switch v := acctAttr(plan, f.key).(type) {
		case types.Bool:
			if known(v) {
				out[f.key] = v.ValueBool()
			}
		case types.String:
			if !known(v) {
				continue
			}
			if f.kind == acctIDField {
				if n, err := zendesk.ParseID(v.ValueString()); err == nil {
					out[f.key] = n
				}
				continue
			}
			out[f.key] = v.ValueString()
		}
	}
	return out
}

// acctDiff is a value Zendesk didn't keep.
type acctDiff struct {
	key string
	msg string
}

// acctFieldsMismatch finds the fields in sent whose planned value Zendesk
// didn't keep; where prefixes their names in messages.
func acctFieldsMismatch(fields []acctField, where string, sent, obj map[string]any, plan types.Object) []acctDiff {
	var out []acctDiff
	for _, f := range fields {
		if _, ok := sent[f.key]; !ok {
			continue
		}
		want := acctAttr(plan, f.key)
		if got := acctFieldValue(f, obj, want); want != nil && !got.Equal(want) {
			out = append(out, acctDiff{f.key, fmt.Sprintf("%s%s: sent %s, Zendesk has %s", where, f.key, acctShow(want), acctShow(got))})
		}
	}
	return out
}

// acctKeepPlanned returns state with the attributes in diffs set back to
// their planned values.
func acctKeepPlanned(state, plan types.Object, diffs []acctDiff) types.Object {
	if len(diffs) == 0 || state.IsNull() || state.IsUnknown() {
		return state
	}
	vals := state.Attributes()
	for _, d := range diffs {
		if v := acctAttr(plan, d.key); v != nil {
			vals[d.key] = v
		}
	}
	obj, diags := types.ObjectValue(state.AttributeTypes(context.Background()), vals)
	if diags.HasError() {
		return state
	}
	return obj
}

// acctMismatch reports values Zendesk didn't apply. After an update it is
// an error; after a create, a warning, since the next plan shows the
// difference and an error would taint the new object.
func acctMismatch(diags *diag.Diagnostics, create bool, what string, diffs []acctDiff) {
	if len(diffs) == 0 {
		return
	}
	msgs := make([]string, len(diffs))
	for i, d := range diffs {
		msgs[i] = d.msg
	}
	detail := "Zendesk accepted the request but didn't keep these values:\n\n  - " + strings.Join(msgs, "\n  - ") +
		"\n\nZendesk ignores settings the account's plan doesn't include and may adjust values that depend on " +
		"others. Change the configuration to match, or check the account in Zendesk."
	if create {
		diags.AddWarning(what+" doesn't match the configuration", detail+" The next plan shows the difference.")
		return
	}
	diags.AddError(what+" doesn't match the configuration", detail)
}

// acctAttr returns obj's attribute key, or nil when obj is null, unknown
// or lacks it.
func acctAttr(obj types.Object, key string) attr.Value {
	if obj.IsNull() || obj.IsUnknown() {
		return nil
	}
	return obj.Attributes()[key]
}

// acctShow formats a value for messages.
func acctShow(v attr.Value) string {
	switch {
	case v == nil || v.IsNull():
		return "nothing"
	case v.IsUnknown():
		return "an unknown value"
	}
	return v.String()
}

// acctToBool reads a boolean Zendesk may send as a string.
func acctToBool(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

// acctToID formats an integer ID from a decoded JSON value; zero and
// non-numbers are "".
func acctToID(v any) string {
	var n int64
	switch t := v.(type) {
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return ""
		}
		n = i
	case float64:
		n = int64(t)
	case int64:
		n = t
	case int:
		n = int64(t)
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64)
		if err != nil {
			return ""
		}
		n = i
	}
	if n <= 0 {
		return ""
	}
	return zendesk.ID(n)
}

// acctQuotedList formats values as "`a`, `b` or `c`".
func acctQuotedList(values []string, conj string) string {
	q := make([]string, len(values))
	for i, v := range values {
		q[i] = "`" + v + "`"
	}
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " " + conj + " " + q[len(q)-1]
}
