// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestRuleRestriction(t *testing.T) {
	ctx := context.Background()
	obj := func(groups []string, user types.String) types.Object {
		g := types.SetNull(types.StringType)
		if groups != nil {
			vals := make([]attr.Value, len(groups))
			for i, s := range groups {
				vals[i] = types.StringValue(s)
			}
			g = types.SetValueMust(types.StringType, vals)
		}
		return types.ObjectValueMust(ruleRestrictionAttrTypes, map[string]attr.Value{"group_ids": g, "user_id": user})
	}
	cases := []struct {
		name string
		in   types.Object
		want string
		sent bool
	}{
		{"unknown", types.ObjectUnknown(ruleRestrictionAttrTypes), "null", false},
		{"null", types.ObjectNull(ruleRestrictionAttrTypes), "null", false},
		{"everyone", obj(nil, types.StringNull()), "null", true},
		{"groups sorted", obj([]string{"30", "4"}, types.StringNull()), `{"id":4,"ids":[4,30],"type":"Group"}`, true},
		{"user", obj(nil, types.StringValue("7")), `{"id":7,"type":"User"}`, true},
	}
	for _, c := range cases {
		var diags diag.Diagnostics
		got, sent := ruleRestrictionBody(ctx, c.in, &diags)
		if diags.HasError() || sent != c.sent || ruleJSON(got) != c.want {
			t.Errorf("%s: got %s %t %v, want %s %t", c.name, ruleJSON(got), sent, diags, c.want, c.sent)
		}
	}

	reads := []struct {
		in   string
		want types.Object
	}{
		{`null`, obj(nil, types.StringNull())},
		{`{}`, obj(nil, types.StringNull())},
		{`{"type":"Group","id":4}`, obj([]string{"4"}, types.StringNull())},
		{`{"type":"Group","id":4,"ids":[30,4]}`, obj([]string{"4", "30"}, types.StringNull())},
		{`{"type":"User","id":"7"}`, obj(nil, types.StringValue("7"))},
	}
	for _, c := range reads {
		var m zendesk.Macro
		if err := json.Unmarshal([]byte(`{"restriction":`+c.in+`}`), &m); err != nil {
			t.Fatal(err)
		}
		if got := ruleRestrictionFromAPI(m.Restriction); !got.Equal(c.want) {
			t.Errorf("%s: got %s, want %s", c.in, got, c.want)
		}
	}
}

func TestRuleMacroActionsFromAPI(t *testing.T) {
	if got := ruleMacroActionsFromAPI(nil, nil, false); got != nil {
		t.Errorf("no actions, no prior: %#v", got)
	}
	if got := ruleMacroActionsFromAPI(nil, []ruleMacroActionModel{}, true); got == nil || len(got) != 0 {
		t.Errorf("no actions, empty prior: %#v", got)
	}
	api := []zendesk.RuleAction{
		{Field: "comment_value", Value: json.RawMessage(`["channel:all","Hi"]`)},
		{Field: "custom_fields_9", Value: json.RawMessage(`true`)},
	}
	got := ruleMacroActionsFromAPI(api, nil, false)
	if len(got) != 2 || ruleStrs(got[0].Values) != "[channel:all,Hi]" || ruleStr(got[1].CustomFieldID) != "9" ||
		ruleStr(got[1].Value) != "true" {
		t.Errorf("mapped %#v", got)
	}
	// A one-element list stays a list when configured as one.
	prior := []ruleMacroActionModel{{Field: types.StringValue("set_tags"), CustomFieldID: types.StringNull(),
		Value: types.StringNull(), Values: ruleStringList([]string{"vip"})}}
	got = ruleMacroActionsFromAPI([]zendesk.RuleAction{{Field: "set_tags", Value: json.RawMessage(`"vip"`)}}, prior, true)
	if len(got) != 1 || ruleStrs(got[0].Values) != "[vip]" || !got[0].Value.IsNull() {
		t.Errorf("kept form %#v", got)
	}
}

// ruleSeedGroup adds a group to the fake and returns its ID.
func ruleSeedGroup(e *testEnv, name string) string {
	return e.Fake.Seed("groups", fake.Object{"name": name, "description": "", "is_public": true, "default": false, "deleted": false})
}

func TestAccMacro_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 1
	title := e.name("more-info")
	fieldID := ruleSeedTicketField(e, e.name("reason"))
	support := fake.IDString(fake.DefaultGroupID)
	tier2 := ruleSeedGroup(e, e.name("tier2"))
	agent := fake.IDString(fake.AgentUserID)
	var id string
	simple := func(extra string) string {
		return e.config(`
resource "zendesk_macro" "test" {
  title = "%[1]s-v2"
  %[2]s
  actions = [
    { field = "status", value = "open" },
    { field = "set_tags", value = "needs_info" },
  ]
}`, title, extra)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_macro" "test" {
  title       = %[1]q
  description = "Asks the requester for more detail"
  restriction = { group_ids = [%[2]q, %[3]q] }

  actions = [
    { field = "status", value = "pending" },
    { field = "comment_value", values = ["channel:all", "Could you send us a screenshot?"] },
    { field = "comment_mode_is_public", value = "true" },
    { custom_field_id = %[4]q, value = "needs_info" },
  ]
}`, title, tier2, support, fieldID),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_macro.test", &id),
					resource.TestCheckResourceAttr("zendesk_macro.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_macro.test", "restriction.group_ids.#", "2"),
					resource.TestCheckNoResourceAttr("zendesk_macro.test", "restriction.user_id"),
					e.fakeEquals("macros", &id, "description", "Asks the requester for more detail"),
					e.checkFake("macros", &id, func(o fake.Object) error {
						want := fmt.Sprintf(`{"id":%s,"ids":[%s,%s],"type":"Group"}`, support, support, tier2)
						if got := ruleJSON(o["restriction"]); got != want {
							return fmt.Errorf("restriction is %s, want %s", got, want)
						}
						want = fmt.Sprintf(`[{"field":"status","value":"pending"},`+
							`{"field":"comment_value","value":["channel:all","Could you send us a screenshot?"]},`+
							`{"field":"comment_mode_is_public","value":"true"},{"field":"custom_fields_%s","value":"needs_info"}]`, fieldID)
						if got := ruleJSON(o["actions"]); got != want {
							return fmt.Errorf("actions are %s, want %s", got, want)
						}
						return nil
					}),
				),
			},
			importStep("zendesk_macro.test"),
			importByStep("zendesk_macro.test", title),
			{
				// Actions are always sent complete.
				Config: simple(fmt.Sprintf(`restriction = { user_id = %q }`, agent)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_macro.test", "restriction.user_id", agent),
					resource.TestCheckNoResourceAttr("zendesk_macro.test", "restriction.group_ids"),
					e.fakeEquals("macros", &id, "title", title+"-v2"),
					e.checkFake("macros", &id, func(o fake.Object) error {
						if got, want := ruleJSON(o["restriction"]), fmt.Sprintf(`{"id":%s,"type":"User"}`, agent); got != want {
							return fmt.Errorf("restriction is %s, want %s", got, want)
						}
						if got := ruleJSON(o["actions"]); got != `[{"field":"status","value":"open"},{"field":"set_tags","value":"needs_info"}]` {
							return fmt.Errorf("actions are %s", got)
						}
						return nil
					}),
					func(*terraform.State) error {
						body, err := ruleLastBody(e, "PUT /api/v2/macros/{id}")
						if err != nil {
							return err
						}
						m, _ := body["macro"].(map[string]any)
						if _, ok := m["position"]; ok {
							return fmt.Errorf("the update sent a position: %s", ruleJSON(body))
						}
						return nil
					},
				),
			},
			{
				// Omitted attributes keep the values Zendesk has.
				PreConfig: func() {
					e.Fake.Mutate("macros", id, func(o fake.Object) {
						o["description"] = "changed in the UI"
						o["active"] = false
						o["restriction"] = fake.Object{"type": "Group", "id": fake.DefaultGroupID, "ids": []any{fake.DefaultGroupID}}
					})
				},
				Config: simple(""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_macro.test", "description", "changed in the UI"),
					resource.TestCheckResourceAttr("zendesk_macro.test", "restriction.group_ids.0", support),
				),
			},
			{
				// "", false and an empty restriction reach Zendesk.
				Config: simple(`
  description = ""
  active      = false
  restriction = {}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_macro.test", "description", ""),
					resource.TestCheckResourceAttr("zendesk_macro.test", "active", "false"),
					resource.TestCheckNoResourceAttr("zendesk_macro.test", "restriction.group_ids"),
					resource.TestCheckNoResourceAttr("zendesk_macro.test", "restriction.user_id"),
					e.fakeEquals("macros", &id, "description", ""),
					e.fakeEquals("macros", &id, "active", false),
					e.checkFake("macros", &id, func(o fake.Object) error {
						if o["restriction"] != nil {
							return fmt.Errorf("restriction is %s, want null", ruleJSON(o["restriction"]))
						}
						return nil
					}),
				),
			},
			importStep("zendesk_macro.test"),
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("macros", id); ok {
				return fmt.Errorf("macro %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccMacro_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_macro" "test" {
  title   = %q
  actions = [{ field = "assignee_id", value = "current_user" }]
}`, title)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_macro.test", &id),
					resource.TestCheckResourceAttr("zendesk_macro.test", "description", ""),
					resource.TestCheckNoResourceAttr("zendesk_macro.test", "restriction.group_ids"),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("macros", id, func(o fake.Object) {
						o["raw_title"] = "changed in the UI"
						o["title"] = "changed in the UI"
						o["actions"] = []any{fake.Object{"field": "status", "value": "solved"}}
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_macro.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("macros", &id, "title", title),
					e.checkFake("macros", &id, func(o fake.Object) error {
						if got := ruleJSON(o["actions"]); got != `[{"field":"assignee_id","value":"current_user"}]` {
							return fmt.Errorf("actions are %s", got)
						}
						return nil
					}),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("macros", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_macro.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// Zendesk may return restrictions, descriptions and values in other,
// equivalent forms, and lists without actions; none of them is a diff.
func TestAccMacro_responseForms(t *testing.T) {
	e := newTestEnv(t)
	q := &e.Fake.Quirks.Rules
	q.MacroRestrictionEmptyObject = true
	q.MacroRestrictionSingleID = true
	q.MacroEmptyDescriptionNull = true
	q.MacroBooleanValues = true
	q.MacroListOmitsActions = true
	title := e.name("forms")
	cfg := func(restriction string) string {
		return e.config(`
resource "zendesk_macro" "test" {
  title       = %q
  description = ""
  restriction = %s
  actions     = [{ field = "comment_mode_is_public", value = "false" }, { field = "set_tags", values = ["vip"] }]
}`, title, restriction)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(fmt.Sprintf(`{ group_ids = [%q] }`, fake.IDString(fake.DefaultGroupID)))},
			importStep("zendesk_macro.test"),
			{
				Config: cfg(`{}`),
				Check: func(*terraform.State) error {
					if n := e.Fake.CallCount("GET /api/v2/macros/{id}"); n == 0 {
						return fmt.Errorf("a list without actions wasn't followed by a direct read")
					}
					return nil
				},
			},
		},
	})
}

func TestAccMacro_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(restriction, actions string) string {
		return e.config(`
resource "zendesk_macro" "test" {
  title       = "invalid"
  restriction = %s
  actions     = %s
}`, restriction, actions)
	}
	okActions := `[{ field = "status", value = "open" }]`
	steps := []struct{ restriction, actions, err string }{
		{`{}`, `[{ field = "notification_user", values = ["requester_id", "s", "b"] }]`, `(?s)Not a macro action.*for\s+triggers\s+and\s+automations`},
		{`{}`, `[{ field = "notification_webhook", webhook_id = "01J", body = "{}" }]`, `notification_webhook\s+is\s+for\s+triggers`},
		{`{ group_ids = ["1"], user_id = "2" }`, okActions, `Invalid Attribute Combination`},
		{`{ group_ids = [] }`, okActions, `set must contain at least 1`},
		{`{ group_ids = ["support"] }`, okActions, `must be a numeric group ID`},
		{`{ user_id = "me" }`, okActions, `must be a numeric user ID`},
		{`{}`, `[]`, `list must contain at least 1`},
		{`{}`, `[{ field = "custom_fields_1", value = "x" }]`, `Use custom_field_id for custom ticket fields`},
		{`{}`, `[{ field = "status", value = "open", values = ["open"] }]`, `Conflicting value and values`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.restriction, s.actions), ExpectError: regexp.MustCompile(s.err)})
	}
	e.test(resource.TestCase{Steps: ts})
}

func TestAccMacro_rejectedByZendesk(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(restriction, actions string) string {
		return e.config(`
resource "zendesk_macro" "test" {
  title       = %q
  restriction = %s
  actions     = %s
}`, e.name("rejected"), restriction, actions)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      cfg(`{ group_ids = ["1"] }`, `[{ field = "status", value = "open" }]`),
				ExpectError: regexp.MustCompile(`(?s)Zendesk rejected the macro.*group\s+1\s+doesn't\s+exist`),
			},
			{
				Config:      cfg(`{}`, `[{ field = "tweet_requester", value = "Thanks!" }]`),
				ExpectError: regexp.MustCompile(`tweet_requester\s+is\s+not\s+available\s+in\s+macros`),
			},
		},
	})
}

func TestAccMacro_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/macros", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_macro" "test" {
  title   = %q
  actions = [{ field = "status", value = "solved" }]
}`, title),
		Check: func(*terraform.State) error {
			n := 0
			for _, m := range e.Fake.Objects("macros") {
				if m["title"] == title {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d macros titled %q, want 1", n, title)
			}
			if n := e.Fake.CallCount("POST /api/v2/macros"); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			return nil
		},
	}}})
}
