// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccOrganizationField_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	key := fieldKey(e, "region")
	var id, emea string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_organization_field" "test" {
  key   = %q
  type  = "multiselect"
  title = "Regions"
  custom_field_options = [
    { name = "EMEA", value = "emea" },
    { name = "Americas", value = "amer" },
  ]
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_organization_field.test", &id),
					fieldCaptureAttr("zendesk_organization_field.test", "custom_field_options.0.id", &emea),
					resource.TestCheckResourceAttr("zendesk_organization_field.test", "description", ""),
					e.fakeEquals("organization_fields", &id, "type", "multiselect"),
					e.fieldCheckOptions("organization_fields", &id, "emea", "amer"),
				),
			},
			importStep("zendesk_organization_field.test"),
			importByStep("zendesk_organization_field.test", key),
			{
				// Organization fields have no tagger type.
				Config: e.config(`
resource "zendesk_organization_field" "test" {
  key   = %q
  type  = "tagger"
  title = "Sales regions"
  custom_field_options = [{ name = "Europe", value = "emea" }]
}`, key),
				ExpectError: fieldErr("value must be one of"),
			},
			{
				Config: e.config(`
resource "zendesk_organization_field" "test" {
  key         = %q
  type        = "multiselect"
  title       = "Sales regions"
  description = "Where they buy"
  custom_field_options = [
    { name = "Europe", value = "emea" },
    { name = "APAC", value = "apac" },
  ]
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("organization_fields", &id, "description", "Where they buy"),
					e.fieldCheckOptions("organization_fields", &id, "emea", "apac"),
					e.fieldCheckOptionID("organization_fields", &id, "emea", &emea),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("organization_fields", id, func(o fake.Object) { o["active"] = false })
				},
				Config: e.config(`
resource "zendesk_organization_field" "test" {
  key    = %q
  type   = "multiselect"
  title  = "Sales regions"
  active = true
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_organization_field.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("organization_fields", &id, "active", true),
			},
			{
				Config: e.config(`
resource "zendesk_organization_field" "test" {
  key   = %q
  type  = "dropdown"
  title = "Sales regions"
  custom_field_options = [{ name = "Europe", value = "emea" }]
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_organization_field.test", plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					fieldProfileGone(e, "organization_fields", &id),
					captureID("zendesk_organization_field.test", &id),
				),
			},
		},
		CheckDestroy: fieldProfileGone(e, "organization_fields", &id),
	})
}
