// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccGroup_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("tier2")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_group" "test" {
  name        = %q
  description = "Escalations"
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_group.test", &id),
					resource.TestCheckResourceAttr("zendesk_group.test", "name", name),
					resource.TestCheckResourceAttr("zendesk_group.test", "description", "Escalations"),
					resource.TestCheckResourceAttr("zendesk_group.test", "is_public", "true"),
					resource.TestCheckResourceAttr("zendesk_group.test", "default", "false"),
					e.fakeEquals("groups", &id, "description", "Escalations"),
				),
			},
			importStep("zendesk_group.test"),
			importByStep("zendesk_group.test", name),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_group" "test" {
  name = %q
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_group.test", "description", "Escalations"),
					e.fakeEquals("groups", &id, "description", "Escalations"),
				),
			},
			{
				// "" clears a string; false is sent.
				Config: e.config(`
resource "zendesk_group" "test" {
  name        = "%s-renamed"
  description = ""
  is_public   = false
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_group.test", "name", name+"-renamed"),
					resource.TestCheckResourceAttr("zendesk_group.test", "description", ""),
					resource.TestCheckResourceAttr("zendesk_group.test", "is_public", "false"),
					e.fakeEquals("groups", &id, "description", ""),
					e.fakeEquals("groups", &id, "is_public", false),
				),
			},
			{
				Config: e.config(`
resource "zendesk_group" "test" {
  name      = "%s-renamed"
  is_public = true
}`, name),
				ExpectError: regexp.MustCompile(`can't make a private group public`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			o, ok := e.Fake.Object("groups", id)
			if !ok || o["deleted"] != true {
				return fmt.Errorf("group %s was not deleted", id)
			}
			return nil
		},
	})
}

func TestAccGroup_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_group" "test" {
  name        = %q
  description = "managed"
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_group.test", &id)},
			{
				PreConfig: func() {
					e.Fake.Mutate("groups", id, func(o fake.Object) { o["description"] = "changed in the UI" })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_group.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("groups", &id, "description", "managed"),
			},
			{
				// A group deleted in the UI is recreated.
				PreConfig: func() { e.Fake.Mutate("groups", id, func(o fake.Object) { o["deleted"] = true }) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_group.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccGroup_defaultGroupOnlyLeavesState(t *testing.T) {
	e := newTestEnv(t)
	defaultID := fake.IDString(fake.DefaultGroupID)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_group.support
  id = "Support"
}

resource "zendesk_group" "support" {
  name = "Support"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_group.support", "id", defaultID),
					resource.TestCheckResourceAttr("zendesk_group.support", "default", "true"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			o, ok := e.Fake.Object("groups", defaultID)
			if !ok || o["deleted"] == true {
				return fmt.Errorf("the default group was deleted")
			}
			return nil
		},
	})
}

func TestAccGroup_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	// The create lands, but the response is lost.
	e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_group" "test" {
  name        = %q
  description = "once"
}`, name),
			Check: func(*terraform.State) error {
				if n := countGroups(e, name); n != 1 {
					return fmt.Errorf("%d groups named %q, want 1", n, name)
				}
				if n := e.Fake.CallCount("POST /api/v2/groups"); n != 1 {
					return fmt.Errorf("%d creates sent, want 1", n)
				}
				return nil
			},
		}},
	})
}

func TestAccGroup_ambiguousCreateRetries(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("dropped")
	// The connection drops before the create lands.
	e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Drop: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_group" "test" {
  name = %q
}`, name),
			Check: func(*terraform.State) error {
				if n := countGroups(e, name); n != 1 {
					return fmt.Errorf("%d groups named %q, want 1", n, name)
				}
				if n := e.Fake.CallCount("POST /api/v2/groups"); n != 2 {
					return fmt.Errorf("%d creates sent, want 2", n)
				}
				return nil
			},
		}},
	})
}

func TestAccGroup_rateLimited(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("limited")
	e.Fake.FailNext("POST /api/v2/groups", 2, fake.Failure{Status: http.StatusTooManyRequests, RetryAfter: 50 * time.Millisecond})
	e.Fake.FailNext("GET /api/v2/groups", 1, fake.Failure{Status: http.StatusServiceUnavailable, RetryAfter: 20 * time.Millisecond})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_group" "test" {
  name = %q
}`, name),
			Check: func(*terraform.State) error {
				if n := countGroups(e, name); n != 1 {
					return fmt.Errorf("%d groups named %q, want 1", n, name)
				}
				return nil
			},
		}},
	})
}

func countGroups(e *testEnv, name string) int {
	n := 0
	for _, g := range e.Fake.Objects("groups") {
		if g["name"] == name && g["deleted"] != true {
			n++
		}
	}
	return n
}
