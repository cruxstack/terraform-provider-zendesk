// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

const (
	viewSLACreateRoute = "POST /api/v2/slas/policies"
	viewSLAUpdateRoute = "PUT /api/v2/slas/policies/{id}"
)

func TestAccSLAPolicy_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	viewSeedSLAPolicy(e, e.name("other-1"), 1)
	viewSeedSLAPolicy(e, e.name("other-2"), 2)
	title := e.name("enterprise")
	fieldID := viewSeedTicketField(e, e.name("plan"))
	groupID := fake.IDString(fake.DefaultGroupID)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title       = %[1]q
  description = "Enterprise incidents"

  filter = {
    all = [
      { field = "type", operator = "is", value = "incident" },
      { field = "group_id", operator = "is", value = %[2]q },
      { custom_field_id = %[3]q, operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "via_id", operator = "is", value = "4" },
      { field = "current_tags", operator = "includes", value = "vip" },
    ]
  }

  policy_metrics = [
    { priority = "urgent", metric = "first_reply_time", target = 10, business_hours = false },
    { priority = "urgent", metric = "requester_wait_time", target = 120, business_hours = true },
    { priority = "low", metric = "first_reply_time", target = 480 },
  ]
}`, title, groupID, fieldID),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_sla_policy.test", &id),
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "filter.all.2.custom_field_id", fieldID),
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "policy_metrics.2.business_hours", "false"),
					e.fakeEquals("sla_policies", &id, "description", "Enterprise incidents"),
					e.fakeEquals("sla_policies", &id, "position", 3),
					viewFakeJSON(e, "sla_policies", &id, "filter.all",
						fmt.Sprintf(`[{"field":"type","operator":"is","value":"incident"},{"field":"group_id","operator":"is","value":"%s"},{"field":"custom_fields_%s","operator":"is","value":"enterprise"}]`, groupID, fieldID)),
					viewFakeJSON(e, "sla_policies", &id, "policy_metrics",
						`[{"business_hours":false,"metric":"first_reply_time","priority":"urgent","target":10,"target_in_seconds":600},`+
							`{"business_hours":true,"metric":"requester_wait_time","priority":"urgent","target":120,"target_in_seconds":7200},`+
							`{"business_hours":false,"metric":"first_reply_time","priority":"low","target":480,"target_in_seconds":28800}]`),
					func(*terraform.State) error {
						body, err := viewLastBody(e, viewSLACreateRoute)
						if err != nil {
							return err
						}
						p, _ := body["sla_policy"].(map[string]any)
						if _, ok := p["position"]; ok {
							return fmt.Errorf("the create sent a position: %s", viewJSON(body))
						}
						metrics, _ := p["policy_metrics"].([]any)
						if m, _ := metrics[2].(map[string]any); m == nil || m["business_hours"] != nil {
							return fmt.Errorf("the create sent business_hours that wasn't configured: %s", viewJSON(body))
						}
						return nil
					},
				),
			},
			importStep("zendesk_sla_policy.test"),
			importByStep("zendesk_sla_policy.test", title),
			{
				// Metrics are sent whole; a moved metric keeps its omitted
				// business_hours.
				Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title       = "%[1]s-v2"
  description = "Enterprise incidents"
  filter      = { all = [{ field = "type", operator = "is", value = "problem" }] }

  policy_metrics = [
    { priority = "normal", metric = "total_resolution_time", target = 2880 },
    { priority = "urgent", metric = "requester_wait_time", target = 90 },
  ]
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectKnownValue("zendesk_sla_policy.test",
						tfjsonpath.New("policy_metrics").AtSliceIndex(1).AtMapKey("business_hours"), knownvalue.Bool(true))},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("sla_policies", &id, "title", title+"-v2"),
					viewFakeJSON(e, "sla_policies", &id, "filter", `{"all":[{"field":"type","operator":"is","value":"problem"}],"any":[]}`),
					viewFakeJSON(e, "sla_policies", &id, "policy_metrics",
						`[{"business_hours":false,"metric":"total_resolution_time","priority":"normal","target":2880,"target_in_seconds":172800},`+
							`{"business_hours":true,"metric":"requester_wait_time","priority":"urgent","target":90,"target_in_seconds":5400}]`),
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "policy_metrics.0.business_hours", "false"),
				),
			},
			{
				// Omitted optional attributes keep Zendesk's values.
				Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title  = "%[1]s-v2"
  filter = { all = [{ field = "type", operator = "is", value = "problem" }] }

  policy_metrics = [
    { priority = "normal", metric = "total_resolution_time", target = 2880 },
    { priority = "urgent", metric = "requester_wait_time", target = 90 },
  ]
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// "" and false reach Zendesk; [] removes every target.
				Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title          = "%[1]s-v2"
  description    = ""
  filter         = { all = [{ field = "group_id", operator = "is", value = "" }], any = [] }
  policy_metrics = []
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "filter.any.#", "0"),
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "filter.all.0.value", ""),
					resource.TestCheckResourceAttr("zendesk_sla_policy.test", "policy_metrics.#", "0"),
					e.fakeEquals("sla_policies", &id, "description", ""),
					viewFakeJSON(e, "sla_policies", &id, "policy_metrics", `[]`),
					viewFakeJSON(e, "sla_policies", &id, "filter.all", `[{"field":"group_id","operator":"is","value":""}]`),
				),
			},
			{
				Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title          = "%[1]s-v2"
  description    = ""
  filter         = {}
  policy_metrics = [{ priority = "high", metric = "next_reply_time", target = 60, business_hours = false }]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					viewFakeJSON(e, "sla_policies", &id, "filter", `{"all":[],"any":[]}`),
					viewFakeJSON(e, "sla_policies", &id, "policy_metrics",
						`[{"business_hours":false,"metric":"next_reply_time","priority":"high","target":60,"target_in_seconds":3600}]`),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("sla_policies", id); ok {
				return fmt.Errorf("SLA policy %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccSLAPolicy_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_sla_policy" "test" {
  title          = %q
  filter         = { all = [{ field = "type", operator = "is", value = "incident" }] }
  policy_metrics = [{ priority = "urgent", metric = "first_reply_time", target = 10, business_hours = false }]
}`, title)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_sla_policy.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("sla_policies", id, func(o fake.Object) {
						o["title"] = "changed in the UI"
						o["policy_metrics"] = []any{fake.Object{"priority": "urgent", "metric": "first_reply_time",
							"target": int64(30), "target_in_seconds": int64(1800), "business_hours": true}}
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_sla_policy.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("sla_policies", &id, "title", title),
					viewFakeJSON(e, "sla_policies", &id, "policy_metrics",
						`[{"business_hours":false,"metric":"first_reply_time","priority":"urgent","target":10,"target_in_seconds":600}]`),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("sla_policies", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_sla_policy.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// Zendesk may return metrics in another order and values as numbers; none
// of that is a diff.
func TestAccSLAPolicy_responseForms(t *testing.T) {
	cases := []struct {
		name  string
		quirk func(*fake.ViewQuirks)
	}{
		{"metrics sorted", func(q *fake.ViewQuirks) { q.SLAMetricsSorted = true }},
		{"numeric values", func(q *fake.ViewQuirks) { q.ConditionNumericValues = true }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newTestEnv(t)
			c.quirk(&e.Fake.Quirks.Views)
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title  = %q
  filter = { all = [{ field = "via_id", operator = "is", value = "4" }] }
  policy_metrics = [
    { priority = "urgent", metric = "requester_wait_time", target = 120, business_hours = true },
    { priority = "low", metric = "first_reply_time", target = 480, business_hours = false },
    { priority = "urgent", metric = "first_reply_time", target = 10, business_hours = false },
  ]
}`, e.name("forms")),
						Check: resource.TestCheckResourceAttr("zendesk_sla_policy.test", "policy_metrics.0.metric", "requester_wait_time"),
					},
					// Import has no configured order, so it takes Zendesk's.
					importStep("zendesk_sla_policy.test", "policy_metrics"),
					{
						RefreshState: true,
						Check:        resource.TestCheckResourceAttr("zendesk_sla_policy.test", "policy_metrics.0.metric", "requester_wait_time"),
					},
				},
			})
		})
	}
}

// Without SLAs on the plan, Zendesk returns 403 or 404 for every SLA
// endpoint; the provider says so and never takes a 404 from the list for a
// deleted policy.
func TestAccSLAPolicy_planGated(t *testing.T) {
	e := newTestEnv(t)
	cfg := e.config(`
resource "zendesk_sla_policy" "test" {
  title          = %q
  filter         = { all = [{ field = "type", operator = "is", value = "incident" }] }
  policy_metrics = [{ priority = "urgent", metric = "first_reply_time", target = 10, business_hours = false }]
}`, e.name("gated"))
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				PreConfig:   func() { e.Fake.Quirks.Views.SLAPlanGated = http.StatusForbidden },
				Config:      cfg,
				ExpectError: regexp.MustCompile(`(?s)Creating SLA policy.*Support Professional or Suite Growth plan.*HTTP 403`),
			},
			{
				PreConfig:   func() { e.Fake.Quirks.Views.SLAPlanGated = http.StatusNotFound },
				Config:      cfg,
				ExpectError: regexp.MustCompile(`(?s)Creating SLA policy.*Support Professional or Suite Growth plan.*HTTP 404`),
			},
			{
				PreConfig: func() { e.Fake.Quirks.Views.SLAPlanGated = 0 },
				Config:    cfg,
				Check:     captureID("zendesk_sla_policy.test", &id),
			},
			{
				PreConfig:   func() { e.Fake.Quirks.Views.SLAPlanGated = http.StatusNotFound },
				Config:      cfg,
				ExpectError: regexp.MustCompile(`(?s)Reading SLA policy.*Support Professional or Suite Growth plan.*HTTP 404`),
			},
			{
				PreConfig: func() { e.Fake.Quirks.Views.SLAPlanGated = 0 },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}

func TestAccSLAPolicy_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext(viewSLACreateRoute, 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_sla_policy" "test" {
  title          = %q
  filter         = {}
  policy_metrics = [{ priority = "low", metric = "first_reply_time", target = 60 }]
}`, title),
		Check: func(*terraform.State) error {
			n := 0
			for _, p := range e.Fake.Objects("sla_policies") {
				if p["title"] == title {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d SLA policies titled %q, want 1", n, title)
			}
			if n := e.Fake.CallCount(viewSLACreateRoute); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			if n := e.Fake.CallCount(viewSLAUpdateRoute); n != 1 {
				return fmt.Errorf("%d updates sent while adopting, want 1", n)
			}
			return nil
		},
	}}})
}

func TestAccSLAPolicy_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(filter, metrics string) string {
		return e.config(`
resource "zendesk_sla_policy" "test" {
  title          = "invalid"
  filter         = %s
  policy_metrics = %s
}`, filter, metrics)
	}
	okMetrics := `[{ priority = "low", metric = "first_reply_time", target = 60 }]`
	steps := []struct{ filter, metrics, err string }{
		{`{}`, `[{ priority = "low", metric = "first_reply_time", target = 60 }, { priority = "low", metric = "first_reply_time", target = 30 }]`, `Duplicate policy metric`},
		{`{}`, `[{ priority = "critical", metric = "first_reply_time", target = 60 }]`, `value must be one of`},
		{`{}`, `[{ priority = "low", metric = "reply_time", target = 60 }]`, `value must be one of`},
		{`{}`, `[{ priority = "low", metric = "first_reply_time", target = 0 }]`, `must be at least 1`},
		{`{ all = [{ field = "type", custom_field_id = "1", operator = "is", value = "x" }] }`, okMetrics, `Conflicting field and custom_field_id`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.filter, s.metrics), ExpectError: regexp.MustCompile(s.err)})
	}
	ts = append(ts, resource.TestStep{
		Config:      cfg(`{ all = [{ custom_field_id = "999", operator = "is", value = "x" }] }`, okMetrics),
		ExpectError: regexp.MustCompile(`(?s)Zendesk rejected the SLA policy.*Ticket field 999 doesn't exist`),
	})
	e.test(resource.TestCase{Steps: ts})
}
