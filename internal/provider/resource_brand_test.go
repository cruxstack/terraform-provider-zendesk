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

// acctSeedBrand adds a brand out of band and returns its ID.
func acctSeedBrand(e *testEnv, name, subdomain string, host any) string {
	return e.Fake.Seed("brands", fake.Object{
		"name": name, "subdomain": subdomain, "host_mapping": host, "active": true, "default": false,
		"has_help_center": false, "help_center_state": "disabled", "signature_template": "{{agent.signature}}",
		"ticket_form_ids": []any{}, "is_deleted": false,
	})
}

func TestAccBrand_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	sub := e.name("acme")
	host := e.name("help") + ".example.com"
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name               = "Acme"
  subdomain          = %q
  signature_template = "Thanks, {{agent.name}}"
}`, sub),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_brand.test", &id),
					resource.TestCheckResourceAttr("zendesk_brand.test", "name", "Acme"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "subdomain", sub),
					resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", ""),
					resource.TestCheckResourceAttr("zendesk_brand.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "default", "false"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "brand_url", "https://"+sub+".zendesk.com"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "has_help_center", "false"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "help_center_state", "disabled"),
					e.fakeEquals("brands", &id, "signature_template", "Thanks, {{agent.name}}"),
					e.acctCheckLastItem("POST /api/v2/brands", "brand", func(b map[string]any) error {
						if _, ok := b["host_mapping"]; ok {
							return fmt.Errorf("create sent host_mapping %v, want it left out", b["host_mapping"])
						}
						return nil
					}),
				),
			},
			importStep("zendesk_brand.test"),
			importByStep("zendesk_brand.test", sub),
			importByStep("zendesk_brand.test", strings.ToUpper(sub)),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Acme"
  subdomain = %q
}`, sub),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: e.fakeEquals("brands", &id, "signature_template", "Thanks, {{agent.name}}"),
			},
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name         = "Acme"
  subdomain    = %q
  host_mapping = %q
}`, sub, host),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", host),
					resource.TestCheckResourceAttr("zendesk_brand.test", "brand_url", "https://"+host),
					e.fakeEquals("brands", &id, "host_mapping", host),
				),
			},
			{
				// "" removes the host mapping (sent as null) and clears a
				// string; false is sent.
				Config: e.config(`
resource "zendesk_brand" "test" {
  name               = "Acme"
  subdomain          = %q
  host_mapping       = ""
  signature_template = ""
  active             = false
}`, sub),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", ""),
					resource.TestCheckResourceAttr("zendesk_brand.test", "brand_url", "https://"+sub+".zendesk.com"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "active", "false"),
					e.fakeEquals("brands", &id, "host_mapping", nil),
					e.fakeEquals("brands", &id, "signature_template", ""),
					e.fakeEquals("brands", &id, "active", false),
					e.acctCheckLastItem("PUT /api/v2/brands/{id}", "brand", func(b map[string]any) error {
						if v, ok := b["host_mapping"]; !ok || v != nil {
							return fmt.Errorf("update sent host_mapping %v (present %t), want null", v, ok)
						}
						return nil
					}),
				),
			},
			{
				// A new subdomain updates the brand in place.
				Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Acme Support"
  subdomain = "%s-2"
}`, sub),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_brand.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPtr("zendesk_brand.test", "id", &id),
					resource.TestCheckResourceAttr("zendesk_brand.test", "brand_url", "https://"+sub+"-2.zendesk.com"),
					resource.TestCheckResourceAttr("zendesk_brand.test", "active", "false"),
					e.fakeEquals("brands", &id, "subdomain", sub+"-2"),
					e.fakeEquals("brands", &id, "name", "Acme Support"),
				),
			},
		},
		CheckDestroy: e.acctCheckGone("brands", &id),
	})
}

func TestAccBrand_drift(t *testing.T) {
	e := newTestEnv(t)
	sub := e.name("drift")
	host := e.name("ui") + ".example.com"
	var id string
	cfg := e.config(`
resource "zendesk_brand" "test" {
  name      = "Managed"
  subdomain = %q
}`, sub)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_brand.test", &id)},
			{
				// A host mapping added in the UI is kept, since it's omitted.
				PreConfig: func() {
					e.Fake.Mutate("brands", id, func(o fake.Object) {
						o["name"] = "Renamed in the UI"
						o["host_mapping"] = host
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_brand.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("brands", &id, "name", "Managed"),
					e.fakeEquals("brands", &id, "host_mapping", host),
					resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", host),
					resource.TestCheckResourceAttr("zendesk_brand.test", "brand_url", "https://"+host),
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("brands", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_brand.test", plancheck.ResourceActionCreate)},
				},
				Check: func(s *terraform.State) error {
					newID, err := idOf(s, "zendesk_brand.test")
					if err == nil && newID == id {
						err = fmt.Errorf("the brand kept ID %s after it was deleted", id)
					}
					return err
				},
			},
		},
	})
}

func TestAccBrand_softDelete(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.BrandSoftDelete = true
	sub := e.name("soft")
	var id string
	cfg := e.config(`
resource "zendesk_brand" "test" {
  name      = "Soft"
  subdomain = %q
}`, sub)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_brand.test", &id)},
			{
				// A brand deleted in the UI stays readable, marked deleted.
				PreConfig: func() { e.Fake.Mutate("brands", id, func(o fake.Object) { o["is_deleted"] = true }) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_brand.test", plancheck.ResourceActionCreate)},
				},
				Check: captureID("zendesk_brand.test", &id),
			},
			// The deleted brand with the same subdomain is ignored.
			importByStep("zendesk_brand.test", sub),
		},
		CheckDestroy: e.checkFake("brands", &id, func(o fake.Object) error {
			if o["is_deleted"] != true {
				return fmt.Errorf("brand %s was not deleted", id)
			}
			return nil
		}),
	})
}

func TestAccBrand_hostMappingEmptyString(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.BrandHostMappingEmpty = true
	sub := e.name("empty")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name         = "Empty"
  subdomain    = %q
  host_mapping = "%s.example.com"
}`, sub, sub),
				Check: captureID("zendesk_brand.test", &id),
			},
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name         = "Empty"
  subdomain    = %q
  host_mapping = ""
}`, sub),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", ""),
					e.fakeEquals("brands", &id, "host_mapping", nil),
				),
			},
			importStep("zendesk_brand.test"),
		},
	})
}

// Zendesk lowercases the host mapping; the configured form is kept.
func TestAccBrand_hostMappingCase(t *testing.T) {
	e := newTestEnv(t)
	sub := e.name("case")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_brand" "test" {
  name         = "Case"
  subdomain    = %q
  host_mapping = "Help.%s.Example.com"
}`, sub, sub),
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_brand.test", &id),
				resource.TestCheckResourceAttr("zendesk_brand.test", "host_mapping", "Help."+sub+".Example.com"),
				e.fakeEquals("brands", &id, "host_mapping", "help."+sub+".example.com"),
			),
		}},
	})
}

func TestAccBrand_defaultBrandOnlyLeavesState(t *testing.T) {
	e := newTestEnv(t)
	defaultID := fake.IDString(fake.DefaultBrandID)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_brand.main
  id = %q
}

resource "zendesk_brand" "main" {
  name      = "Example"
  subdomain = %q
}`, fake.Subdomain, fake.Subdomain),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_brand.main", "id", defaultID),
					resource.TestCheckResourceAttr("zendesk_brand.main", "default", "true"),
					resource.TestCheckResourceAttr("zendesk_brand.main", "has_help_center", "true"),
					resource.TestCheckResourceAttr("zendesk_brand.main", "help_center_state", "enabled"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			o, ok := e.Fake.Object("brands", defaultID)
			if !ok || o["is_deleted"] == true {
				return fmt.Errorf("the default brand was deleted")
			}
			if n := e.Fake.CallCount("DELETE /api/v2/brands/{id}"); n != 0 {
				return fmt.Errorf("%d brand deletes sent, want 0", n)
			}
			return nil
		},
	})
}

// An all-digit subdomain is first tried as an ID; when no brand has that
// ID, it is matched as a subdomain.
func TestAccBrand_importNumericSubdomain(t *testing.T) {
	e := newTestEnv(t)
	id := acctSeedBrand(e, "Digits", "20261205", nil)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_brand.digits
  id = "20261205"
}

resource "zendesk_brand" "digits" {
  name      = "Digits"
  subdomain = "20261205"
}`),
				Check: resource.TestCheckResourceAttr("zendesk_brand.digits", "id", id),
			},
			importByStep("zendesk_brand.digits", id),
		},
	})
}

func TestAccBrand_importErrors(t *testing.T) {
	e := newTestEnv(t)
	acctSeedBrand(e, "Twin", "twin", nil)
	acctSeedBrand(e, "Twin", "TWIN", nil)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_brand.missing
  id = "no-such-brand"
}

resource "zendesk_brand" "missing" {
  name      = "Missing"
  subdomain = "no-such-brand"
}`),
				ExpectError: regexp.MustCompile(`no zendesk_brand has the ID or name "no-such-brand"`),
			},
			{
				Config: e.config(`
import {
  to = zendesk_brand.twin
  id = "Twin"
}

resource "zendesk_brand" "twin" {
  name      = "Twin"
  subdomain = "twin"
}`),
				ExpectError: regexp.MustCompile(`2 objects of type zendesk_brand are named "Twin"`),
			},
		},
	})
}

// With an agent's credential, Zendesk leaves host_mapping out of brands.
// The mapping must survive an update rather than be cleared.
func TestAccBrand_agentKeepsHiddenHostMapping(t *testing.T) {
	e := newTestEnv(t)
	sub := e.name("agent")
	host := sub + ".example.com"
	id := acctSeedBrand(e, "Agent", sub, host)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.acctConfigAs(fake.AgentToken, `
import {
  to = zendesk_brand.test
  id = %q
}

resource "zendesk_brand" "test" {
  name      = "Agent renamed"
  subdomain = %q
}`, id, sub),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr("zendesk_brand.test", "host_mapping"),
					e.fakeEquals("brands", &id, "name", "Agent renamed"),
					e.fakeEquals("brands", &id, "host_mapping", host),
				),
			},
		},
	})
}

func TestAccBrand_validation(t *testing.T) {
	e := newTestEnv(t)
	taken := e.name("taken")
	acctSeedBrand(e, "Taken", taken, nil)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Bad"
  subdomain = "Not_Valid"
}`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`must be lowercase letters, digits and hyphens`),
			},
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name      = ""
  subdomain = "valid"
}`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Attribute name string length must be at least 1`),
			},
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Clash"
  subdomain = %q
}`, taken),
				ExpectError: regexp.MustCompile(`Subdomain: has already been taken`),
			},
			{
				Config: e.config(`
resource "zendesk_brand" "test" {
  name         = "Bad host"
  subdomain    = %q
  host_mapping = "not a host"
}`, e.name("badhost")),
				ExpectError: regexp.MustCompile(`Host mapping: is invalid`),
			},
		},
	})
}

func TestAccBrand_createForbiddenHint(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.FailNext("POST /api/v2/brands", 1, fake.Failure{Status: http.StatusForbidden, Code: "Forbidden", Description: "You do not have access"})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Gated"
  subdomain = %q
}`, e.name("gated")),
			ExpectError: regexp.MustCompile(`(?s)plan that includes multiple brands.*HTTP 403`),
		}},
	})
}

func TestAccBrand_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	sub := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/brands", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_brand" "test" {
  name      = "Once"
  subdomain = %q
}`, sub),
			Check: func(*terraform.State) error {
				n := 0
				for _, b := range e.Fake.Objects("brands") {
					if b["subdomain"] == sub {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("%d brands with subdomain %q, want 1", n, sub)
				}
				return nil
			},
		}},
	})
}
