// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

func ruleStr(v types.String) string {
	switch {
	case v.IsUnknown():
		return "<unknown>"
	case v.IsNull():
		return "<null>"
	}
	return v.ValueString()
}

func ruleStrs(v []types.String) string {
	if v == nil {
		return "<nil>"
	}
	return "[" + strings.Join(ruleStrings(v), ",") + "]"
}

func TestRuleText(t *testing.T) {
	cases := map[string]string{
		``:                 "",
		`null`:             "",
		`"open"`:           "open",
		`""`:               "",
		`296220096`:        "296220096",
		`true`:             "true",
		`1.5`:              "1.5",
		`{ "a" : [1, 2] }`: `{"a":[1,2]}`,
		`[ "x" ]`:          `["x"]`,
	}
	for in, want := range cases {
		if got := ruleText(json.RawMessage(in)); got != want {
			t.Errorf("ruleText(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestRuleDecodeValue(t *testing.T) {
	cases := []struct {
		in     string
		kind   ruleValueKind
		scalar string
		elems  []string
	}{
		{``, ruleValueNone, "", nil},
		{`null`, ruleValueNone, "", nil},
		{`"solved"`, ruleValueScalar, "solved", nil},
		{`7`, ruleValueScalar, "7", nil},
		{`["1", 2, true, null]`, ruleValueArray, "", []string{"1", "2", "true", ""}},
		{`[]`, ruleValueArray, "", []string{}},
		{`[not json`, ruleValueScalar, "[not json", nil},
	}
	for _, c := range cases {
		kind, s, elems := ruleDecodeValue(json.RawMessage(c.in))
		if kind != c.kind || s != c.scalar || strings.Join(elems, "|") != strings.Join(c.elems, "|") || (elems == nil) != (c.elems == nil) {
			t.Errorf("ruleDecodeValue(%s) = %v %q %#v, want %v %q %#v", c.in, kind, s, elems, c.kind, c.scalar, c.elems)
		}
	}
}

func TestRuleJSONEqual(t *testing.T) {
	if !ruleJSONEqual(`{"b":1,"a":[1,2]}`, "{ \"a\": [1, 2],\n \"b\": 1 }") {
		t.Error("equal documents compared unequal")
	}
	if ruleJSONEqual(`{"a":1}`, `{"a":2}`) || ruleJSONEqual(`not json`, `not json`) {
		t.Error("unequal or invalid documents compared equal")
	}
}

func TestRuleSplitField(t *testing.T) {
	field, cf := ruleSplitField("custom_fields_360001")
	if !field.IsNull() || cf.ValueString() != "360001" {
		t.Errorf("custom field split as %s, %s", ruleStr(field), ruleStr(cf))
	}
	field, cf = ruleSplitField("requester.custom_fields.plan")
	if field.ValueString() != "requester.custom_fields.plan" || !cf.IsNull() {
		t.Errorf("user field split as %s, %s", ruleStr(field), ruleStr(cf))
	}
	if got := ruleFieldName(types.StringNull(), types.StringValue("42")); got != "custom_fields_42" {
		t.Errorf("ruleFieldName = %q", got)
	}
}

// ruleValueFromAPI keeps the configured form when Zendesk returns an
// equivalent one.
func TestRuleValueFromAPI(t *testing.T) {
	null := types.StringNull()
	val := types.StringValue
	cases := []struct {
		name     string
		raw      string
		pv       types.String
		pvs      []types.String
		hasPrior bool
		value    string
		values   string
	}{
		{"scalar", `"open"`, val("open"), nil, true, "open", "<nil>"},
		{"number as text", `360001`, val("360001"), nil, true, "360001", "<nil>"},
		{"array", `["1","2"]`, null, ruleStringList([]string{"1", "2"}), true, "<null>", "[1,2]"},
		{"unwrapped one-element list", `"1"`, null, ruleStringList([]string{"1"}), true, "<null>", "[1]"},
		{"wrapped scalar", `["1"]`, val("1"), nil, true, "1", "<nil>"},
		{"nothing kept as empty string", `null`, val(""), nil, true, "", "<nil>"},
		{"nothing kept as empty list", ``, null, []types.String{}, true, "<null>", "[]"},
		{"nothing", `null`, null, nil, true, "<null>", "<nil>"},
		{"empty string for no value", `""`, null, nil, true, "<null>", "<nil>"},
		{"empty string for empty list", `""`, null, []types.String{}, true, "<null>", "[]"},
		{"empty array for empty string", `[]`, val(""), nil, true, "", "<nil>"},
		{"empty array for no value", `[]`, null, nil, true, "<null>", "<nil>"},
		{"changed value", `"pending"`, val("open"), nil, true, "pending", "<nil>"},
		{"import scalar", `"open"`, null, nil, false, "open", "<nil>"},
		{"import array", `["a"]`, null, nil, false, "<null>", "[a]"},
		{"import empty string", `""`, null, nil, false, "", "<nil>"},
	}
	for _, c := range cases {
		v, vs := ruleValueFromAPI(json.RawMessage(c.raw), c.pv, c.pvs, c.hasPrior)
		if ruleStr(v) != c.value || ruleStrs(vs) != c.values {
			t.Errorf("%s: got value %s, values %s; want %s, %s", c.name, ruleStr(v), ruleStrs(vs), c.value, c.values)
		}
	}
}

func TestRuleOptionalText(t *testing.T) {
	cases := []struct {
		raw      string
		prior    types.String
		hasPrior bool
		want     string
	}{
		{`"is"`, types.StringValue("is"), true, "is"},
		{``, types.StringNull(), true, "<null>"},
		{`null`, types.StringValue(""), true, ""},
		{`""`, types.StringNull(), true, "<null>"},
		{`""`, types.StringNull(), false, ""},
		{`["x"]`, types.StringNull(), false, `["x"]`},
	}
	for _, c := range cases {
		if got := ruleStr(ruleOptionalText(json.RawMessage(c.raw), c.prior, c.hasPrior)); got != c.want {
			t.Errorf("ruleOptionalText(%s, %s) = %s, want %s", c.raw, ruleStr(c.prior), got, c.want)
		}
	}
}

func TestRuleConditionBody(t *testing.T) {
	cases := []struct {
		m    ruleConditionModel
		want string
	}{
		{ruleConditionModel{Field: types.StringValue("update_type"), CustomFieldID: types.StringNull(),
			Operator: types.StringNull(), Value: types.StringValue("Create")}, `{"field":"update_type","value":"Create"}`},
		{ruleConditionModel{Field: types.StringNull(), CustomFieldID: types.StringValue("9"),
			Operator: types.StringValue("is"), Value: types.StringNull(), Values: ruleStringList([]string{"a"})},
			`{"field":"custom_fields_9","operator":"is","value":["a"]}`},
		{ruleConditionModel{Field: types.StringValue("assignee_id"), CustomFieldID: types.StringNull(),
			Operator: types.StringValue("changed"), Value: types.StringNull()}, `{"field":"assignee_id","operator":"changed"}`},
		{ruleConditionModel{Field: types.StringValue("x"), CustomFieldID: types.StringNull(),
			Operator: types.StringNull(), Value: types.StringNull(), Values: []types.String{}}, `{"field":"x","value":[]}`},
	}
	for _, c := range cases {
		if got := ruleJSON(c.m.apiBody()); got != c.want {
			t.Errorf("apiBody = %s, want %s", got, c.want)
		}
	}
	var none *ruleConditionsModel
	if got := ruleJSON(none.apiBody()); got != `{"all":[],"any":[]}` {
		t.Errorf("nil conditions body = %s", got)
	}
	if got := ruleJSON((&ruleConditionsModel{}).apiBody()); got != `{"all":[],"any":[]}` {
		t.Errorf("empty conditions body = %s", got)
	}
}

func TestRuleActionBody(t *testing.T) {
	webhook := ruleActionModel{Field: types.StringValue(ruleWebhookField), CustomFieldID: types.StringNull(),
		Value: types.StringNull(), WebhookID: types.StringValue("01J"), Body: types.StringValue(`{"a":1}`)}
	if got := ruleJSON(webhook.apiBody()); got != `{"field":"notification_webhook","value":["01J","{\"a\":1}"]}` {
		t.Errorf("webhook action body = %s", got)
	}
	user := ruleActionModel{Field: types.StringValue("notification_user"), CustomFieldID: types.StringNull(),
		Value: types.StringNull(), Values: ruleStringList([]string{"requester_id", "s", "b"})}
	if got := ruleJSON(user.apiBody()); got != `{"field":"notification_user","value":["requester_id","s","b"]}` {
		t.Errorf("notification_user body = %s", got)
	}
}

func TestRuleConditionsFromAPI(t *testing.T) {
	api := zendesk.RuleConditions{All: []zendesk.RuleCondition{{Field: "status", Operator: json.RawMessage(`"is"`),
		Value: json.RawMessage(`"open"`)}}}
	got := ruleConditionsFromAPI(api, &ruleConditionsModel{Any: []ruleConditionModel{}})
	if got.Any == nil || len(got.Any) != 0 {
		t.Errorf("a configured empty any list became %#v", got.Any)
	}
	got = ruleConditionsFromAPI(api, &ruleConditionsModel{})
	if got.Any != nil {
		t.Errorf("an omitted any list became %#v", got.Any)
	}
	if got = ruleConditionsFromAPI(api, nil); len(got.All) != 1 || got.All[0].Value.ValueString() != "open" {
		t.Errorf("import gave %#v", got.All)
	}
}

func TestRuleActionFromAPIKeepsEquivalentBody(t *testing.T) {
	prior := &ruleActionModel{Body: types.StringValue("{ \"b\": 2, \"a\": 1 }")}
	a := zendesk.RuleAction{Field: ruleWebhookField, Value: json.RawMessage(`["01J", "{\"a\":1,\"b\":2}"]`)}
	if got := ruleActionFromAPI(a, prior); got.Body.ValueString() != prior.Body.ValueString() || got.WebhookID.ValueString() != "01J" {
		t.Errorf("got body %s, webhook %s", ruleStr(got.Body), ruleStr(got.WebhookID))
	}
	changed := zendesk.RuleAction{Field: ruleWebhookField, Value: json.RawMessage(`["01J", "{\"a\":9}"]`)}
	if got := ruleActionFromAPI(changed, prior); got.Body.ValueString() != `{"a":9}` {
		t.Errorf("a changed body read as %s", ruleStr(got.Body))
	}
	if got := ruleActionsFromAPI(nil, []ruleActionModel{}, true); got == nil {
		t.Error("a configured empty list became null")
	}
}

func TestRuleWebhookSendsCreds(t *testing.T) {
	auth := func(typ string) *webhookAuthModel { return &webhookAuthModel{Type: types.StringValue(typ)} }
	v := types.Int64Value
	cases := []struct {
		name               string
		plan, state        *webhookAuthModel
		planVer, stateVer  types.Int64
		creating, wantSend bool
	}{
		{"create", auth("bearer_token"), nil, types.Int64Null(), types.Int64Null(), true, true},
		{"no authentication", nil, auth("bearer_token"), types.Int64Null(), types.Int64Null(), false, false},
		{"added", auth("bearer_token"), nil, types.Int64Null(), types.Int64Null(), false, true},
		{"unchanged", auth("bearer_token"), auth("bearer_token"), v(1), v(1), false, false},
		{"type changed", auth("basic_auth"), auth("bearer_token"), v(1), v(1), false, true},
		{"version changed", auth("bearer_token"), auth("bearer_token"), v(2), v(1), false, true},
		{"version removed", auth("bearer_token"), auth("bearer_token"), types.Int64Null(), v(1), false, true},
	}
	for _, c := range cases {
		if got := ruleWebhookSendsCreds(c.plan, c.state, c.planVer, c.stateVer, c.creating); got != c.wantSend {
			t.Errorf("%s: sends %t, want %t", c.name, got, c.wantSend)
		}
	}
}

func TestRuleHints(t *testing.T) {
	coded := func(code string, kind zendesk.Kind) error { return &zendesk.Error{Code: code, Kind: kind} }
	if h := ruleWebhookHint(coded("WebhookLimitExceeded", zendesk.KindForbidden)); !strings.Contains(h, "webhook limit") {
		t.Errorf("webhook limit hint %q", h)
	}
	for code, want := range map[string]string{
		"TriggerCategoriesNotEnabled": "aren't turned on",
		"ProductLimitExceeded":        "limit of trigger categories",
		"TriggerCategoryNotEmpty":     "still has active triggers",
		"RecordNotFound":              "",
	} {
		if h := ruleCategoryHint(coded(code, zendesk.KindInvalid)); !strings.Contains(h, want) || (want == "") != (h == "") {
			t.Errorf("%s: hint %q, want %q", code, h, want)
		}
	}
	if h := ruleTriggerHint(coded("RecordInvalid", zendesk.KindInvalid)); !strings.Contains(h, "conditions and actions references") {
		t.Errorf("trigger hint %q", h)
	}
	if ruleErrorCode(errors.New("plain")) != "" || ruleTriggerHint(errors.New("plain")) != "" {
		t.Error("a plain error has a code or hint")
	}
}

func TestRuleOrderPositions(t *testing.T) {
	ts := func(pos ...int64) []zendesk.Trigger {
		out := make([]zendesk.Trigger, len(pos))
		for i, p := range pos {
			out[i] = zendesk.Trigger{ID: int64(i + 1), Position: p}
		}
		return out
	}
	cases := []struct {
		in, want []int64
	}{
		{[]int64{1, 2, 3}, []int64{1, 2, 3}},
		{[]int64{4, 6, 7, 9}, []int64{4, 6, 7, 9}},
		{[]int64{1, 3, 3, 4}, []int64{1, 3, 4, 5}},
		{[]int64{0, 0, 0}, []int64{0, 1, 2}},
		{nil, []int64{}},
	}
	for _, c := range cases {
		if got := ruleOrderPositions(ts(c.in...)); ruleJSON(got) != ruleJSON(c.want) {
			t.Errorf("ruleOrderPositions(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if !ruleHasPrefix([]string{"a", "b", "c"}, []string{"a", "b"}) || ruleHasPrefix([]string{"a"}, []string{"a", "b"}) ||
		ruleHasPrefix([]string{"b", "a"}, []string{"a"}) {
		t.Error("ruleHasPrefix is wrong")
	}
}

// ruleConditionObject builds a condition object value for the validator.
func ruleConditionObject(field, customFieldID, operator, value attr.Value, values attr.Value) types.Object {
	return types.ObjectValueMust(map[string]attr.Type{
		"field": types.StringType, "custom_field_id": types.StringType, "operator": types.StringType,
		"value": types.StringType, "values": types.ListType{ElemType: types.StringType},
	}, map[string]attr.Value{
		"field": field, "custom_field_id": customFieldID, "operator": operator, "value": value, "values": values,
	})
}

func TestRuleConditionValidatorUnknowns(t *testing.T) {
	null, unknown := types.StringNull(), types.StringUnknown()
	nullList := types.ListNull(types.StringType)
	cases := []struct {
		name string
		obj  types.Object
		err  string
	}{
		{"unknown field counts as set", ruleConditionObject(unknown, null, types.StringValue("is"), types.StringValue("x"), nullList), ""},
		{"unknown custom field", ruleConditionObject(null, unknown, types.StringValue("is"), types.StringValue("x"), nullList), ""},
		{"unknown value and values may not conflict", ruleConditionObject(types.StringValue("status"), null, null, unknown,
			types.ListUnknown(types.StringType)), ""},
		{"known value and values", ruleConditionObject(types.StringValue("status"), null, null, types.StringValue("x"),
			types.ListValueMust(types.StringType, []attr.Value{types.StringValue("y")})), "Conflicting value and values"},
		{"unknown field and custom field", ruleConditionObject(unknown, unknown, null, null, nullList), ""},
		{"neither field", ruleConditionObject(null, null, null, null, nullList), "Missing field"},
	}
	for _, c := range cases {
		resp := &validator.ObjectResponse{}
		ruleConditionValidator{}.ValidateObject(context.Background(), validator.ObjectRequest{
			Path: path.Root("conditions"), ConfigValue: c.obj,
		}, resp)
		got := ""
		for _, d := range resp.Diagnostics.Errors() {
			got += d.Summary() + ";"
		}
		if (c.err == "") != (got == "") || !strings.Contains(got, c.err) {
			t.Errorf("%s: errors %q, want %q", c.name, got, c.err)
		}
	}
}

func TestRuleActionValidatorUnknowns(t *testing.T) {
	null, unknown := types.StringNull(), types.StringUnknown()
	nullList := types.ListNull(types.StringType)
	obj := func(field, value, webhookID, body attr.Value) types.Object {
		return types.ObjectValueMust(map[string]attr.Type{
			"field": types.StringType, "custom_field_id": types.StringType, "value": types.StringType,
			"values": types.ListType{ElemType: types.StringType}, "webhook_id": types.StringType, "body": types.StringType,
		}, map[string]attr.Value{
			"field": field, "custom_field_id": null, "value": value, "values": nullList, "webhook_id": webhookID, "body": body,
		})
	}
	webhook, status := types.StringValue(ruleWebhookField), types.StringValue("status")
	cases := []struct {
		name string
		obj  types.Object
		err  string
	}{
		{"unknown webhook parts", obj(webhook, null, unknown, unknown), ""},
		{"missing body", obj(webhook, null, unknown, null), "Missing body"},
		{"unknown value on a webhook action", obj(webhook, unknown, unknown, unknown), ""},
		{"value on a webhook action", obj(webhook, types.StringValue("x"), unknown, unknown), "Use webhook_id and body"},
		{"unknown webhook_id elsewhere", obj(status, types.StringValue("open"), unknown, null), ""},
		{"webhook_id elsewhere", obj(status, types.StringValue("open"), types.StringValue("01J"), null), "Unexpected webhook_id"},
		{"unknown field", obj(unknown, types.StringValue("x"), types.StringValue("01J"), null), ""},
	}
	for _, c := range cases {
		resp := &validator.ObjectResponse{}
		ruleActionValidator{}.ValidateObject(context.Background(), validator.ObjectRequest{
			Path: path.Root("actions").AtListIndex(0), ConfigValue: c.obj,
		}, resp)
		got := ""
		for _, d := range resp.Diagnostics.Errors() {
			got += d.Summary() + ";"
		}
		if (c.err == "") != (got == "") || !strings.Contains(got, c.err) {
			t.Errorf("%s: errors %q, want %q", c.name, got, c.err)
		}
	}
}
