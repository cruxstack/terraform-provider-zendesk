// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// fieldErr matches an error phrase across Terraform's line wrapping.
func fieldErr(phrase string) *regexp.Regexp {
	return regexp.MustCompile(strings.Join(strings.Fields(regexp.QuoteMeta(phrase)), `\s+`))
}

// fieldKey returns a unique user or organization field key.
func fieldKey(e *testEnv, s string) string { return strings.ReplaceAll(e.name(s), "-", "_") }

// fieldSystemID returns the ID of the system ticket field of a type.
func fieldSystemID(t *testing.T, e *testEnv, typ string) string {
	t.Helper()
	for _, f := range e.Fake.Objects("ticket_fields") {
		if f["type"] == typ && f["removable"] == false {
			return fake.IDString(f["id"])
		}
	}
	t.Fatalf("no system ticket field of type %q", typ)
	return ""
}

// fieldIntID parses an ID for seeding the fake.
func fieldIntID(t *testing.T, id string) int64 {
	t.Helper()
	n, err := zendesk.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// fieldCaptureAttr stores a state attribute in *dst.
func fieldCaptureAttr(addr, key string, dst *string) func(*terraform.State) error {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s is not in state", addr)
		}
		v, ok := rs.Primary.Attributes[key]
		if !ok {
			return fmt.Errorf("%s has no attribute %s", addr, key)
		}
		*dst = v
		return nil
	}
}

// fieldFakeOptions returns a faked field's options as value=id pairs, in
// order.
func fieldFakeOptions(e *testEnv, kind, id string) ([]string, map[string]string) {
	o, ok := e.Fake.Object(kind, id)
	if !ok {
		return nil, nil
	}
	list, _ := o["custom_field_options"].([]any)
	var values []string
	ids := map[string]string{}
	for _, el := range list {
		opt, _ := el.(map[string]any)
		v := fmt.Sprint(opt["value"])
		values = append(values, v)
		ids[v] = fake.IDString(opt["id"])
	}
	return values, ids
}

// fieldCheckOptions checks a faked field's option values, in order.
func (e *testEnv) fieldCheckOptions(kind string, id *string, want ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		got, _ := fieldFakeOptions(e, kind, *id)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("%s %s options are %v, want %v", kind, *id, got, want)
		}
		return nil
	}
}

// fieldCheckOptionID checks that a faked option still has the ID in *want.
func (e *testEnv) fieldCheckOptionID(kind string, id *string, value string, want *string) func(*terraform.State) error {
	return func(*terraform.State) error {
		_, ids := fieldFakeOptions(e, kind, *id)
		if ids[value] != *want {
			return fmt.Errorf("option %q of %s %s has ID %q, want %q", value, kind, *id, ids[value], *want)
		}
		return nil
	}
}

// fieldLastBody decodes the body of the last call to route.
func fieldLastBody(e *testEnv, route string) map[string]any {
	calls := e.Fake.Calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Route == route {
			var m map[string]any
			dec := json.NewDecoder(bytes.NewReader(calls[i].Body))
			dec.UseNumber()
			_ = dec.Decode(&m)
			return m
		}
	}
	return nil
}

var fieldTimeoutsType = map[string]attr.Type{
	"create": types.StringType, "read": types.StringType, "update": types.StringType, "delete": types.StringType,
}

func fieldNullTimeouts() timeouts.Value {
	return timeouts.Value{Object: types.ObjectNull(fieldTimeoutsType)}
}

// fieldRaw encodes a model as a value of r's schema.
func fieldRaw(t *testing.T, r resource.Resource, model any) (tfsdk.State, tftypes.Value) {
	t.Helper()
	ctx := context.Background()
	var sresp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &sresp)
	st := tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(sresp.Schema.Type().TerraformType(ctx), nil)}
	if d := st.Set(ctx, model); d.HasError() {
		t.Fatalf("encoding the model: %v", d)
	}
	return st, st.Raw
}

// fieldModifyPlan runs r's ModifyPlan for an update from state to plan,
// with plan as the configuration.
func fieldModifyPlan(t *testing.T, r resource.Resource, state, plan any) (*resource.ModifyPlanResponse, tfsdk.Plan) {
	t.Helper()
	st, _ := fieldRaw(t, r, state)
	pl, praw := fieldRaw(t, r, plan)
	p := tfsdk.Plan{Schema: pl.Schema, Raw: praw}
	req := resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: pl.Schema, Raw: praw},
		Plan:   p,
		State:  st,
	}
	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: pl.Schema, Raw: praw.Copy()}}
	r.(resource.ResourceWithModifyPlan).ModifyPlan(context.Background(), req, resp)
	return resp, resp.Plan
}

func fieldOpt(id, name, value string) fieldOption {
	o := fieldOption{
		ID: types.StringUnknown(), Name: types.StringValue(name), Value: types.StringValue(value),
		Default: types.BoolUnknown(), AllowSolving: types.BoolUnknown(),
	}
	if id != "" {
		o.ID = types.StringValue(id)
		o.Default = types.BoolValue(false)
		o.AllowSolving = types.BoolValue(false)
	}
	return o
}

func fieldWarnings(d diag.Diagnostics) string {
	var out []string
	for _, w := range d.Warnings() {
		out = append(out, w.Summary()+": "+w.Detail())
	}
	return strings.Join(out, "\n")
}

func TestFieldPlanOptions(t *testing.T) {
	state := fieldOptionsToList([]fieldOption{fieldOpt("11", "Gold", "gold"), fieldOpt("12", "Silver", "silver")}, true)
	plan := fieldOptionsToList([]fieldOption{fieldOpt("", "Silver plan", "silver"), fieldOpt("", "Bronze", "bronze")}, true)
	got, removed := fieldPlanOptions(plan, state, true)
	opts := fieldOptionsFromList(got)
	if opts[0].ID.ValueString() != "12" || opts[0].Default.IsUnknown() || opts[0].Name.ValueString() != "Silver plan" {
		t.Errorf("silver kept ID 12 and state defaults, got %+v", opts[0])
	}
	if !opts[1].ID.IsUnknown() {
		t.Errorf("bronze is new, so its ID is unknown; got %s", opts[1].ID)
	}
	if strings.Join(removed, ",") != "gold" {
		t.Errorf("removed = %v, want [gold]", removed)
	}

	unknownValue := fieldOptionsToList([]fieldOption{{
		ID: types.StringUnknown(), Name: types.StringValue("X"), Value: types.StringUnknown(),
		Default: types.BoolUnknown(), AllowSolving: types.BoolUnknown(),
	}}, true)
	if _, removed := fieldPlanOptions(unknownValue, state, true); len(removed) != 0 {
		t.Errorf("an unknown value removes nothing yet, got %v", removed)
	}
	if got, removed := fieldPlanOptions(types.ListUnknown(fieldOptionObjectType(true)), state, true); !got.IsUnknown() || removed != nil {
		t.Errorf("an unknown list stays unknown")
	}
}

func TestFieldOptionsBody(t *testing.T) {
	opts := []fieldOption{fieldOpt("", "Gold", "gold"), fieldOpt("", "New", "new")}
	opts[0].AllowSolving = types.BoolValue(true)
	body := fieldOptionsBody(opts, map[string]int64{"gold": 11, "gone": 9}, true)
	if body[0]["id"] != int64(11) || body[0]["allow_solving"] != true {
		t.Errorf("gold keeps ID 11 and sends allow_solving: %v", body[0])
	}
	if _, ok := body[1]["id"]; ok {
		t.Errorf("a new option has no ID: %v", body[1])
	}
	if _, ok := body[1]["default"]; ok {
		t.Errorf("unknown default isn't sent: %v", body[1])
	}
	profile := fieldOptionsBody(opts, nil, false)
	if _, ok := profile[0]["allow_solving"]; ok {
		t.Errorf("profile field options have no allow_solving: %v", profile[0])
	}
}

func TestFieldFormFieldIDs(t *testing.T) {
	system := map[int64]bool{1: true, 2: true}
	list := func(ids ...string) types.List {
		vals := make([]attr.Value, len(ids))
		for i, id := range ids {
			vals[i] = types.StringValue(id)
		}
		return types.ListValueMust(types.StringType, vals)
	}
	cases := []struct {
		name  string
		api   []int64
		prior types.List
		want  types.List
	}{
		{"system fields first", []int64{1, 2, 10, 11}, list("10", "11"), list("10", "11")},
		{"system fields between", []int64{1, 10, 2, 11}, list("10", "11"), list("10", "11")},
		{"listed system field kept", []int64{1, 2, 10, 11}, list("2", "10", "11"), list("2", "10", "11")},
		{"order differs", []int64{1, 2, 11, 10}, list("10", "11"), list("1", "2", "11", "10")},
		{"custom field missing", []int64{1, 2, 10}, list("10", "11"), list("1", "2", "10")},
		{"no prior", []int64{1, 10}, types.ListNull(types.StringType), list("1", "10")},
	}
	for _, c := range cases {
		if got := fieldFormFieldIDs(c.api, c.prior, system); !got.Equal(c.want) {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestFieldJSONState(t *testing.T) {
	cases := []struct {
		name  string
		raw   string
		prior types.String
		want  types.String
	}{
		{"same JSON keeps prior", `{"all":[{"field":"role"}]}`, types.StringValue(`{ "all" : [ { "field" : "role" } ] }`), types.StringValue(`{ "all" : [ { "field" : "role" } ] }`)},
		{"null equals {}", `null`, types.StringValue(`{}`), types.StringValue(`{}`)},
		{"change is compacted", `{"a": 2}`, types.StringValue(`{"a":1}`), types.StringValue(`{"a":2}`)},
		{"null without prior", `null`, types.StringNull(), types.StringNull()},
		{"empty without prior", ``, types.StringUnknown(), types.StringNull()},
	}
	for _, c := range cases {
		if got := fieldJSONState(json.RawMessage(c.raw), c.prior); !got.Equal(c.want) {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestFieldFormValue(t *testing.T) {
	for raw, want := range map[string]string{`"gold"`: "gold", `true`: "true", `false`: "false", `null`: "", ``: "", `12`: "12"} {
		if got := fieldFormValue(json.RawMessage(raw)); got != want {
			t.Errorf("fieldFormValue(%s) = %q, want %q", raw, got, want)
		}
	}
}

func TestFieldProfileSameType(t *testing.T) {
	if !fieldProfileSameType("dropdown", "tagger") || !fieldProfileSameType("tagger", "dropdown") || !fieldProfileSameType("text", "text") {
		t.Error("dropdown and tagger are one type")
	}
	if fieldProfileSameType("dropdown", "multiselect") {
		t.Error("dropdown and multiselect differ")
	}
}

func TestFieldValidators(t *testing.T) {
	ctx := context.Background()
	check := func(v validator.String, value string) bool {
		var resp validator.StringResponse
		v.ValidateString(ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(value)}, &resp)
		return !resp.Diagnostics.HasError()
	}
	for value, ok := range map[string]bool{`{}`: true, `{"all":[]}`: true, `[]`: false, `null`: false, `nope`: false} {
		if check(fieldJSONObjectValidator{}, value) != ok {
			t.Errorf("JSON object validator on %s: want ok=%v", value, ok)
		}
	}
	for value, ok := range map[string]bool{"gold": true, "gold_2": true, "": true, "Gold": false, "ÉCLAIR": false} {
		if check(fieldLowercaseValidator{}, value) != ok {
			t.Errorf("lowercase validator on %q: want ok=%v", value, ok)
		}
	}
}

func TestFieldTicketFieldModifyPlanWarnsRemovedOptions(t *testing.T) {
	model := func(opts ...fieldOption) ticketFieldModel {
		return ticketFieldModel{
			ID: types.StringValue("100"), Type: types.StringValue("tagger"), Key: types.StringNull(),
			Title: types.StringValue("Plan"), Description: types.StringValue(""), TitleInPortal: types.StringValue("Plan"),
			AgentDescription: types.StringValue(""), Active: types.BoolValue(true), Required: types.BoolValue(false),
			RequiredInPortal: types.BoolValue(false), VisibleInPortal: types.BoolValue(false),
			EditableInPortal: types.BoolValue(false), CollapsedForAgents: types.BoolValue(false),
			RegexpForValidation: types.StringValue(""), Tag: types.StringValue(""),
			CustomFieldOptions:     fieldOptionsToList(opts, true),
			RelationshipTargetType: types.StringNull(), RelationshipFilter: types.StringNull(),
			Removable: types.BoolValue(true), Timeouts: fieldNullTimeouts(),
		}
	}
	state := model(fieldOpt("11", "Gold", "gold"), fieldOpt("12", "Silver", "silver"), fieldOpt("13", "Bronze", "bronze"))
	plan := model(fieldOpt("", "Silver", "silver"))
	resp, out := fieldModifyPlan(t, NewTicketFieldResource(), state, plan)
	if resp.Diagnostics.HasError() {
		t.Fatalf("ModifyPlan failed: %v", resp.Diagnostics)
	}
	warn := fieldWarnings(resp.Diagnostics)
	if !strings.Contains(warn, `Options will be removed from ticket field "Plan"`) ||
		!strings.Contains(warn, `"bronze", "gold"`) || !strings.Contains(warn, "tickets and macros") {
		t.Errorf("want a warning naming the removed values, got:\n%s", warn)
	}
	var got ticketFieldModel
	out.Get(context.Background(), &got)
	if id := fieldOptionsFromList(got.CustomFieldOptions)[0].ID.ValueString(); id != "12" {
		t.Errorf("the kept option's planned ID is %q, want 12", id)
	}

	resp, _ = fieldModifyPlan(t, NewTicketFieldResource(), state, state)
	if len(resp.Diagnostics.Warnings()) != 0 {
		t.Errorf("no warning without removals, got %v", resp.Diagnostics)
	}
}

func TestFieldUserFieldModifyPlanWarnsRemovedOptions(t *testing.T) {
	model := func(opts ...fieldOption) fieldProfileModel {
		return fieldProfileModel{
			ID: types.StringValue("100"), Key: types.StringValue("plan"), Type: types.StringValue("dropdown"),
			Title: types.StringValue("Plan"), Description: types.StringValue(""), Active: types.BoolValue(true),
			RegexpForValidation: types.StringValue(""), Tag: types.StringValue(""),
			CustomFieldOptions:     fieldOptionsToList(opts, false),
			RelationshipTargetType: types.StringNull(), RelationshipFilter: types.StringNull(),
			System: types.BoolValue(false), Timeouts: fieldNullTimeouts(),
		}
	}
	state := model(fieldOpt("11", "Gold", "gold"), fieldOpt("12", "Silver", "silver"))
	plan := model(fieldOpt("", "Gold", "gold"))
	resp, _ := fieldModifyPlan(t, NewUserFieldResource(), state, plan)
	warn := fieldWarnings(resp.Diagnostics)
	if !strings.Contains(warn, `Options will be removed from user field "plan"`) || !strings.Contains(warn, `"silver"`) ||
		!strings.Contains(warn, "users") {
		t.Errorf("want a warning naming the removed value, got:\n%s", warn)
	}
}

func TestFieldFormKeepOrder(t *testing.T) {
	cond := func(parent int64, value string, kids ...int64) zendesk.TicketFormCondition {
		c := zendesk.TicketFormCondition{ParentFieldID: parent, Value: json.RawMessage(fmt.Sprintf("%q", value))}
		for _, k := range kids {
			c.ChildFields = append(c.ChildFields, zendesk.TicketFormChildField{ID: k})
		}
		return c
	}
	prior := fieldFormConditionsState([]zendesk.TicketFormCondition{cond(5, "b", 9, 7), cond(3, "a", 8)}, false)
	sorted := []zendesk.TicketFormCondition{cond(3, "a", 8), cond(5, "b", 7, 9)}
	got := fieldFormConditionsState(fieldFormKeepOrder(sorted, prior), false)
	if !got.Equal(prior) {
		t.Errorf("sorted conditions keep the prior order:\n got %s\nwant %s", got, prior)
	}
	changed := []zendesk.TicketFormCondition{cond(3, "a", 8), cond(5, "c", 7, 9)}
	if got := fieldFormKeepOrder(changed, prior); got[0].ParentFieldID != 3 {
		t.Errorf("different conditions keep Zendesk's order")
	}
}
