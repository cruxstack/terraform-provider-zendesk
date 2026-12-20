// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// ruleTriggerDeps are a category and a webhook for trigger tests.
func ruleTriggerDeps(e *testEnv) string {
	return fmt.Sprintf(`
resource "zendesk_trigger_category" "test" {
  name = %q
}

resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["conditional_ticket_events"]
}
`, e.name("cat"), e.name("hook"))
}

// ruleFakeItem returns conditions.<list>[i] or actions[i] of a faked
// trigger.
func ruleFakeItem(o fake.Object, list string, i int) map[string]any {
	var items []any
	if list == "actions" {
		items, _ = o["actions"].([]any)
	} else {
		c, _ := o["conditions"].(map[string]any)
		items, _ = c[list].([]any)
	}
	if i >= len(items) {
		return nil
	}
	m, _ := items[i].(map[string]any)
	return m
}

func TestAccTrigger_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	title := e.name("escalate")
	fieldID := ruleSeedTicketField(e, e.name("plan"))
	groupID := fake.IDString(fake.DefaultGroupID)
	var id, catID, hookID string
	full := e.config(ruleTriggerDeps(e)+`
resource "zendesk_trigger" "test" {
  title       = %[1]q
  description = "Escalates urgent tickets"
  category_id = zendesk_trigger_category.test.id

  conditions = {
    all = [
      { field = "update_type", value = "Create" },
      { field = "priority", operator = "is", value = "urgent" },
      { custom_field_id = %[2]q, operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "current_tags", operator = "includes", value = "vip escalate" },
      { field = "custom_status_id", operator = "includes", values = ["1001", "1002"] },
      { field = "assignee_id", operator = "changed" },
    ]
  }

  actions = [
    { field = "group_id", value = %[3]q },
    { field = "current_tags", value = "tier_2" },
    { field = "notification_user", values = ["requester_id", "We're on it", "Ticket {{ticket.id}} was escalated."] },
    {
      field      = "notification_webhook"
      webhook_id = zendesk_webhook.test.id
      body       = jsonencode({ ticket_id = "{{ticket.id}}", priority = "{{ticket.priority}}" })
    },
    { custom_field_id = %[2]q, value = "enterprise" },
  ]
}`, title, fieldID, groupID)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: full,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_trigger.test", &id),
					captureID("zendesk_trigger_category.test", &catID),
					captureID("zendesk_webhook.test", &hookID),
					resource.TestCheckResourceAttrPair("zendesk_trigger.test", "category_id", "zendesk_trigger_category.test", "id"),
					resource.TestCheckResourceAttrPair("zendesk_trigger.test", "actions.3.webhook_id", "zendesk_webhook.test", "id"),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "conditions.all.2.custom_field_id", fieldID),
					resource.TestCheckNoResourceAttr("zendesk_trigger.test", "conditions.all.0.operator"),
					e.fakeEquals("triggers", &id, "description", "Escalates urgent tickets"),
					e.checkFake("triggers", &id, func(o fake.Object) error {
						if got := fake.IDString(o["category_id"]); got != catID {
							return fmt.Errorf("category_id is %s, want %s", got, catID)
						}
						checks := []struct {
							list string
							i    int
							want map[string]any
						}{
							{"all", 0, map[string]any{"field": "update_type", "value": "Create"}},
							{"all", 2, map[string]any{"field": "custom_fields_" + fieldID, "operator": "is", "value": "enterprise"}},
							{"any", 1, map[string]any{"field": "custom_status_id", "operator": "includes", "value": []any{"1001", "1002"}}},
							{"any", 2, map[string]any{"field": "assignee_id", "operator": "changed"}},
							// Values are strings, IDs included.
							{"actions", 0, map[string]any{"field": "group_id", "value": groupID}},
							{"actions", 3, map[string]any{"field": "notification_webhook", "value": []any{
								hookID, `{"priority":"{{ticket.priority}}","ticket_id":"{{ticket.id}}"}`,
							}}},
							{"actions", 4, map[string]any{"field": "custom_fields_" + fieldID, "value": "enterprise"}},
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
			importStep("zendesk_trigger.test"),
			importByStep("zendesk_trigger.test", title),
			{
				// Conditions and actions are always sent together, complete.
				Config: e.config(ruleTriggerDeps(e)+`
resource "zendesk_trigger" "test" {
  title       = "%[1]s-v2"
  description = "Escalates urgent tickets"
  category_id = zendesk_trigger_category.test.id
  conditions  = { all = [{ field = "priority", operator = "is", value = "high" }] }
  actions     = [{ field = "current_tags", value = "tier_2" }]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("triggers", &id, "title", title+"-v2"),
					e.checkFake("triggers", &id, func(o fake.Object) error {
						want := `{"all":[{"field":"priority","operator":"is","value":"high"}],"any":[]}`
						if got := ruleJSON(o["conditions"]); got != want {
							return fmt.Errorf("conditions are %s, want %s", got, want)
						}
						return nil
					}),
					func(*terraform.State) error {
						body, err := ruleLastBody(e, "PUT /api/v2/triggers/{id}")
						if err != nil {
							return err
						}
						tr, _ := body["trigger"].(map[string]any)
						if _, ok := tr["actions"]; !ok {
							return fmt.Errorf("the update didn't send actions: %s", ruleJSON(body))
						}
						if _, ok := tr["position"]; ok {
							return fmt.Errorf("the update sent a position: %s", ruleJSON(body))
						}
						return nil
					},
				),
			},
			{
				// Omitted optional attributes keep Zendesk's values.
				Config: e.config(ruleTriggerDeps(e)+`
resource "zendesk_trigger" "test" {
  title      = "%[1]s-v2"
  conditions = { all = [{ field = "priority", operator = "is", value = "high" }] }
  actions    = [{ field = "current_tags", value = "tier_2" }]
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// "" and false reach Zendesk.
				Config: e.config(ruleTriggerDeps(e)+`
resource "zendesk_trigger" "test" {
  title       = "%[1]s-v2"
  description = ""
  active      = false
  conditions  = { all = [{ field = "priority", operator = "is", value = "high" }], any = [] }
  actions     = [{ field = "group_id", value = "" }]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_trigger.test", "active", "false"),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "conditions.any.#", "0"),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "actions.0.value", ""),
					e.fakeEquals("triggers", &id, "description", ""),
					e.fakeEquals("triggers", &id, "active", false),
					e.checkFake("triggers", &id, func(o fake.Object) error {
						if got := ruleJSON(ruleFakeItem(o, "actions", 0)); got != `{"field":"group_id","value":""}` {
							return fmt.Errorf("actions[0] is %s", got)
						}
						return nil
					}),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("triggers", id); ok {
				return fmt.Errorf("trigger %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccTrigger_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_trigger" "test" {
  title      = %q
  conditions = { all = [{ field = "priority", operator = "is", value = "urgent" }] }
  actions    = [{ field = "current_tags", value = "urgent" }]
}`, title)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_trigger.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("triggers", id, func(o fake.Object) {
						o["raw_title"] = "changed in the UI"
						o["title"] = "changed in the UI"
						o["actions"] = []any{fake.Object{"field": "priority", "value": "low"}}
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("triggers", &id, "title", title),
					e.checkFake("triggers", &id, func(o fake.Object) error {
						if got := ruleJSON(o["actions"]); got != `[{"field":"current_tags","value":"urgent"}]` {
							return fmt.Errorf("actions are %s", got)
						}
						return nil
					}),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("triggers", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// Without category_id a trigger lands in the default category; dynamic
// content in the title is kept as written.
func TestAccTrigger_defaultCategoryAndDynamicTitle(t *testing.T) {
	e := newTestEnv(t)
	title := "{{dc.vip_routing}} " + e.name("dc")
	defaultCat := ruleDefaultCategoryID(e)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_trigger" "test" {
  title      = %q
  conditions = {}
  actions    = [{ field = "priority", value = "high" }]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_trigger.test", &id),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "title", title),
					resource.TestCheckResourceAttr("zendesk_trigger.test", "category_id", defaultCat),
					e.fakeEquals("triggers", &id, "raw_title", title),
					e.fakeEquals("triggers", &id, "title", "vip_routing "+e.name("dc")),
				),
			},
			importStep("zendesk_trigger.test"),
			importByStep("zendesk_trigger.test", title),
		},
	})
}

// Zendesk may return values in other, equivalent forms; none of them is a
// diff.
func TestAccTrigger_responseForms(t *testing.T) {
	cases := []struct {
		name   string
		quirk  func(*fake.RuleQuirks)
		ignore []string
	}{
		{"numeric values", func(q *fake.RuleQuirks) { q.TriggerNumericValues = true }, nil},
		{"arrays unwrapped", func(q *fake.RuleQuirks) { q.TriggerArraysUnwrapped = true }, []string{"conditions.any.0.value"}},
		{"webhook body rewritten", func(q *fake.RuleQuirks) { q.TriggerWebhookBodyRewritten = true }, []string{"actions.1.body"}},
		{"list without category_id", func(q *fake.RuleQuirks) { q.TriggerListOmitsCategoryID = true }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newTestEnv(t)
			c.quirk(&e.Fake.Quirks.Rules)
			var id string
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: e.config(ruleTriggerDeps(e)+`
resource "zendesk_trigger" "test" {
  title       = %q
  category_id = zendesk_trigger_category.test.id
  conditions = {
    all = [{ field = "priority", operator = "is", value = "urgent" }]
    any = [{ field = "custom_status_id", operator = "includes", values = ["1001"] }]
  }
  actions = [
    { field = "group_id", value = %q },
    {
      field      = "notification_webhook"
      webhook_id = zendesk_webhook.test.id
      body       = <<-EOT
        { "ticket": "{{ticket.id}}",  "assignee": "{{ticket.assignee.name}}" }
      EOT
    },
  ]
}`, e.name("forms"), fake.IDString(fake.DefaultGroupID)),
						Check: captureID("zendesk_trigger.test", &id),
					},
					importStep("zendesk_trigger.test", c.ignore...),
				},
			})
		})
	}
}

func TestAccTrigger_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(conditions, actions string) string {
		return e.config(`
resource "zendesk_trigger" "test" {
  title      = "invalid"
  conditions = %s
  actions    = %s
}`, conditions, actions)
	}
	okConditions := `{ all = [{ field = "priority", operator = "is", value = "urgent" }] }`
	okActions := `[{ field = "priority", value = "high" }]`
	steps := []struct{ conditions, actions, err string }{
		{`{ all = [{ field = "priority", custom_field_id = "1", operator = "is", value = "x" }] }`, okActions, `Conflicting field and custom_field_id`},
		{`{ all = [{ operator = "is", value = "x" }] }`, okActions, `Missing field`},
		{`{ all = [{ field = "custom_fields_123", operator = "is", value = "x" }] }`, okActions, `Use custom_field_id for custom ticket fields`},
		{`{ all = [{ field = "has space", operator = "is", value = "x" }] }`, okActions, `Invalid field`},
		{`{ all = [{ custom_field_id = "abc", operator = "is", value = "x" }] }`, okActions, `Invalid custom_field_id`},
		{`{ all = [{ field = "priority", operator = "is", value = "x", values = ["y"] }] }`, okActions, `Conflicting value and values`},
		{`{ all = [{ field = "priority", operator = "Is", value = "x" }] }`, okActions, `Invalid operator`},
		{okConditions, `[{ field = "notification_webhook", webhook_id = "01J" }]`, `Missing body`},
		{okConditions, `[{ field = "notification_webhook", body = "{}" }]`, `Missing webhook_id`},
		{okConditions, `[{ field = "notification_webhook", webhook_id = "01J", body = "{}", value = "x" }]`, `Use webhook_id and body`},
		{okConditions, `[{ field = "priority", value = "high", webhook_id = "01J" }]`, `Unexpected webhook_id`},
		{okConditions, `[{ field = "notification_user", value = "requester_id" }]`, `Use values for notification_user`},
		{okConditions, `[]`, `list must contain at least 1`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.conditions, s.actions), ExpectError: regexp.MustCompile(s.err)})
	}
	ts = append(ts, resource.TestStep{
		Config: e.config(`
resource "zendesk_trigger" "test" {
  title       = "invalid"
  category_id = ""
  conditions  = {}
  actions     = [{ field = "priority", value = "high" }]
}`),
		ExpectError: regexp.MustCompile(`string length must be at least 1`),
	})
	e.test(resource.TestCase{Steps: ts})
}

// Zendesk validates the objects a trigger references.
func TestAccTrigger_rejectedByZendesk(t *testing.T) {
	e := newTestEnv(t)
	events := e.Fake.Seed("webhooks", fake.Object{
		"id": "01JEVENTS00000000000000001", "name": "events", "endpoint": "https://hooks.example.com/events",
		"http_method": "POST", "request_format": "json", "status": "active",
		"subscriptions": []any{"zen:event-type:user.deleted"},
	})
	cfg := func(action string) string {
		return e.config(`
resource "zendesk_trigger" "test" {
  title      = %q
  conditions = {}
  actions    = [%s]
}`, e.name("rejected"), action)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      cfg(`{ custom_field_id = "999", value = "x" }`),
				ExpectError: regexp.MustCompile(`(?s)Zendesk rejected the trigger.*Ticket field 999 doesn't exist`),
			},
			{
				Config:      cfg(`{ field = "group_id", value = "12345" }`),
				ExpectError: regexp.MustCompile(`Group 12345 doesn't exist`),
			},
			{
				Config:      cfg(fmt.Sprintf(`{ field = "notification_webhook", webhook_id = %q, body = "{}" }`, events)),
				ExpectError: regexp.MustCompile(`isn't\s+subscribed\s+to\s+conditional_ticket_events`),
			},
		},
	})
}

func TestAccTrigger_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/triggers", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_trigger" "test" {
  title      = %q
  conditions = { all = [{ field = "priority", operator = "is", value = "urgent" }] }
  actions    = [{ field = "current_tags", value = "once" }]
}`, title),
		Check: func(*terraform.State) error {
			n := 0
			for _, tr := range e.Fake.Objects("triggers") {
				if tr["title"] == title {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d triggers titled %q, want 1", n, title)
			}
			if n := e.Fake.CallCount("POST /api/v2/triggers"); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			return nil
		},
	}}})
}

// A standard trigger is adopted without changes, then deleted on destroy.
func TestAccTrigger_adoptStandard(t *testing.T) {
	e := newTestEnv(t)
	title := "Notify all agents of received request"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_trigger.std
  id = %[1]q
}

resource "zendesk_trigger" "std" {
  title      = %[1]q
  conditions = { all = [{ field = "update_type", value = "Create" }] }
  actions = [{
    field  = "notification_user"
    values = ["all_agents", "[{{ticket.account}}] {{ticket.title}}", "{{ticket.comments_formatted}}"]
  }]
}`, title),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger.std", plancheck.ResourceActionNoop)},
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_trigger.std", &id),
				resource.TestCheckResourceAttr("zendesk_trigger.std", "category_id", ruleDefaultCategoryID(e)),
				func(*terraform.State) error {
					if n := e.Fake.CallCount("PUT /api/v2/triggers/{id}"); n != 0 {
						return fmt.Errorf("%d updates sent while adopting, want 0", n)
					}
					return nil
				},
			),
		}},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("triggers", id); ok {
				return fmt.Errorf("trigger %s was not deleted", id)
			}
			return nil
		},
	})
}

// value and values that are both unknown at plan time may not conflict;
// the check waits for known values.
func TestAccTrigger_unknownValuesDeferConflicts(t *testing.T) {
	e := newTestEnv(t)
	var id string
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_group" "test" {
  name = %q
}

resource "zendesk_trigger" "test" {
  title      = %q
  conditions = {}
  actions = [{
    field  = "group_id"
    value  = zendesk_group.test.id
    values = zendesk_group.test.id == "" ? ["never"] : null
  }]
}`, e.name("group"), e.name("deferred")),
		Check: resource.ComposeAggregateTestCheckFunc(
			captureID("zendesk_trigger.test", &id),
			resource.TestCheckResourceAttrPair("zendesk_trigger.test", "actions.0.value", "zendesk_group.test", "id"),
			resource.TestCheckNoResourceAttr("zendesk_trigger.test", "actions.0.values"),
		),
	}}})
}

// With categories off, triggers have no category and ordering fails with
// a hint.
func TestAccTrigger_categoriesDisabled(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Rules.CategoriesDisabled = true
	trigger := fmt.Sprintf(`
resource "zendesk_trigger" "test" {
  title      = %q
  conditions = {}
  actions    = [{ field = "priority", value = "high" }]
}`, e.name("flat"))
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config("%s", trigger),
				Check:  resource.TestCheckNoResourceAttr("zendesk_trigger.test", "category_id"),
			},
			importStep("zendesk_trigger.test"),
			{
				Config: e.config(`%s

resource "zendesk_trigger_order" "test" {
  category_id = "1"
  trigger_ids = [zendesk_trigger.test.id]
}`, trigger),
				ExpectError: regexp.MustCompile(`(?s)aren't turned on.*TriggerCategoriesNotEnabled`),
			},
		},
	})
}
