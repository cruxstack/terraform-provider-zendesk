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

const (
	viewCreateRoute = "POST /api/v2/views"
	viewUpdateRoute = "PUT /api/v2/views/{id}"
)

func TestAccView_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	title := e.name("urgent")
	fieldID := viewSeedTicketField(e, e.name("plan"))
	var id, groupID string
	group := fmt.Sprintf(`
resource "zendesk_group" "test" {
  name = %q
}
`, e.name("tier2"))
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(group+`
resource "zendesk_view" "test" {
  title       = %[1]q
  description = "Open urgent tickets"

  conditions = {
    all = [
      { field = "status", operator = "less_than", value = "solved" },
      { field = "group_id", operator = "is", value = zendesk_group.test.id },
      { custom_field_id = %[2]q, operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "priority", operator = "is", value = "urgent" },
      { field = "custom_status_id", operator = "includes", values = ["1001", "1002"] },
    ]
  }

  execution = {
    columns     = ["nice_id", "description", "requester", %[2]q]
    group_by    = "priority"
    group_order = "desc"
    sort_by     = %[2]q
    sort_order  = "asc"
  }

  restriction = {
    type = "Group"
    ids  = [zendesk_group.test.id]
  }
}`, title, fieldID),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_view.test", &id),
					captureID("zendesk_group.test", &groupID),
					resource.TestCheckResourceAttr("zendesk_view.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_view.test", "default", "false"),
					resource.TestCheckResourceAttr("zendesk_view.test", "conditions.all.2.custom_field_id", fieldID),
					resource.TestCheckResourceAttrPair("zendesk_view.test", "restriction.ids.0", "zendesk_group.test", "id"),
					e.fakeEquals("views", &id, "description", "Open urgent tickets"),
					viewFakeJSON(e, "views", &id, "conditions.any",
						`[{"field":"priority","operator":"is","value":"urgent"},{"field":"custom_status_id","operator":"includes","value":["1001","1002"]}]`),
					viewFakeJSON(e, "views", &id, "execution.columns", fmt.Sprintf(`["nice_id","description","requester",%s]`, fieldID)),
					viewFakeJSON(e, "views", &id, "execution.group_by", `"priority"`),
					viewFakeJSON(e, "views", &id, "execution.sort_by", fieldID),
					e.checkFake("views", &id, func(o fake.Object) error {
						want := fmt.Sprintf(`{"id":%[1]s,"ids":[%[1]s],"type":"Group"}`, groupID)
						if got := viewJSON(o["restriction"]); got != want {
							return fmt.Errorf("restriction is %s, want %s", got, want)
						}
						return nil
					}),
					func(*terraform.State) error {
						// Zendesk takes all, any and output, not conditions and execution.
						body, err := viewLastBody(e, viewCreateRoute)
						if err != nil {
							return err
						}
						v, _ := body["view"].(map[string]any)
						for _, k := range []string{"all", "any", "output", "restriction"} {
							if _, ok := v[k]; !ok {
								return fmt.Errorf("the create didn't send %s: %s", k, viewJSON(body))
							}
						}
						for _, k := range []string{"conditions", "execution", "position"} {
							if _, ok := v[k]; ok {
								return fmt.Errorf("the create sent %s: %s", k, viewJSON(body))
							}
						}
						return nil
					},
				),
			},
			importStep("zendesk_view.test"),
			importByStep("zendesk_view.test", title),
			{
				// Conditions are sent complete; removing the restriction sends null.
				Config: e.config(group+`
resource "zendesk_view" "test" {
  title       = "%[1]s-v2"
  description = "Open urgent tickets"
  conditions  = { all = [{ field = "status", operator = "is", value = "open" }] }
  execution = {
    columns  = ["nice_id", "requester"]
    group_by = "type"
  }
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("views", &id, "title", title+"-v2"),
					viewFakeJSON(e, "views", &id, "conditions",
						`{"all":[{"field":"status","operator":"is","value":"open"}],"any":[]}`),
					viewFakeJSON(e, "views", &id, "restriction", `null`),
					viewFakeJSON(e, "views", &id, "execution.group_by", `"type"`),
					// group_order isn't configured, so Zendesk's is kept for the new column.
					resource.TestCheckResourceAttr("zendesk_view.test", "execution.group_order", "desc"),
					resource.TestCheckResourceAttr("zendesk_view.test", "execution.sort_by", fieldID),
					resource.TestCheckNoResourceAttr("zendesk_view.test", "restriction"),
					func(*terraform.State) error {
						body, err := viewLastBody(e, viewUpdateRoute)
						if err != nil {
							return err
						}
						v, _ := body["view"].(map[string]any)
						if r, ok := v["restriction"]; !ok || r != nil {
							return fmt.Errorf("the update didn't send restriction: null: %s", viewJSON(body))
						}
						if _, ok := v["any"]; !ok {
							return fmt.Errorf("the update didn't send any: %s", viewJSON(body))
						}
						return nil
					},
				),
			},
			{
				// Omitted optional attributes keep Zendesk's values.
				Config: e.config(group+`
resource "zendesk_view" "test" {
  title      = "%[1]s-v2"
  conditions = { all = [{ field = "status", operator = "is", value = "open" }] }
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// "" and false reach Zendesk; "" removes grouping.
				Config: e.config(group+`
resource "zendesk_view" "test" {
  title       = "%[1]s-v2"
  description = ""
  active      = false
  conditions  = { all = [{ field = "assignee_id", operator = "is", value = "" }], any = [] }
  execution   = { group_by = "" }
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_view.test", "active", "false"),
					resource.TestCheckResourceAttr("zendesk_view.test", "conditions.any.#", "0"),
					resource.TestCheckResourceAttr("zendesk_view.test", "conditions.all.0.value", ""),
					resource.TestCheckResourceAttr("zendesk_view.test", "execution.group_by", ""),
					resource.TestCheckResourceAttr("zendesk_view.test", "execution.group_order", ""),
					resource.TestCheckResourceAttr("zendesk_view.test", "execution.columns.#", "2"),
					e.fakeEquals("views", &id, "description", ""),
					e.fakeEquals("views", &id, "active", false),
					viewFakeJSON(e, "views", &id, "execution.group_by", `null`),
					viewFakeJSON(e, "views", &id, "conditions.all", `[{"field":"assignee_id","operator":"is","value":""}]`),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("views", id); ok {
				return fmt.Errorf("view %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccView_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_view" "test" {
  title      = %q
  conditions = { all = [{ field = "status", operator = "less_than", value = "solved" }] }
  execution  = { columns = ["nice_id", "status"], group_by = "status" }
}`, title)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_view.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("views", id, func(o fake.Object) {
						o["raw_title"] = "changed in the UI"
						o["title"] = "changed in the UI"
						o["conditions"] = fake.Object{"all": []any{fake.Object{"field": "type", "operator": "is", "value": "task"}}, "any": []any{}}
						o["execution"].(map[string]any)["columns"] = []any{"priority"}
						o["restriction"] = fake.Object{"type": "User", "id": fake.AdminUserID}
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_view.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("views", &id, "title", title),
					viewFakeJSON(e, "views", &id, "conditions.all", `[{"field":"status","operator":"less_than","value":"solved"}]`),
					viewFakeJSON(e, "views", &id, "execution.columns", `["nice_id","status"]`),
					viewFakeJSON(e, "views", &id, "restriction", `null`),
				),
			},
			{
				// Ungrouped in the UI.
				PreConfig: func() {
					e.Fake.Mutate("views", id, func(o fake.Object) { o["execution"].(map[string]any)["group_by"] = nil })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_view.test", plancheck.ResourceActionUpdate)},
				},
				Check: viewFakeJSON(e, "views", &id, "execution.group_by", `"status"`),
			},
			{
				PreConfig: func() { e.Fake.Remove("views", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_view.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// A personal view and dynamic content in the title, imported by ID and
// by title.
func TestAccView_personalAndDynamicTitle(t *testing.T) {
	e := newTestEnv(t)
	title := "{{dc.my_queue}} " + e.name("mine")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_view" "test" {
  title       = %q
  conditions  = { all = [{ field = "assignee_id", operator = "is", value = "current_user" }] }
  restriction = { type = "User", ids = [%q] }
}`, title, fake.IDString(fake.AdminUserID)),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_view.test", &id),
					resource.TestCheckResourceAttr("zendesk_view.test", "title", title),
					resource.TestCheckResourceAttr("zendesk_view.test", "restriction.type", "User"),
					e.fakeEquals("views", &id, "raw_title", title),
					e.fakeEquals("views", &id, "title", "my_queue "+e.name("mine")),
					viewFakeJSON(e, "views", &id, "restriction", fmt.Sprintf(`{"id":%d,"type":"User"}`, fake.AdminUserID)),
				),
			},
			importStep("zendesk_view.test"),
			importByStep("zendesk_view.test", title),
		},
	})
}

// Zendesk may return a view in other, equivalent shapes; none of them is a
// diff.
func TestAccView_responseForms(t *testing.T) {
	cases := []struct {
		name   string
		quirk  func(*fake.ViewQuirks)
		check  func(e *testEnv) resource.TestCheckFunc
		ignore []string
	}{
		{"list without details", func(q *fake.ViewQuirks) { q.ViewListOmitsDetails = true }, nil, nil},
		{"minimal write responses", func(q *fake.ViewQuirks) { q.ViewWriteResponseMinimal = true }, func(e *testEnv) resource.TestCheckFunc {
			return func(*terraform.State) error {
				if n := e.Fake.CallCount("GET /api/v2/views/{id}"); n == 0 {
					return fmt.Errorf("the view wasn't read back after a minimal write response")
				}
				return nil
			}
		}, nil},
		{"group and sort objects only", func(q *fake.ViewQuirks) { q.ViewExecutionObjectsOnly = true }, nil, nil},
		{"numeric values", func(q *fake.ViewQuirks) { q.ConditionNumericValues = true }, nil, nil},
		{"column aliases", func(q *fake.ViewQuirks) { q.ViewColumnAliases = true }, nil, []string{"execution.columns.1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newTestEnv(t)
			c.quirk(&e.Fake.Quirks.Views)
			check := resource.TestCheckResourceAttr("zendesk_view.test", "execution.columns.1", "description")
			if c.check != nil {
				check = resource.ComposeAggregateTestCheckFunc(check, c.check(e))
			}
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: e.config(`
resource "zendesk_view" "test" {
  title = %q
  conditions = {
    all = [
      { field = "status", operator = "less_than", value = "solved" },
      { field = "group_id", operator = "is", value = %q },
    ]
    any = [{ field = "custom_status_id", operator = "includes", values = ["1001"] }]
  }
  execution = {
    columns    = ["nice_id", "description"]
    group_by   = "status"
    sort_by    = "updated"
    sort_order = "desc"
  }
  restriction = { type = "Group", ids = [%[2]q] }
}`, e.name("forms"), fake.IDString(fake.DefaultGroupID)),
						Check: check,
					},
					importStep("zendesk_view.test", c.ignore...),
				},
			})
		})
	}
}

// Updates always carry the complete conditions, output and restriction, so
// Zendesk's update semantics don't matter.
func TestAccView_updateSemantics(t *testing.T) {
	e := newTestEnv(t)
	q := &e.Fake.Quirks.Views
	q.ViewOutputReplaced, q.ViewAllClearsAny, q.ViewRestrictionOmittedClears = true, true, true
	var id string
	cfg := func(title string) string {
		return e.config(`
resource "zendesk_view" "test" {
  title = %q
  conditions = {
    all = [{ field = "status", operator = "less_than", value = "solved" }]
    any = [{ field = "priority", operator = "is", value = "urgent" }]
  }
  execution   = { columns = ["nice_id", "status"], sort_by = "updated", sort_order = "asc" }
  restriction = { type = "Group", ids = [%q] }
}`, title, fake.IDString(fake.DefaultGroupID))
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(e.name("semantics")), Check: captureID("zendesk_view.test", &id)},
			{
				Config: cfg(e.name("semantics-v2")),
				Check: resource.ComposeAggregateTestCheckFunc(
					viewFakeJSON(e, "views", &id, "conditions.any", `[{"field":"priority","operator":"is","value":"urgent"}]`),
					viewFakeJSON(e, "views", &id, "execution.sort_order", `"asc"`),
					viewFakeJSON(e, "views", &id, "execution.group_by", `"status"`),
					viewFakeJSON(e, "views", &id, "restriction.type", `"Group"`),
				),
			},
		},
	})
}

// One of Zendesk's standard views is adopted without changes and left in
// place on destroy.
func TestAccView_adoptStandard(t *testing.T) {
	e := newTestEnv(t)
	title := "Unassigned tickets"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_view.std
  id = %[1]q
}

resource "zendesk_view" "std" {
  title = %[1]q
  conditions = {
    all = [
      { field = "status", operator = "less_than", value = "solved" },
      { field = "assignee_id", operator = "is", value = "" },
    ]
  }
}`, title),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_view.std", plancheck.ResourceActionNoop)},
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_view.std", &id),
				resource.TestCheckResourceAttr("zendesk_view.std", "default", "true"),
				resource.TestCheckResourceAttr("zendesk_view.std", "execution.group_by", "status"),
				func(*terraform.State) error {
					if n := e.Fake.CallCount(viewUpdateRoute); n != 0 {
						return fmt.Errorf("%d updates sent while adopting, want 0", n)
					}
					return nil
				},
			),
		}},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("views", id); !ok {
				return fmt.Errorf("the standard view %s was deleted", id)
			}
			return nil
		},
	})
}

func TestAccView_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext(viewCreateRoute, 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: e.config(`
resource "zendesk_view" "test" {
  title      = %q
  conditions = { all = [{ field = "status", operator = "is", value = "new" }] }
  execution  = { columns = ["nice_id"] }
}`, title),
		Check: func(*terraform.State) error {
			n := 0
			for _, v := range e.Fake.Objects("views") {
				if v["title"] == title {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d views titled %q, want 1", n, title)
			}
			if n := e.Fake.CallCount(viewCreateRoute); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			return nil
		},
	}}})
}

func TestAccView_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(body string) string {
		return e.config(`
resource "zendesk_view" "test" {
  title = "invalid"
  %s
}`, body)
	}
	okConditions := `conditions = { all = [{ field = "status", operator = "is", value = "open" }] }`
	steps := []struct{ body, err string }{
		{`conditions = { all = [] }`, `list must contain at least 1`},
		{`conditions = { all = [{ field = "priority", operator = "is", value = "high" }] }`, `Missing a required view condition`},
		{`conditions = { all = [{ field = "status", operator = "is", value = "open" }], any = [{ field = "NEW", operator = "greater_than", value = "24" }] }`, `Time-based condition in any`},
		{`conditions = { all = [{ field = "status", operator = "is", value = "open" }], any = [{ field = "HOLD", operator = "greater_than", value = "24" }] }`, `Time-based condition in any`},
		{`conditions = { all = [{ field = "status", operator = "is", value = "open" }, { field = "custom_fields_1", operator = "is", value = "x" }] }`, `Use custom_field_id for custom ticket fields`},
		{okConditions + "\n  execution = { columns = [\"a\", \"b\", \"c\", \"d\", \"e\", \"f\", \"g\", \"h\", \"i\", \"j\", \"k\"] }", `(?s)at least 1 elements and at most.*10 elements, got: 11`},
		{okConditions + "\n  execution = { group_by = \"description\" }", `value must be none of`},
		{okConditions + "\n  execution = { sort_order = \"up\" }", `value must be one of`},
		{okConditions + "\n  execution = { group_by = \"\", group_order = \"asc\" }", `Unexpected group_order`},
		{okConditions + "\n  restriction = { type = \"Team\", ids = [\"1\"] }", `value must be one of`},
		{okConditions + "\n  restriction = { type = \"User\", ids = [\"1\", \"2\"] }", `A User restriction has one user`},
		{okConditions + "\n  restriction = { type = \"Group\", ids = [\"abc\"] }", `must be a numeric ID`},
		{okConditions + "\n  restriction = { type = \"Group\", ids = [] }", `set must contain at least 1`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.body), ExpectError: regexp.MustCompile(s.err)})
	}
	// custom_status_id meets the requirement, for accounts with custom
	// statuses.
	ts = append(ts, resource.TestStep{
		Config:             cfg(`conditions = { all = [{ field = "custom_status_id", operator = "includes", values = ["1"] }] }`),
		PlanOnly:           true,
		ExpectNonEmptyPlan: true,
	})
	e.test(resource.TestCase{Steps: ts})
}

// Zendesk validates the objects a view references.
func TestAccView_rejectedByZendesk(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(body string) string {
		return e.config(`
resource "zendesk_view" "test" {
  title      = %q
  conditions = { all = [{ field = "status", operator = "is", value = "open" }] }
  %s
}`, e.name("rejected"), body)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      cfg(`execution = { columns = ["999"] }`),
				ExpectError: regexp.MustCompile(`(?s)Zendesk rejected the view.*Ticket field 999 doesn't exist`),
			},
			{
				Config:      cfg(`restriction = { type = "Group", ids = ["12345"] }`),
				ExpectError: regexp.MustCompile(`group 12345 doesn't exist`),
			},
			{
				Config:      cfg(`execution = { columns = ["not_a_column"] }`),
				ExpectError: regexp.MustCompile(`isn't a view column`),
			},
		},
	})
}
