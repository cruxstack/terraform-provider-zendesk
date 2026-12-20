// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestRuleAutomationMissing(t *testing.T) {
	cases := []struct {
		fields             []string
		noTime, noProperty bool
	}{
		{nil, true, true},
		{[]string{"status"}, true, false},
		{[]string{"PENDING"}, false, true},
		{[]string{"priority", "custom_fields_1", "HOLD", "custom_status_id"}, false, false},
		{[]string{"pending", "Status"}, true, true},
	}
	for _, c := range cases {
		noTime, noProperty := ruleAutomationMissing(c.fields)
		if noTime != c.noTime || noProperty != c.noProperty {
			t.Errorf("%v: got %t %t, want %t %t", c.fields, noTime, noProperty, c.noTime, c.noProperty)
		}
	}
}

func TestRuleConditionFields(t *testing.T) {
	objType := types.ObjectType{AttrTypes: map[string]attr.Type{"field": types.StringType, "custom_field_id": types.StringType}}
	cond := func(field, cf types.String) attr.Value {
		return types.ObjectValueMust(objType.AttrTypes, map[string]attr.Value{"field": field, "custom_field_id": cf})
	}
	list := func(items ...attr.Value) types.List { return types.ListValueMust(objType, items) }
	cases := []struct {
		name     string
		in       attr.Value
		want     string
		complete bool
	}{
		{"null list", types.ListNull(objType), "", true},
		{"unknown list", types.ListUnknown(objType), "", false},
		{"known", list(cond(types.StringValue("NEW"), types.StringNull()), cond(types.StringNull(), types.StringValue("7"))),
			"NEW,custom_fields_7", true},
		{"unknown custom field", list(cond(types.StringNull(), types.StringUnknown())), "custom_fields_", true},
		{"unknown field", list(cond(types.StringUnknown(), types.StringNull())), "", false},
		{"unknown condition", list(types.ObjectUnknown(objType.AttrTypes)), "", false},
	}
	for _, c := range cases {
		fields, complete := ruleConditionFields(c.in)
		got := ""
		for i, f := range fields {
			if i > 0 {
				got += ","
			}
			got += f
		}
		if complete != c.complete || (complete && got != c.want) {
			t.Errorf("%s: got %q %t, want %q %t", c.name, got, complete, c.want, c.complete)
		}
	}
}

// ruleAutomationConfig is an automation that chases pending tickets once,
// tagging them so it stops matching.
func ruleAutomationConfig(e *testEnv, title, extra string) string {
	return e.config(`
resource "zendesk_automation" "test" {
  title = %q
  %s
  conditions = {
    all = [
      { field = "status", operator = "is", value = "pending" },
      { field = "PENDING", operator = "greater_than", value = "48" },
      { field = "current_tags", operator = "not_includes", value = "chased" },
    ]
  }
  actions = [{ field = "current_tags", value = "chased" }]
}`, title, extra)
}

func TestAccAutomation_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	title := e.name("chase")
	fieldID := ruleSeedTicketField(e, e.name("tier"))
	hookID := ruleSeedWebhook(e, e.name("hook"))
	groupID := fake.IDString(fake.DefaultGroupID)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_automation" "test" {
  title = %[1]q

  conditions = {
    all = [
      { field = "status", operator = "is", value = "pending" },
      { field = "PENDING", operator = "greater_than", value = "48" },
      { field = "current_tags", operator = "not_includes", value = "chased" },
      { custom_field_id = %[2]q, operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "priority", operator = "is", value = "high" },
      { field = "priority", operator = "is", value = "urgent" },
    ]
  }

  actions = [
    { field = "current_tags", value = "chased" },
    { field = "group_id", value = %[3]q },
    { field = "notification_user", values = ["requester_id", "Still there?", "We're waiting for your reply."] },
    {
      field      = "notification_webhook"
      webhook_id = %[4]q
      body       = jsonencode({ ticket = "{{ticket.id}}" })
    },
    { custom_field_id = %[2]q, value = "chased" },
  ]
}`, title, fieldID, groupID, hookID),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_automation.test", &id),
					resource.TestCheckResourceAttr("zendesk_automation.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_automation.test", "default", "false"),
					resource.TestCheckResourceAttr("zendesk_automation.test", "conditions.all.3.custom_field_id", fieldID),
					resource.TestCheckResourceAttr("zendesk_automation.test", "actions.3.webhook_id", hookID),
					e.checkFake("automations", &id, func(o fake.Object) error {
						checks := []struct {
							list string
							i    int
							want map[string]any
						}{
							{"all", 1, map[string]any{"field": "PENDING", "operator": "greater_than", "value": "48"}},
							{"all", 3, map[string]any{"field": "custom_fields_" + fieldID, "operator": "is", "value": "enterprise"}},
							{"any", 1, map[string]any{"field": "priority", "operator": "is", "value": "urgent"}},
							{"actions", 1, map[string]any{"field": "group_id", "value": groupID}},
							{"actions", 3, map[string]any{"field": "notification_webhook", "value": []any{hookID, `{"ticket":"{{ticket.id}}"}`}}},
							{"actions", 4, map[string]any{"field": "custom_fields_" + fieldID, "value": "chased"}},
						}
						for _, c := range checks {
							if got := ruleFakeItem(o, c.list, c.i); ruleJSON(got) != ruleJSON(c.want) {
								return fmt.Errorf("%s[%d] is %s, want %s", c.list, c.i, ruleJSON(got), ruleJSON(c.want))
							}
						}
						return nil
					}),
				),
			},
			importStep("zendesk_automation.test"),
			importByStep("zendesk_automation.test", title),
			{
				// Conditions and actions are always sent together, complete.
				Config: ruleAutomationConfig(e, title+"-v2", "active = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("automations", &id, "title", title+"-v2"),
					e.checkFake("automations", &id, func(o fake.Object) error {
						if got := ruleJSON(o["actions"]); got != `[{"field":"current_tags","value":"chased"}]` {
							return fmt.Errorf("actions are %s", got)
						}
						if c, _ := o["conditions"].(map[string]any); len(ruleList(c["all"])) != 3 || len(ruleList(c["any"])) != 0 {
							return fmt.Errorf("conditions are %s", ruleJSON(o["conditions"]))
						}
						return nil
					}),
					func(*terraform.State) error {
						body, err := ruleLastBody(e, "PUT /api/v2/automations/{id}")
						if err != nil {
							return err
						}
						a, _ := body["automation"].(map[string]any)
						if _, ok := a["actions"]; !ok {
							return fmt.Errorf("the update didn't send actions: %s", ruleJSON(body))
						}
						_, all := a["all"]
						_, anyOf := a["any"]
						if !all || !anyOf {
							return fmt.Errorf("the update didn't send all and any: %s", ruleJSON(body))
						}
						if _, ok := a["position"]; ok {
							return fmt.Errorf("the update sent a position: %s", ruleJSON(body))
						}
						return nil
					},
				),
			},
			{
				// Omitted, active keeps the value Zendesk has.
				PreConfig: func() { e.Fake.Mutate("automations", id, func(o fake.Object) { o["active"] = false }) },
				Config:    ruleAutomationConfig(e, title+"-v2", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr("zendesk_automation.test", "active", "false"),
			},
			{
				// "" and false reach Zendesk.
				Config: e.config(`
resource "zendesk_automation" "test" {
  title  = "%[1]s-v2"
  active = true
  conditions = {
    all = [
      { field = "status", operator = "is", value = "pending" },
      { field = "PENDING", operator = "greater_than", value = "48" },
      { field = "current_tags", operator = "not_includes", value = "chased" },
    ]
    any = []
  }
  actions = [{ field = "current_tags", value = "chased" }, { field = "group_id", value = "" }]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_automation.test", "conditions.any.#", "0"),
					resource.TestCheckResourceAttr("zendesk_automation.test", "actions.1.value", ""),
					e.fakeEquals("automations", &id, "active", true),
					e.checkFake("automations", &id, func(o fake.Object) error {
						if got := ruleJSON(ruleFakeItem(o, "actions", 1)); got != `{"field":"group_id","value":""}` {
							return fmt.Errorf("actions[1] is %s", got)
						}
						return nil
					}),
				),
			},
			{
				Config: ruleAutomationConfig(e, title+"-v2", "active = false"),
				Check:  e.fakeEquals("automations", &id, "active", false),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("automations", id); ok {
				return fmt.Errorf("automation %s was not deleted", id)
			}
			return nil
		},
	})
}

// A new automation can start inactive; changes made in Zendesk are drift,
// and a deleted automation is created again.
func TestAccAutomation_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id string
	cfg := ruleAutomationConfig(e, title, "active = false")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_automation.test", &id),
					e.fakeEquals("automations", &id, "active", false),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("automations", id, func(o fake.Object) {
						o["raw_title"] = "changed in the UI"
						o["title"] = "changed in the UI"
						o["actions"] = []any{fake.Object{"field": "current_tags", "value": "chased ui"}}
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_automation.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("automations", &id, "title", title),
					e.checkFake("automations", &id, func(o fake.Object) error {
						if got := ruleJSON(o["actions"]); got != `[{"field":"current_tags","value":"chased"}]` {
							return fmt.Errorf("actions are %s", got)
						}
						return nil
					}),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("automations", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_automation.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccAutomation_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(title, conditions, actions string) string {
		return e.config(`
resource "zendesk_automation" "test" {
  title      = %q
  conditions = %s
  actions    = %s
}`, title, conditions, actions)
	}
	okConditions := `{ all = [{ field = "status", operator = "is", value = "pending" }, { field = "PENDING", operator = "is", value = "24" }] }`
	okActions := `[{ field = "priority", value = "high" }]`
	steps := []struct{ title, conditions, actions, err string }{
		{"x", `{
  all = [{ field = "status", operator = "is", value = "pending" }, { field = "PENDING", operator = "is", value = "24" }]
  any = [{ field = "updated_at", operator = "greater_than", value = "2" }]
}`, okActions, `(?s)Time-based condition in any.*updated_at is a time-based condition`},
		{"x", `{ all = [{ field = "status", operator = "is", value = "pending" }] }`, okActions, `Missing time-based condition`},
		{"x", `{ all = [{ field = "PENDING", operator = "is", value = "24" }] }`, okActions, `Missing ticket condition`},
		{"x", `{}`, okActions, `(?s)Missing time-based condition.*Missing ticket condition`},
		{"x", okConditions, `[]`, `list must contain at least 1`},
		{"x", `{ all = [{ field = "custom_fields_1", operator = "is", value = "x" }] }`, okActions, `Use custom_field_id for custom ticket fields`},
		{"x", okConditions, `[{ field = "notification_user", value = "requester_id" }]`, `Use values for notification_user`},
		{"", okConditions, okActions, `string length must be at least 1`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.title, s.conditions, s.actions), ExpectError: regexp.MustCompile(s.err)})
	}
	e.test(resource.TestCase{Steps: ts})
}

// Conditions not known at plan time are left for Zendesk to check.
func TestAccAutomation_unknownFieldDefersChecks(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_group" "test" {
  name = %q
}

resource "zendesk_automation" "test" {
  title = %q
  conditions = {
    all = [
      { field = "group_id", operator = "is", value = zendesk_group.test.id },
      { field = zendesk_group.test.id == "" ? "status" : "NEW", operator = "is", value = "24" },
    ]
  }
  actions = [{ field = "priority", value = "high" }]
}`, e.name("group"), e.name("deferred")),
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("zendesk_automation.test", "conditions.all.1.field", "NEW"),
			resource.TestCheckResourceAttrPair("zendesk_automation.test", "conditions.all.0.value", "zendesk_group.test", "id"),
		),
	}}})
}

// Rules Zendesk checks itself are reported with a hint.
func TestAccAutomation_rejectedByZendesk(t *testing.T) {
	e := newTestEnv(t)
	conditions := fake.Object{"all": []any{
		fake.Object{"field": "status", "operator": "is", "value": "open"},
		fake.Object{"field": "OPEN", "operator": "is", "value": "72"},
	}, "any": []any{}}
	e.Fake.Seed("automations", fake.Object{
		"title": e.name("original"), "raw_title": e.name("original"), "active": true, "default": false, "position": 10,
		"conditions": conditions, "actions": []any{fake.Object{"field": "priority", "value": "high"}},
	})
	cfg := func(conditions, actions string) string {
		return e.config(`
resource "zendesk_automation" "test" {
  title      = %q
  conditions = %s
  actions    = %s
}`, e.name("rejected"), conditions, actions)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg(`{ all = [{ field = "status", operator = "is", value = "pending" }, { field = "PENDING", operator = "greater_than", value = "24" }] }`,
					`[{ field = "priority", value = "high" }]`),
				ExpectError: regexp.MustCompile(`(?s)Zendesk rejected the automation.*nullifies\s+at\s+least\s+one\s+of\s+the\s+conditions`),
			},
			{
				Config: cfg(`{ all = [{ field = "status", operator = "is", value = "open" }, { field = "OPEN", operator = "is", value = "72" }] }`,
					`[{ field = "priority", value = "high" }]`),
				ExpectError: regexp.MustCompile(`same\s+conditions\s+and\s+actions\s+already\s+exists`),
			},
		},
	})
}

// A default automation Zendesk won't delete or change is adopted, refuses
// changes with a hint, and is only removed from state on destroy.
func TestAccAutomation_lockedDefault(t *testing.T) {
	e := newTestEnv(t)
	var id string
	cfg := func(title string) string {
		return e.config(`
import {
  to = zendesk_automation.close
  id = %q
}

resource "zendesk_automation" "close" {
  title = %q
  conditions = {
    all = [
      { field = "status", operator = "is", value = "solved" },
      { field = "SOLVED", operator = "greater_than", value = "96" },
    ]
  }
  actions = [{ field = "status", value = "closed" }]
}`, fake.CloseTicketAutomationTitle, title)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg(fake.CloseTicketAutomationTitle),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_automation.close", plancheck.ResourceActionNoop)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_automation.close", &id),
					resource.TestCheckResourceAttr("zendesk_automation.close", "default", "true"),
				),
			},
			{
				PreConfig:   func() { e.Fake.Quirks.Rules.AutomationDefaultsLocked = true },
				Config:      cfg("Close solved tickets"),
				ExpectError: regexp.MustCompile(`(?s)restricts changes to some of its default automations.*HTTP 403`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("automations", id); !ok {
				return fmt.Errorf("default automation %s was deleted", id)
			}
			return nil
		},
	})
}

// Hours and IDs that come back as numbers aren't a diff.
func TestAccAutomation_numericValues(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Rules.AutomationNumericValues = true
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_automation" "test" {
  title = %q
  conditions = {
    all = [
      { field = "group_id", operator = "is", value = %q },
      { field = "NEW", operator = "is", value = "24" },
    ]
  }
  actions = [{ field = "priority", value = "high" }]
}`, e.name("numeric"), fake.IDString(fake.DefaultGroupID)),
			},
			importStep("zendesk_automation.test"),
		},
	})
}

func TestAccAutomation_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/automations", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: ruleAutomationConfig(e, title, ""),
		Check: func(*terraform.State) error {
			n := 0
			for _, a := range e.Fake.Objects("automations") {
				if a["title"] == title {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d automations titled %q, want 1", n, title)
			}
			if n := e.Fake.CallCount("POST /api/v2/automations"); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			return nil
		},
	}}})
}

func ruleList(v any) []any {
	l, _ := v.([]any)
	return l
}
