// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

const viewUpdateMany = "PUT /api/v2/views/update_many"

// viewOrderConfig is views a, b and c and an order listing some of them;
// no order when order is "".
func viewOrderConfig(e *testEnv, order string) string {
	// Each view depends on the one before, so they're created in order.
	hcl, prev := "", "[]"
	for _, n := range []string{"a", "b", "c"} {
		hcl += fmt.Sprintf(`
resource "zendesk_view" "%[1]s" {
  title      = "%[2]s-%[1]s"
  conditions = { all = [{ field = "status", operator = "is", value = "open" }] }
  depends_on = %[3]s
}
`, n, e.Prefix, prev)
		prev = "[zendesk_view." + n + "]"
	}
	if order != "" {
		hcl += fmt.Sprintf(`
resource "zendesk_view_order" "test" {
  view_ids = [%s]
}
`, order)
	}
	return e.config("%s", hcl)
}

func TestAccViewOrder_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	// A personal view is neither ordered nor moved.
	personal := viewSeedView(e, e.name("mine"), 2, fake.Object{"type": "User", "id": fake.AdminUserID})
	var a, b, c string
	capture := resource.ComposeAggregateTestCheckFunc(
		captureID("zendesk_view.a", &a),
		captureID("zendesk_view.b", &b),
		captureID("zendesk_view.c", &c),
	)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: viewOrderConfig(e, "zendesk_view.c.id, zendesk_view.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					capture,
					resource.TestCheckResourceAttr("zendesk_view_order.test", "id", "view_order"),
					resource.TestCheckResourceAttr("zendesk_view_order.test", "view_ids.#", "2"),
					viewCheckFirst(e, "views", &c, &a),
					e.fakeEquals("views", &personal, "position", 2),
					func(*terraform.State) error {
						// Only positions are written.
						body, err := viewLastBody(e, viewUpdateMany)
						if err != nil {
							return err
						}
						items, _ := body["views"].([]any)
						for _, it := range items {
							if m, _ := it.(map[string]any); len(m) != 2 || m["id"] == nil || m["position"] == nil {
								return fmt.Errorf("update_many item %s", viewJSON(it))
							}
						}
						if len(items) == 0 {
							return fmt.Errorf("update_many body %s", viewJSON(body))
						}
						return nil
					},
				),
			},
			{
				// Import adopts the whole order of shared views.
				ResourceName:  "zendesk_view_order.test",
				ImportState:   true,
				ImportStateId: "view_order",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					got := states[0].Attributes
					want := viewFakeOrder(e, "views")
					if got["view_ids.#"] != fmt.Sprint(len(want)) || got["view_ids.0"] != c || got["view_ids.1"] != a {
						return fmt.Errorf("imported view_ids %v, want %v", got, want)
					}
					for k, v := range got {
						if v == personal {
							return fmt.Errorf("imported the personal view as %s", k)
						}
					}
					return nil
				},
			},
			{
				Config: viewOrderConfig(e, "zendesk_view.b.id, zendesk_view.c.id, zendesk_view.a.id"),
				Check:  viewCheckFirst(e, "views", &b, &c, &a),
			},
			{
				// A reorder in the UI is drift.
				PreConfig: func() {
					for id, pos := range map[string]int64{a: 1, b: 2, c: 3} {
						e.Fake.Mutate("views", id, func(o fake.Object) { o["position"] = pos })
					}
				},
				Config: viewOrderConfig(e, "zendesk_view.b.id, zendesk_view.c.id, zendesk_view.a.id"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_view_order.test", plancheck.ResourceActionUpdate)},
				},
				Check: viewCheckFirst(e, "views", &b, &c, &a),
			},
			{
				// Destroying the order leaves the views as they are.
				Config: viewOrderConfig(e, ""),
				Check:  viewCheckFirst(e, "views", &b, &c, &a),
			},
		},
	})
}

// With positions that Zendesk renumbers on every write, the order holds.
func TestAccViewOrder_positionsInserted(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Views.ViewPositionsInserted = true
	var a, b, c string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: viewOrderConfig(e, "zendesk_view.c.id, zendesk_view.b.id, zendesk_view.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_view.a", &a),
					captureID("zendesk_view.b", &b),
					captureID("zendesk_view.c", &c),
					viewCheckFirst(e, "views", &c, &b, &a),
				),
			},
			{
				Config: viewOrderConfig(e, "zendesk_view.a.id, zendesk_view.c.id"),
				Check:  viewCheckFirst(e, "views", &a, &c, &b),
			},
		},
	})
}

// Views listed without their restriction are read one by one to tell
// personal views apart.
func TestAccViewOrder_listWithoutDetails(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Views.ViewListOmitsDetails = true
	personal := viewSeedView(e, e.name("mine"), 1, fake.Object{"type": "User", "id": fake.AdminUserID})
	var a, c string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: viewOrderConfig(e, "zendesk_view.c.id, zendesk_view.a.id"),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_view.a", &a),
					captureID("zendesk_view.c", &c),
					viewCheckFirst(e, "views", &c, &a),
					e.fakeEquals("views", &personal, "position", 1),
				),
			},
			{
				Config:      viewOrderConfig(e, fmt.Sprintf("%q", personal)),
				ExpectError: regexp.MustCompile(`(?s)Personal views in view_ids.*Views ` + personal + ` are personal`),
			},
		},
	})
}

func TestAccViewOrder_errors(t *testing.T) {
	e := newTestEnv(t)
	steps := []struct{ order, err string }{
		{`"1", "1"`, `Duplicate List Value`},
		{`"abc"`, `must be a numeric view ID`},
		{` `, `list must contain at least 1`},
		{`zendesk_view.a.id, "404404"`, `(?s)Unknown views in view_ids.*No shared view has the ID 404404`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: viewOrderConfig(e, s.order), ExpectError: regexp.MustCompile(s.err)})
	}
	ts = append(ts, resource.TestStep{
		Config:        viewOrderConfig(e, "zendesk_view.a.id"),
		ResourceName:  "zendesk_view_order.test",
		ImportState:   true,
		ImportStateId: "views",
		ExpectError:   regexp.MustCompile(`The import ID must be "view_order"`),
	})
	e.test(resource.TestCase{Steps: ts})
}

// Every wanted order of the first four shared views holds, whichever way
// update_many sets positions.
func TestViewOrderApply_everyOrder(t *testing.T) {
	for _, inserted := range []bool{false, true} {
		t.Run(fmt.Sprintf("inserted=%t", inserted), func(t *testing.T) {
			e := newFakeEnv(t)
			e.Fake.Quirks.Views.ViewPositionsInserted = inserted
			r := &viewOrderResource{client: e.Client}
			shared, _, err := viewSharedViews(e.ctx(), e.Client)
			if err != nil {
				t.Fatal(err)
			}
			start := make(map[string]int64, len(shared))
			var all []string
			for _, v := range shared {
				id := zendesk.ID(v.ID)
				start[id] = v.Position
				all = append(all, id)
			}
			if len(all) < 4 {
				t.Fatalf("%d shared views, want at least 4", len(all))
			}
			tried := map[string]bool{}
			for _, p := range rulePermutations(all[:4]) {
				for n := 1; n <= len(p); n++ {
					want := p[:n]
					key := strings.Join(want, ",")
					if tried[key] {
						continue
					}
					tried[key] = true
					for id, pos := range start {
						e.Fake.Mutate("views", id, func(o fake.Object) { o["position"] = pos })
					}
					e.Client.Invalidate(zendesk.Views.Kind)
					m := &viewOrderModel{}
					for _, id := range want {
						m.ViewIDs = append(m.ViewIDs, types.StringValue(id))
					}
					var diags diag.Diagnostics
					r.apply(e.ctx(), m, &diags)
					if diags.HasError() {
						t.Fatalf("ordering %v: %v", want, diags)
					}
					e.Client.Invalidate(zendesk.Views.Kind)
					after, _, err := viewSharedViews(e.ctx(), e.Client)
					if err != nil {
						t.Fatal(err)
					}
					var got []string
					for _, v := range after {
						got = append(got, zendesk.ID(v.ID))
					}
					if !ruleHasPrefix(got, want) || len(got) != len(all) {
						t.Fatalf("after ordering %v the views are %v", want, got)
					}
				}
			}
		})
	}
}
