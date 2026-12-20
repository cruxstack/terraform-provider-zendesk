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

// acctSeedStatus adds a custom status out of band and returns its ID.
func acctSeedStatus(e *testEnv, category, label string, active bool) string {
	o := fake.Object{"status_category": category, "active": active, "default": false}
	fake.SetStatusText(o, "agent_label", label)
	fake.SetStatusText(o, "end_user_label", label)
	fake.SetStatusText(o, "description", "")
	fake.SetStatusText(o, "end_user_description", "")
	return e.Fake.Seed("custom_statuses", o)
}

// acctCountStatuses counts statuses with an agent label in a category.
func acctCountStatuses(e *testEnv, category, label string) int {
	n := 0
	for _, o := range e.Fake.Objects("custom_statuses") {
		if o["status_category"] == category && o["raw_agent_label"] == label {
			n++
		}
	}
	return n
}

// acctCheckDeactivated checks that a custom status is kept, inactive.
func (e *testEnv) acctCheckDeactivated(id *string) resource.TestCheckFunc {
	return e.checkFake("custom_statuses", id, func(o fake.Object) error {
		if o["active"] != false {
			return fmt.Errorf("custom status %s is still active", *id)
		}
		return nil
	})
}

func TestAccCustomStatus_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	label := e.name("vendor")
	var id, firstID string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category      = "pending"
  agent_label          = %q
  end_user_label       = "Waiting on a partner"
  description          = "Waiting for a vendor"
  end_user_description = "We are waiting on a partner"
}`, label),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_custom_status.test", &id),
					captureID("zendesk_custom_status.test", &firstID),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "status_category", "pending"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "agent_label", label),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "end_user_label", "Waiting on a partner"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "default", "false"),
					e.fakeEquals("custom_statuses", &id, "raw_description", "Waiting for a vendor"),
					e.fakeEquals("custom_statuses", &id, "end_user_description", "We are waiting on a partner"),
				),
			},
			importStep("zendesk_custom_status.test"),
			importByStep("zendesk_custom_status.test", label),
			importByStep("zendesk_custom_status.test", strings.ToUpper(label)),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "pending"
  agent_label     = %q
}`, label),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "description", "Waiting for a vendor"),
					e.fakeEquals("custom_statuses", &id, "description", "Waiting for a vendor"),
				),
			},
			{
				// "" clears a description; false is sent.
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category      = "pending"
  agent_label          = "%s-renamed"
  description          = ""
  end_user_description = ""
  active               = false
}`, label),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "agent_label", label+"-renamed"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "active", "false"),
					e.fakeEquals("custom_statuses", &id, "agent_label", label+"-renamed"),
					e.fakeEquals("custom_statuses", &id, "description", ""),
					e.fakeEquals("custom_statuses", &id, "end_user_description", ""),
					e.fakeEquals("custom_statuses", &id, "active", false),
					e.fakeEquals("custom_statuses", &id, "end_user_label", "Waiting on a partner"),
				),
			},
			{
				// The category can't change: the status is replaced, and the old
				// one deactivated.
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = "%s-renamed"
  end_user_label  = "In progress"
}`, label),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_custom_status.test", plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_custom_status.test", &id),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "status_category", "open"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "active", "true"),
					e.fakeEquals("custom_statuses", &id, "status_category", "open"),
					e.acctCheckDeactivated(&firstID),
					func(*terraform.State) error {
						if id == firstID {
							return fmt.Errorf("the status was not replaced")
						}
						return nil
					},
				),
			},
		},
		CheckDestroy: e.acctCheckDeactivated(&id),
	})
}

func TestAccCustomStatus_drift(t *testing.T) {
	e := newTestEnv(t)
	label := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
  end_user_label  = "Working on it"
}`, label)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_custom_status.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("custom_statuses", id, func(o fake.Object) {
						fake.SetStatusText(o, "end_user_label", "Changed in the UI")
						o["active"] = false
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_custom_status.test", plancheck.ResourceActionUpdate)},
				},
				// active is omitted, so Zendesk's false is kept.
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("custom_statuses", &id, "end_user_label", "Working on it"),
					e.fakeEquals("custom_statuses", &id, "active", false),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("custom_statuses", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_custom_status.test", plancheck.ResourceActionCreate)},
				},
				Check: func(*terraform.State) error {
					if n := acctCountStatuses(e, "open", label); n != 1 {
						return fmt.Errorf("%d statuses labeled %q, want 1", n, label)
					}
					return nil
				},
			},
		},
	})
}

// end_user_label is documented as required on create. When it is
// omitted, the provider sends the agent label.
func TestAccCustomStatus_endUserLabelOmitted(t *testing.T) {
	for _, optional := range []bool{false, true} {
		t.Run(fmt.Sprintf("optional=%t", optional), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Accounts.StatusEndUserLabelOptional = optional
			label := e.name("short")
			var id string
			e.test(resource.TestCase{
				Steps: []resource.TestStep{{
					Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "solved"
  agent_label     = %q
}`, label),
					Check: resource.ComposeAggregateTestCheckFunc(
						captureID("zendesk_custom_status.test", &id),
						resource.TestCheckResourceAttr("zendesk_custom_status.test", "end_user_label", label),
						resource.TestCheckResourceAttr("zendesk_custom_status.test", "description", ""),
						e.fakeEquals("custom_statuses", &id, "end_user_label", label),
					),
				}},
			})
		})
	}
}

// Destroy deactivates; creating the status again reactivates it.
func TestAccCustomStatus_reactivates(t *testing.T) {
	for _, unique := range []bool{false, true} {
		t.Run(fmt.Sprintf("uniqueLabels=%t", unique), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Accounts.StatusUniqueAgentLabels = unique
			label := e.name("again")
			var id string
			cfg := e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "hold"
  agent_label     = %q
  end_user_label  = "On hold"
  description     = "first"
}`, label)
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{Config: cfg, Check: captureID("zendesk_custom_status.test", &id)},
					{
						Config: e.config(`# removed`),
						Check:  e.acctCheckDeactivated(&id),
					},
					{
						Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "hold"
  agent_label     = %q
  end_user_label  = "On hold"
  description     = "second"
}`, label),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttrPtr("zendesk_custom_status.test", "id", &id),
							resource.TestCheckResourceAttr("zendesk_custom_status.test", "active", "true"),
							e.fakeEquals("custom_statuses", &id, "active", true),
							e.fakeEquals("custom_statuses", &id, "description", "second"),
							func(*terraform.State) error {
								if n := acctCountStatuses(e, "hold", label); n != 1 {
									return fmt.Errorf("%d statuses labeled %q, want 1", n, label)
								}
								if n := e.Fake.CallCount("POST /api/v2/custom_statuses"); n != 1 {
									return fmt.Errorf("%d creates sent, want 1", n)
								}
								return nil
							},
						),
					},
				},
				CheckDestroy: e.acctCheckDeactivated(&id),
			})
		})
	}
}

func TestAccCustomStatus_duplicates(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.StatusUniqueAgentLabels = true
	active := e.name("active")
	activeID := acctSeedStatus(e, "open", active, true)
	twin := e.name("twin")
	a := acctSeedStatus(e, "open", twin, false)
	b := acctSeedStatus(e, "open", twin, false)
	other := e.name("other")
	acctSeedStatus(e, "pending", other, true)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
  end_user_label  = "Open"
}`, active),
				ExpectError: regexp.MustCompile(fmt.Sprintf(`(?s)An active custom status labeled %q already exists.*ID %s.*import \{`, active, activeID)),
			},
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
  end_user_label  = "Open"
}`, twin),
				ExpectError: regexp.MustCompile(fmt.Sprintf(`(?s)Inactive custom statuses %s, %s have the same label`, a, b)),
			},
			{
				// Agent labels are unique across categories.
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
  end_user_label  = "Open"
}`, other),
				ExpectError: regexp.MustCompile(`(?s)already use the label.*import the existing status.*Agent label: has already been taken`),
			},
		},
	})
}

// A new category replaces the status; the old one keeps its label.
func TestAccCustomStatus_categoryChangeWarns(t *testing.T) {
	e := newTestEnv(t)
	label := e.name("moving")
	cfg := func(category string) string {
		return e.config(`
resource "zendesk_custom_status" "test" {
  status_category = %q
  agent_label     = %q
  end_user_label  = "Moving"
}`, category, label)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg("open")},
			{
				Config: cfg("pending"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_custom_status.test", plancheck.ResourceActionDestroyBeforeCreate)},
				},
			},
		},
	})
}

func TestAccCustomStatus_defaultStatus(t *testing.T) {
	e := newTestEnv(t)
	openID := fake.IDString(fake.SystemStatusID("open"))
	cfg := `
import {
  to = zendesk_custom_status.open
  id = "Open"
}

resource "zendesk_custom_status" "open" {
  status_category = "open"
  agent_label     = "Open"
  %s
}`
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(cfg, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_custom_status.open", "id", openID),
					resource.TestCheckResourceAttr("zendesk_custom_status.open", "default", "true"),
					resource.TestCheckResourceAttr("zendesk_custom_status.open", "end_user_label", "Open"),
				),
			},
			{
				Config:      e.config(cfg, "active = false"),
				ExpectError: regexp.MustCompile(`Zendesk can't deactivate a default status`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			o, ok := e.Fake.Object("custom_statuses", openID)
			if !ok || o["active"] != true {
				return fmt.Errorf("the default open status was deactivated or deleted")
			}
			return nil
		},
	})
}

// A status that became its category's default after the last refresh is
// only removed from state on destroy.
func TestAccCustomStatus_becameDefaultBeforeDestroy(t *testing.T) {
	e := newTestEnv(t)
	label := e.name("promoted")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "new"
  agent_label     = %q
  end_user_label  = "Received"
}`, label),
				Check: captureID("zendesk_custom_status.test", &id),
			},
			{
				PreConfig: func() {
					e.Fake.Inject = func(c fake.Call) *fake.Failure {
						if c.Route == "PUT /api/v2/custom_statuses/{id}" {
							e.Fake.Mutate("custom_statuses", id, func(o fake.Object) { o["default"] = true })
						}
						return nil
					}
				},
				Config: e.config(`# removed`),
				Check: e.checkFake("custom_statuses", &id, func(o fake.Object) error {
					if o["active"] != true {
						return fmt.Errorf("the default status %s was deactivated", id)
					}
					return nil
				}),
			},
		},
	})
}

func TestAccCustomStatus_dynamicContent(t *testing.T) {
	e := newTestEnv(t)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "pending"
  agent_label     = "{{dc.awaiting_vendor}}"
  end_user_label  = "{{dc.awaiting_reply}}"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_custom_status.test", &id),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "agent_label", "{{dc.awaiting_vendor}}"),
					resource.TestCheckResourceAttr("zendesk_custom_status.test", "end_user_label", "{{dc.awaiting_reply}}"),
					e.fakeEquals("custom_statuses", &id, "agent_label", "Awaiting vendor"),
					e.fakeEquals("custom_statuses", &id, "raw_agent_label", "{{dc.awaiting_vendor}}"),
				),
			},
			importStep("zendesk_custom_status.test"),
			// Import matches the label agents see, or the placeholder.
			importByStep("zendesk_custom_status.test", "Awaiting vendor"),
			importByStep("zendesk_custom_status.test", "{{dc.awaiting_vendor}}"),
		},
	})
}

func TestAccCustomStatus_validation(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "closed"
  agent_label     = "Closed"
}`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Attribute status_category value must be one of`),
			},
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = ""
}`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Attribute agent_label string length must be at least 1`),
			},
			{
				Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
}`, strings.Repeat("x", 49)),
				ExpectError: regexp.MustCompile(`Agent label: is too long \(maximum is\s+48 characters\)`),
			},
		},
	})
}

func TestAccCustomStatus_holdDisabled(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MutateAccountSettings(func(s fake.Object) { s["tickets"] = fake.Object{"status_hold": false} })
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "hold"
  agent_label     = %q
}`, e.name("hold")),
			ExpectError: regexp.MustCompile(`hold is not\s+enabled for the account`),
		}},
	})
}

func TestAccCustomStatus_forbiddenHint(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.FailNext("GET /api/v2/custom_statuses", 1, fake.Failure{Status: http.StatusForbidden, Code: "Forbidden", Description: "Custom statuses are not enabled"})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
}`, e.name("gated")),
			ExpectError: regexp.MustCompile(`(?s)must be activated in the account's ticket settings.*HTTP 403`),
		}},
	})
}

func TestAccCustomStatus_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	label := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/custom_statuses", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_custom_status" "test" {
  status_category = "open"
  agent_label     = %q
  description     = "once"
}`, label),
			Check: func(*terraform.State) error {
				if n := acctCountStatuses(e, "open", label); n != 1 {
					return fmt.Errorf("%d statuses labeled %q, want 1", n, label)
				}
				return nil
			},
		}},
	})
}
