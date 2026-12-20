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

func ruleCategoryConfig(e *testEnv, name string) string {
	return e.config(`
resource "zendesk_trigger_category" "test" {
  name = %q
}`, name)
}

func TestAccTriggerCategory_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("routing")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      ruleCategoryConfig(e, ""),
				ExpectError: regexp.MustCompile(`string length must be at least 1`),
			},
			{
				Config: ruleCategoryConfig(e, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_trigger_category.test", &id),
					resource.TestCheckResourceAttr("zendesk_trigger_category.test", "name", name),
					e.fakeEquals("trigger_categories", &id, "name", name),
				),
			},
			importStep("zendesk_trigger_category.test"),
			importByStep("zendesk_trigger_category.test", name),
			{
				Config: ruleCategoryConfig(e, name+"-renamed"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr("zendesk_trigger_category.test", "id", &id),
					e.fakeEquals("trigger_categories", &id, "name", name+"-renamed"),
					func(*terraform.State) error {
						if n := e.Fake.CallCount("PATCH /api/v2/trigger_categories/{id}"); n != 1 {
							return fmt.Errorf("%d PATCH calls, want 1", n)
						}
						return nil
					},
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("trigger_categories", id); ok {
				return fmt.Errorf("category %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccTriggerCategory_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	var id string
	cfg := ruleCategoryConfig(e, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_trigger_category.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("trigger_categories", id, func(o fake.Object) { o["name"] = "changed in the UI" })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger_category.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("trigger_categories", &id, "name", name),
			},
			{
				PreConfig: func() { e.Fake.Remove("trigger_categories", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_trigger_category.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

// Zendesk refuses to delete a category with active triggers; its inactive
// triggers are deleted with it, or moved by a quirk.
func TestAccTriggerCategory_destroyWithTriggers(t *testing.T) {
	for _, moves := range []bool{false, true} {
		t.Run(fmt.Sprintf("moves=%t", moves), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Rules.CategoryDeleteMovesInactive = moves
			var id, active, inactive string
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: ruleCategoryConfig(e, e.name("busy")),
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_trigger_category.test", &id),
							func(*terraform.State) error {
								active = ruleSeedTrigger(e, e.name("active"), id, 1, true)
								inactive = ruleSeedTrigger(e, e.name("inactive"), id, 2, false)
								return nil
							},
						),
					},
					{
						Config:      e.config(""),
						ExpectError: regexp.MustCompile(`(?s)still has active triggers.*TriggerCategoryNotEmpty`),
					},
					{
						PreConfig: func() { e.Fake.Mutate("triggers", active, func(o fake.Object) { o["active"] = false }) },
						Config:    e.config(""),
						Check: func(*terraform.State) error {
							if _, ok := e.Fake.Object("trigger_categories", id); ok {
								return fmt.Errorf("category %s was not deleted", id)
							}
							for _, tid := range []string{active, inactive} {
								o, ok := e.Fake.Object("triggers", tid)
								switch {
								case !moves && ok:
									return fmt.Errorf("inactive trigger %s was not deleted with its category", tid)
								case moves && !ok:
									return fmt.Errorf("inactive trigger %s was deleted", tid)
								case moves && fake.IDString(o["category_id"]) != ruleDefaultCategoryID(e):
									return fmt.Errorf("inactive trigger %s is in category %v", tid, o["category_id"])
								}
							}
							return nil
						},
					},
				},
			})
		})
	}
}

// A managed inactive trigger whose category is deleted in the UI is either
// gone with it or moved to another category.
func TestAccTriggerCategory_deletedWithInactiveTrigger(t *testing.T) {
	for _, moves := range []bool{false, true} {
		t.Run(fmt.Sprintf("moves=%t", moves), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Rules.CategoryDeleteMovesInactive = moves
			cfg := e.config(`
resource "zendesk_trigger_category" "test" {
  name = %q
}

resource "zendesk_trigger" "test" {
  title       = %q
  active      = false
  category_id = zendesk_trigger_category.test.id
  conditions  = { all = [{ field = "priority", operator = "is", value = "urgent" }] }
  actions     = [{ field = "current_tags", value = "urgent" }]
}`, e.name("cat"), e.name("parked"))
			var catID, triggerID string
			triggerAction := plancheck.ResourceActionCreate
			if moves {
				triggerAction = plancheck.ResourceActionUpdate
			}
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: cfg,
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_trigger_category.test", &catID),
							captureID("zendesk_trigger.test", &triggerID),
						),
					},
					{
						PreConfig: func() {
							resp := ruleDo(e, http.MethodDelete, "/api/v2/trigger_categories/"+catID, nil)
							if resp != http.StatusNoContent {
								t.Fatalf("deleting the category in the UI returned %d", resp)
							}
						},
						Config: cfg,
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{
								plancheck.ExpectResourceAction("zendesk_trigger_category.test", plancheck.ResourceActionCreate),
								plancheck.ExpectResourceAction("zendesk_trigger.test", triggerAction),
							},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_trigger_category.test", &catID),
							captureID("zendesk_trigger.test", &triggerID),
							e.checkFake("triggers", &triggerID, func(o fake.Object) error {
								if got := fake.IDString(o["category_id"]); got != catID {
									return fmt.Errorf("trigger %s is in category %s, want %s", triggerID, got, catID)
								}
								return nil
							}),
						),
					},
				},
			})
		})
	}
}

func TestAccTriggerCategory_errors(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		e := newTestEnv(t)
		e.Fake.Quirks.Rules.CategoriesDisabled = true
		e.test(resource.TestCase{Steps: []resource.TestStep{{
			Config:      ruleCategoryConfig(e, e.name("off")),
			ExpectError: regexp.MustCompile(`(?s)aren't turned on.*TriggerCategoriesNotEnabled`),
		}}})
	})
	t.Run("limit", func(t *testing.T) {
		e := newTestEnv(t)
		e.Fake.Quirks.Rules.CategoryLimit = 1
		e.test(resource.TestCase{Steps: []resource.TestStep{{
			Config:      ruleCategoryConfig(e, e.name("full")),
			ExpectError: regexp.MustCompile(`(?s)limit of trigger\s+categories.*ProductLimitExceeded`),
		}}})
	})
	t.Run("ambiguous import", func(t *testing.T) {
		e := newTestEnv(t)
		name := e.name("twin")
		for i := 0; i < 2; i++ {
			e.Fake.Seed("trigger_categories", fake.Object{"id": fmt.Sprint(900 + i), "name": name, "position": int64(5 + i)})
		}
		e.test(resource.TestCase{Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_trigger_category.test
  id = %[1]q
}

resource "zendesk_trigger_category" "test" {
  name = %[1]q
}`, name),
			ExpectError: regexp.MustCompile(`(?s)2 objects of type zendesk_trigger_category are named .*IDs 900, 901`),
		}}})
	})
}

func TestAccTriggerCategory_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/trigger_categories", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{Steps: []resource.TestStep{{
		Config: ruleCategoryConfig(e, name),
		Check: func(*terraform.State) error {
			n := 0
			for _, c := range e.Fake.Objects("trigger_categories") {
				if c["name"] == name {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("%d categories named %q, want 1", n, name)
			}
			if n := e.Fake.CallCount("POST /api/v2/trigger_categories"); n != 1 {
				return fmt.Errorf("%d creates sent, want 1", n)
			}
			return nil
		},
	}}})
}
