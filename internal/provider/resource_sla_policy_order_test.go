// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

const viewSLAReorder = "PUT /api/v2/slas/policies/reorder"

// viewSLAOrderConfig is policies a, b and c and an order listing some of
// them; no order when order is "".
func viewSLAOrderConfig(e *testEnv, order string) string {
	// Each policy depends on the one before, so they're created in order.
	hcl, prev := "", "[]"
	for _, n := range []string{"a", "b", "c"} {
		hcl += fmt.Sprintf(`
resource "zendesk_sla_policy" "%[1]s" {
  title          = "%[2]s-%[1]s"
  filter         = { all = [{ field = "current_tags", operator = "includes", value = "%[1]s" }] }
  policy_metrics = [{ priority = "urgent", metric = "first_reply_time", target = 10, business_hours = false }]
  depends_on     = %[3]s
}
`, n, e.Prefix, prev)
		prev = "[zendesk_sla_policy." + n + "]"
	}
	if order != "" {
		hcl += fmt.Sprintf(`
resource "zendesk_sla_policy_order" "test" {
  sla_policy_ids = [%s]
}
`, order)
	}
	return e.config("%s", hcl)
}

// viewCheckSLAOrder checks the whole order of policies in the fake.
func viewCheckSLAOrder(e *testEnv, want ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		ids := make([]string, len(want))
		for i, p := range want {
			ids[i] = *p
		}
		if got := viewFakeOrder(e, "sla_policies"); strings.Join(got, ",") != strings.Join(ids, ",") {
			return fmt.Errorf("SLA policy order is %v, want %v", got, ids)
		}
		return nil
	}
}

func TestAccSLAPolicyOrder_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	var a, b, c string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: viewSLAOrderConfig(e, "zendesk_sla_policy.c.id, zendesk_sla_policy.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_sla_policy.a", &a),
					captureID("zendesk_sla_policy.b", &b),
					captureID("zendesk_sla_policy.c", &c),
					resource.TestCheckResourceAttr("zendesk_sla_policy_order.test", "id", "sla_policy_order"),
					viewCheckSLAOrder(e, &c, &a, &b),
					func(*terraform.State) error {
						// Every policy is sent, the listed ones first.
						body, err := viewLastBody(e, viewSLAReorder)
						if err != nil {
							return err
						}
						want := fmt.Sprintf(`{"sla_policy_ids":[%s,%s,%s]}`, c, a, b)
						if got := viewJSON(body); got != want {
							return fmt.Errorf("reorder body is %s, want %s", got, want)
						}
						return nil
					},
				),
			},
			{
				// Import adopts the whole order.
				ResourceName:  "zendesk_sla_policy_order.test",
				ImportState:   true,
				ImportStateId: "sla_policy_order",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					got := states[0].Attributes
					if got["sla_policy_ids.#"] != "3" || got["sla_policy_ids.0"] != c || got["sla_policy_ids.2"] != b {
						return fmt.Errorf("imported sla_policy_ids %v, want [%s %s %s]", got, c, a, b)
					}
					return nil
				},
			},
			{
				Config: viewSLAOrderConfig(e, "zendesk_sla_policy.b.id, zendesk_sla_policy.c.id, zendesk_sla_policy.a.id"),
				Check:  viewCheckSLAOrder(e, &b, &c, &a),
			},
			importStep("zendesk_sla_policy_order.test"),
			{
				// A reorder in the UI is drift.
				PreConfig: func() {
					for id, pos := range map[string]int64{a: 1, b: 2, c: 3} {
						e.Fake.Mutate("sla_policies", id, func(o fake.Object) { o["position"] = pos })
					}
				},
				Config: viewSLAOrderConfig(e, "zendesk_sla_policy.b.id, zendesk_sla_policy.c.id, zendesk_sla_policy.a.id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_sla_policy_order.test", plancheck.ResourceActionUpdate)},
				},
				Check: viewCheckSLAOrder(e, &b, &c, &a),
			},
			{
				// Destroying the order leaves the policies as they are.
				Config: viewSLAOrderConfig(e, ""),
				Check:  viewCheckSLAOrder(e, &b, &c, &a),
			},
		},
	})
}

// A reorder that must list every policy works, because every policy is
// always sent.
func TestAccSLAPolicyOrder_requiresAll(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Views.SLAReorderRequiresAll = true
	var a, b, c string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: viewSLAOrderConfig(e, "zendesk_sla_policy.c.id, zendesk_sla_policy.b.id"),
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_sla_policy.a", &a),
				captureID("zendesk_sla_policy.b", &b),
				captureID("zendesk_sla_policy.c", &c),
				viewCheckSLAOrder(e, &c, &b, &a),
				func(*terraform.State) error {
					body, err := viewLastBody(e, viewSLAReorder)
					if err != nil {
						return err
					}
					if ids, _ := body["sla_policy_ids"].([]any); len(ids) != 3 {
						return fmt.Errorf("the reorder didn't send every policy: %s", viewJSON(body))
					}
					return nil
				},
			),
		}},
	})
}

func TestAccSLAPolicyOrder_errors(t *testing.T) {
	e := newTestEnv(t)
	steps := []struct{ order, err string }{
		{`"1", "1"`, `Duplicate List Value`},
		{`"abc"`, `must be a numeric SLA policy ID`},
		{` `, `list must contain at least 1`},
		{`zendesk_sla_policy.a.id, "404404"`, `(?s)Unknown SLA policies.*No SLA policy has the ID 404404`},
	}
	ts := []resource.TestStep{
		{
			// Without SLAs on the plan, the order fails with a hint.
			PreConfig: func() { e.Fake.Quirks.Views.SLAPlanGated = http.StatusForbidden },
			Config: e.config(`
resource "zendesk_sla_policy_order" "test" {
  sla_policy_ids = ["1"]
}`),
			ExpectError: regexp.MustCompile(`(?s)Ordering SLA policies failed.*Support Professional or Suite Growth plan`),
		},
	}
	for _, s := range steps {
		ts = append(ts, resource.TestStep{
			PreConfig:   func() { e.Fake.Quirks.Views.SLAPlanGated = 0 },
			Config:      viewSLAOrderConfig(e, s.order),
			ExpectError: regexp.MustCompile(s.err),
		})
	}
	ts = append(ts,
		resource.TestStep{
			Config:        viewSLAOrderConfig(e, "zendesk_sla_policy.a.id"),
			ResourceName:  "zendesk_sla_policy_order.test",
			ImportState:   true,
			ImportStateId: "policies",
			ExpectError:   regexp.MustCompile(`The import ID must be "sla_policy_order"`),
		},
	)
	e.test(resource.TestCase{Steps: ts})
}
