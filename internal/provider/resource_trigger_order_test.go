// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

const ruleUpdateMany = "PUT /api/v2/triggers/update_many"

// ruleOrderConfig is a category with triggers a, b and c, and an order
// listing some of them; no order when order is "".
func ruleOrderConfig(e *testEnv, order string, extra ...string) string {
	hcl := fmt.Sprintf(`
resource "zendesk_trigger_category" "test" {
  name = %q
}
`, e.name("ordered"))
	for _, n := range append([]string{"a", "b", "c"}, extra...) {
		hcl += fmt.Sprintf(`
resource "zendesk_trigger" "%[1]s" {
  title       = "%[2]s-%[1]s"
  category_id = zendesk_trigger_category.test.id
  conditions  = { all = [{ field = "priority", operator = "is", value = "urgent" }] }
  actions     = [{ field = "current_tags", value = "%[1]s" }]
}
`, n, e.Prefix)
	}
	if order != "" {
		hcl += fmt.Sprintf(`
resource "zendesk_trigger_order" "test" {
  category_id = zendesk_trigger_category.test.id
  trigger_ids = [%s]
}
`, order)
	}
	return e.config("%s", hcl)
}

func TestAccTriggerOrder_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	var cat, a, b, c string
	capture := resource.ComposeAggregateTestCheckFunc(
		captureID("zendesk_trigger_category.test", &cat),
		captureID("zendesk_trigger.a", &a),
		captureID("zendesk_trigger.b", &b),
		captureID("zendesk_trigger.c", &c),
	)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: ruleOrderConfig(e, "zendesk_trigger.c.id, zendesk_trigger.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					capture,
					resource.TestCheckResourceAttrPair("zendesk_trigger_order.test", "id", "zendesk_trigger_category.test", "id"),
					resource.TestCheckResourceAttr("zendesk_trigger_order.test", "trigger_ids.#", "2"),
					ruleCheckOrder(e, &cat, &c, &a, &b),
				),
			},
			{
				// Import adopts the category's whole order.
				ResourceName:  "zendesk_trigger_order.test",
				ImportState:   true,
				ImportStateId: e.name("ordered"),
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					got := states[0].Attributes
					want := []string{c, a, b}
					if got["trigger_ids.#"] != "3" || got["trigger_ids.0"] != want[0] || got["trigger_ids.2"] != want[2] {
						return fmt.Errorf("imported trigger_ids %v, want %v", got, want)
					}
					if got["category_id"] != cat {
						return fmt.Errorf("imported category_id %q, want %q", got["category_id"], cat)
					}
					return nil
				},
			},
			{
				Config: ruleOrderConfig(e, "zendesk_trigger.b.id, zendesk_trigger.c.id, zendesk_trigger.a.id"),
				Check:  ruleCheckOrder(e, &cat, &b, &c, &a),
			},
			importStep("zendesk_trigger_order.test"),
			{
				// A reorder in the UI is drift.
				PreConfig: func() {
					for id, pos := range map[string]int64{a: 1, b: 2, c: 3} {
						e.Fake.Mutate("triggers", id, func(o fake.Object) { o["position"] = pos })
					}
				},
				Config: ruleOrderConfig(e, "zendesk_trigger.b.id, zendesk_trigger.c.id, zendesk_trigger.a.id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger_order.test", plancheck.ResourceActionUpdate)},
				},
				Check: ruleCheckOrder(e, &cat, &b, &c, &a),
			},
			{
				// Destroying the order leaves the triggers as they are.
				Config: ruleOrderConfig(e, ""),
				Check:  ruleCheckOrder(e, &cat, &b, &c, &a),
			},
		},
	})
}

func TestAccTriggerOrder_errors(t *testing.T) {
	e := newTestEnv(t)
	other := ruleSeedTrigger(e, e.name("elsewhere"), ruleDefaultCategoryID(e), 50, true)
	steps := []struct{ order, err string }{
		{`"1", "1"`, `Duplicate List Value`},
		{`"abc"`, `must be a numeric trigger ID`},
		{` `, `list must contain at least 1`},
		{fmt.Sprintf(`zendesk_trigger.a.id, %q`, other), `(?s)Triggers outside the category.*Triggers ` + other + ` aren't in category`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{
			Config:      ruleOrderConfig(e, s.order),
			ExpectError: regexp.MustCompile(s.err),
		})
	}
	ts = append(ts, resource.TestStep{
		// An unknown category fails with a hint.
		Config: e.config(`
resource "zendesk_trigger_order" "test" {
  category_id = "404404"
  trigger_ids = ["1"]
}`),
		ExpectError: regexp.MustCompile(`(?s)The trigger category doesn't exist.*TriggerCategoryNotFound`),
	})
	e.test(resource.TestCase{Steps: ts})
}

func TestAccTriggerOrder_categoryChangeReplaces(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(category string) string {
		return e.config(`
resource "zendesk_trigger_category" "one" {
  name = "%[1]s-one"
}

resource "zendesk_trigger_category" "two" {
  name = "%[1]s-two"
}

resource "zendesk_trigger" "test" {
  title       = "%[1]s-trigger"
  category_id = zendesk_trigger_category.%[2]s.id
  conditions  = { all = [{ field = "priority", operator = "is", value = "urgent" }] }
  actions     = [{ field = "current_tags", value = "moved" }]
}

resource "zendesk_trigger_order" "test" {
  category_id = zendesk_trigger_category.%[2]s.id
  trigger_ids = [zendesk_trigger.test.id]
}`, e.Prefix, category)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg("one")},
			{
				Config: cfg("two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("zendesk_trigger_order.test", plancheck.ResourceActionReplace),
						plancheck.ExpectResourceAction("zendesk_trigger.test", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.TestCheckResourceAttrPair("zendesk_trigger_order.test", "category_id", "zendesk_trigger_category.two", "id"),
			},
		},
	})
}

// The order is read, then written; a trigger created in between, as by
// another resource in the same run, ends up after the listed triggers.
func TestAccTriggerOrder_concurrentCreate(t *testing.T) {
	e := newTestEnv(t)
	var cat, a, b, c, d, late string
	var once sync.Once
	e.Fake.Inject = func(call fake.Call) *fake.Failure {
		if call.Route == ruleUpdateMany && cat != "" {
			once.Do(func() { late = ruleSeedTrigger(e, e.name("late"), cat, 1000, true) })
		}
		return nil
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				// d isn't listed and has no dependency on the order.
				Config: ruleOrderConfig(e, "", "d"),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_trigger_category.test", &cat),
					captureID("zendesk_trigger.a", &a),
					captureID("zendesk_trigger.b", &b),
					captureID("zendesk_trigger.c", &c),
					captureID("zendesk_trigger.d", &d),
					ruleSetPositions(e, &a, &b, &c, &d),
				),
			},
			{
				Config: ruleOrderConfig(e, "zendesk_trigger.d.id, zendesk_trigger.b.id", "d", "e"),
				Check: resource.ComposeAggregateTestCheckFunc(
					func(s *terraform.State) error {
						eID, err := idOf(s, "zendesk_trigger.e")
						if err != nil {
							return err
						}
						got := ruleFakeOrder(e, cat)
						if len(got) != 6 || got[0] != d || got[1] != b {
							return fmt.Errorf("order is %v, want %s and %s first", got, d, b)
						}
						rest := strings.Join(got[2:], ",")
						if !strings.HasPrefix(rest, a+","+c) || !strings.Contains(rest, eID) || !strings.Contains(rest, late) {
							return fmt.Errorf("order is %v: the others don't keep their relative order", got)
						}
						return nil
					},
					ruleRemoveLater(e, &late),
				),
			},
		},
	})
}

// A concurrent write that takes a listed trigger's position breaks the
// order; the provider reports it, and the next apply fixes it.
func TestAccTriggerOrder_concurrentPositionConflict(t *testing.T) {
	e := newTestEnv(t)
	var cat, a, b, c, intruder string
	var once sync.Once
	e.Fake.Inject = func(call fake.Call) *fake.Failure {
		if call.Route == ruleUpdateMany && cat != "" {
			once.Do(func() { intruder = ruleSeedTrigger(e, e.name("intruder"), cat, 1, true) })
		}
		return nil
	}
	cfg := ruleOrderConfig(e, "zendesk_trigger.c.id, zendesk_trigger.a.id")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: ruleOrderConfig(e, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_trigger_category.test", &cat),
					captureID("zendesk_trigger.a", &a),
					captureID("zendesk_trigger.b", &b),
					captureID("zendesk_trigger.c", &c),
					ruleSetPositions(e, &a, &b, &c),
				),
			},
			{
				Config:      cfg,
				ExpectError: regexp.MustCompile(`(?s)Zendesk accepted the new positions, but.*Run apply\s+again`),
			},
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					ruleCheckOrder(e, &cat, &c, &a, &intruder, &b),
					ruleRemoveLater(e, &intruder),
				),
			},
		},
	})
}

// ruleSetPositions numbers triggers 1, 2, ... in the fake, so the starting
// order doesn't depend on the order Terraform created them in.
func ruleSetPositions(e *testEnv, ids ...*string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for i, id := range ids {
			pos := int64(i + 1)
			e.Fake.Mutate("triggers", *id, func(o fake.Object) { o["position"] = pos })
		}
		return nil
	}
}

// ruleRemoveLater removes a trigger seeded during the test, so the
// category can be destroyed.
func ruleRemoveLater(e *testEnv, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		e.Fake.Remove("triggers", *id)
		return nil
	}
}

// ruleRunOrder applies a zendesk_trigger_order directly, without Terraform.
func ruleRunOrder(e *testEnv, category string, ids ...string) diag.Diagnostics {
	r := &triggerOrderResource{client: e.Client}
	m := &triggerOrderModel{CategoryID: types.StringValue(category), TriggerIDs: ruleStringList(ids)}
	var diags diag.Diagnostics
	e.Client.Invalidate(zendesk.Triggers.Kind)
	r.apply(e.ctx(), m, &diags)
	return diags
}

// The order holds whether positions are per category or global, and
// whether update_many sets them literally or moves triggers; triggers in
// other categories keep their order.
func TestTriggerOrderApply_positionModels(t *testing.T) {
	for _, global := range []bool{false, true} {
		for _, inserted := range []bool{false, true} {
			t.Run(fmt.Sprintf("global=%t,inserted=%t", global, inserted), func(t *testing.T) {
				e := newFakeEnv(t)
				q := &e.Fake.Quirks.Rules
				q.TriggerPositionsGlobal, q.TriggerPositionsInserted = global, inserted
				def := ruleDefaultCategoryID(e)
				cat := e.Fake.Seed("trigger_categories", fake.Object{"id": "7001", "name": "ordered", "position": int64(1)})
				// Positions as each model numbers them: interleaved with the
				// default category's when global.
				pos := func(perCategory, global int64) int64 {
					if q.TriggerPositionsGlobal {
						return global
					}
					return perCategory
				}
				x1 := ruleSeedTrigger(e, "x1", cat, pos(1, 4), true)
				ruleSeedTrigger(e, "d4", def, pos(4, 5), true)
				x2 := ruleSeedTrigger(e, "x2", cat, pos(2, 6), false)
				x3 := ruleSeedTrigger(e, "x3", cat, pos(3, 7), true)
				ruleSeedTrigger(e, "d5", def, pos(5, 8), true)
				x4 := ruleSeedTrigger(e, "x4", cat, pos(4, 9), true)
				defBefore := ruleFakeOrder(e, def)

				for _, want := range [][]string{
					{x4, x2},
					{x1, x3, x4},
					{x3},
					{x2, x4, x1, x3},
				} {
					if diags := ruleRunOrder(e, cat, want...); diags.HasError() {
						t.Fatalf("ordering %v: %v", want, diags)
					}
					got := ruleFakeOrder(e, cat)
					if !ruleHasPrefix(got, want) || len(got) != 4 {
						t.Fatalf("after ordering %v the category is %v", want, got)
					}
					if def := ruleFakeOrder(e, def); strings.Join(def, ",") != strings.Join(defBefore, ",") {
						t.Fatalf("the default category changed from %v to %v", defBefore, def)
					}
				}
			})
		}
	}
}

// Every wanted order of four triggers holds, whichever way update_many sets
// positions.
func TestTriggerOrderApply_everyOrder(t *testing.T) {
	for _, inserted := range []bool{false, true} {
		t.Run(fmt.Sprintf("inserted=%t", inserted), func(t *testing.T) {
			e := newFakeEnv(t)
			e.Fake.Quirks.Rules.TriggerPositionsInserted = inserted
			cat := e.Fake.Seed("trigger_categories", fake.Object{"id": "7001", "name": "ordered", "position": int64(1)})
			var ids []string
			for i := 1; i <= 4; i++ {
				ids = append(ids, ruleSeedTrigger(e, fmt.Sprintf("t%d", i), cat, int64(i), true))
			}
			tried := map[string]bool{}
			for _, p := range rulePermutations(ids) {
				for n := 1; n <= len(p); n++ {
					want := p[:n]
					if key := strings.Join(want, ","); tried[key] {
						continue
					} else {
						tried[key] = true
					}
					for i, id := range ids {
						e.Fake.Mutate("triggers", id, func(o fake.Object) { o["position"] = int64(i + 1) })
					}
					if diags := ruleRunOrder(e, cat, want...); diags.HasError() {
						t.Fatalf("ordering %v: %v", want, diags)
					}
					if got := ruleFakeOrder(e, cat); !ruleHasPrefix(got, want) || len(got) != 4 {
						t.Fatalf("after ordering %v the category is %v", want, got)
					}
				}
			}
		})
	}
}

func rulePermutations(ids []string) [][]string {
	if len(ids) <= 1 {
		return [][]string{append([]string(nil), ids...)}
	}
	var out [][]string
	for i := range ids {
		rest := append(append([]string(nil), ids[:i]...), ids[i+1:]...)
		for _, p := range rulePermutations(rest) {
			out = append(out, append([]string{ids[i]}, p...))
		}
	}
	return out
}

// update_many takes at most 100 triggers, so larger orders are chunked.
func TestTriggerOrderApply_chunks(t *testing.T) {
	for _, inserted := range []bool{false, true} {
		t.Run(fmt.Sprintf("inserted=%t", inserted), func(t *testing.T) { ruleTestChunks(t, inserted) })
	}
}

func ruleTestChunks(t *testing.T, inserted bool) {
	e := newFakeEnv(t)
	e.Fake.Quirks.Rules.TriggerPositionsInserted = inserted
	cat := e.Fake.Seed("trigger_categories", fake.Object{"id": "7002", "name": "big", "position": int64(1)})
	var ids []string
	for i := 0; i < 230; i++ {
		ids = append(ids, ruleSeedTrigger(e, fmt.Sprintf("t%03d", i), cat, int64(i+1), true))
	}
	want := make([]string, len(ids))
	for i := range ids {
		want[i] = ids[len(ids)-1-i]
	}
	if diags := ruleRunOrder(e, cat, want...); diags.HasError() {
		t.Fatal(diags)
	}
	if got := ruleFakeOrder(e, cat); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order is %v", got)
	}
	if n := e.Fake.CallCount(ruleUpdateMany); n != 3 {
		t.Fatalf("%d update_many calls, want 3", n)
	}
	// Nothing to change sends nothing.
	if diags := ruleRunOrder(e, cat, want[:5]...); diags.HasError() {
		t.Fatal(diags)
	}
	if n := e.Fake.CallCount(ruleUpdateMany); n != 3 {
		t.Fatalf("%d update_many calls after a no-op, want 3", n)
	}
}

// IDs known only at apply time are checked for duplicates then, before
// the provider sees them.
func TestAccTriggerOrder_duplicateReferences(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config:      ruleOrderConfig(e, "zendesk_trigger.a.id, zendesk_trigger.b.id, zendesk_trigger.a.id"),
		ExpectError: regexp.MustCompile(`Duplicate List Value`),
	}}})
}

// A category deleted in the UI takes its inactive triggers with it; the
// order leaves state and is applied again to the new category.
func TestAccTriggerOrder_categoryDeleted(t *testing.T) {
	e := newTestEnv(t)
	cfg := e.config(`
resource "zendesk_trigger_category" "test" {
  name = %[1]q
}

resource "zendesk_trigger" "a" {
  title       = "%[1]s-a"
  active      = false
  category_id = zendesk_trigger_category.test.id
  conditions  = {}
  actions     = [{ field = "current_tags", value = "a" }]
}

resource "zendesk_trigger" "b" {
  title       = "%[1]s-b"
  active      = false
  category_id = zendesk_trigger_category.test.id
  conditions  = {}
  actions     = [{ field = "current_tags", value = "b" }]
}

resource "zendesk_trigger_order" "test" {
  category_id = zendesk_trigger_category.test.id
  trigger_ids = [zendesk_trigger.b.id, zendesk_trigger.a.id]
}`, e.name("doomed"))
	var cat, a, b string
	capture := resource.ComposeAggregateTestCheckFunc(
		captureID("zendesk_trigger_category.test", &cat),
		captureID("zendesk_trigger.a", &a),
		captureID("zendesk_trigger.b", &b),
		ruleCheckOrder(e, &cat, &b, &a),
	)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: capture},
			{
				PreConfig: func() {
					if st := ruleDo(e, "DELETE", "/api/v2/trigger_categories/"+cat, nil); st != 204 {
						t.Fatalf("deleting the category returned %d", st)
					}
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("zendesk_trigger_category.test", plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction("zendesk_trigger_order.test", plancheck.ResourceActionCreate),
					},
				},
				Check: capture,
			},
		},
	})
}
