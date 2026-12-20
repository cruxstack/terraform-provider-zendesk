// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func fieldProfileGone(e *testEnv, kind string, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object(kind, *id); ok {
			return fmt.Errorf("%s %s was not deleted", kind, *id)
		}
		return nil
	}
}

func TestAccUserField_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	key := fieldKey(e, "plan")
	var id, gold string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key         = %q
  type        = "tagger"
  title       = "Support plan"
  description = "The plan bought"
  custom_field_options = [
    { name = "Gold", value = "gold" },
    { name = "Silver", value = "silver" },
  ]
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_user_field.test", &id),
					fieldCaptureAttr("zendesk_user_field.test", "custom_field_options.0.id", &gold),
					// Zendesk reports a tagger user field as a dropdown.
					resource.TestCheckResourceAttr("zendesk_user_field.test", "type", "tagger"),
					resource.TestCheckResourceAttr("zendesk_user_field.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_user_field.test", "system", "false"),
					e.fakeEquals("user_fields", &id, "type", "dropdown"),
					e.fakeEquals("user_fields", &id, "description", "The plan bought"),
					e.fieldCheckOptions("user_fields", &id, "gold", "silver"),
				),
			},
			importStep("zendesk_user_field.test", "type"),
			importByStep("zendesk_user_field.test", key, "type"),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = %q
  type  = "dropdown"
  title = "Support plan"
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				// "" and false reach Zendesk; options update in place by value.
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key         = %q
  type        = "dropdown"
  title       = "Plan"
  description = ""
  active      = false
  custom_field_options = [
    { name = "Bronze", value = "bronze" },
    { name = "Gold plan", value = "gold" },
  ]
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("user_fields", &id, "description", ""),
					e.fakeEquals("user_fields", &id, "active", false),
					e.fakeEquals("user_fields", &id, "title", "Plan"),
					e.fieldCheckOptions("user_fields", &id, "bronze", "gold"),
					e.fieldCheckOptionID("user_fields", &id, "gold", &gold),
					resource.TestCheckResourceAttrPtr("zendesk_user_field.test", "custom_field_options.1.id", &gold),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("user_fields", id, func(o fake.Object) { o["title"], o["raw_title"] = "UI", "UI" })
				},
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = %q
  type  = "dropdown"
  title = "Plan"
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_user_field.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("user_fields", &id, "title", "Plan"),
			},
			{
				PreConfig: func() { e.Fake.Remove("user_fields", id) },
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = %q
  type  = "dropdown"
  title = "Plan"
  custom_field_options = [{ name = "Gold", value = "gold" }]
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_user_field.test", plancheck.ResourceActionCreate)},
				},
				Check: captureID("zendesk_user_field.test", &id),
			},
			{
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = "%s_2"
  type  = "dropdown"
  title = "Plan"
  custom_field_options = [{ name = "Gold", value = "gold" }]
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_user_field.test", plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: captureID("zendesk_user_field.test", &id),
			},
		},
		CheckDestroy: fieldProfileGone(e, "user_fields", &id),
	})
}

func TestAccUserField_keepTaggerType(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Fields.KeepTaggerType = true
	key := fieldKey(e, "tagger")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = %q
  type  = "tagger"
  title = "Tier"
  custom_field_options = [{ name = "One", value = "one" }]
}`, key),
				Check: resource.TestCheckResourceAttr("zendesk_user_field.test", "type", "tagger"),
			},
			{
				// dropdown and tagger are one type: no replacement.
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = %q
  type  = "dropdown"
  title = "Tier"
}`, key),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestAccUserField_types(t *testing.T) {
	e := newTestEnv(t)
	key := fieldKey(e, "kinds")
	var check, re, lookup string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_user_field" "check" {
  key   = "%[1]s_check"
  type  = "checkbox"
  title = "VIP"
  tag   = "vip"
}

resource "zendesk_user_field" "re" {
  key                   = "%[1]s_re"
  type                  = "regexp"
  title                 = "Employee ID"
  regexp_for_validation = "^E[0-9]+$"
}

resource "zendesk_user_field" "lookup" {
  key                      = "%[1]s_lookup"
  type                     = "lookup"
  title                    = "Manager"
  relationship_target_type = "zen:user"
  relationship_filter      = jsonencode({ all = [{ field = "role", operator = "is", value = "Agent" }] })
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_user_field.check", &check),
					captureID("zendesk_user_field.re", &re),
					captureID("zendesk_user_field.lookup", &lookup),
					e.fakeEquals("user_fields", &check, "tag", "vip"),
					e.fakeEquals("user_fields", &re, "regexp_for_validation", "^E[0-9]+$"),
					resource.TestCheckResourceAttr("zendesk_user_field.re", "tag", ""),
					resource.TestCheckNoResourceAttr("zendesk_user_field.re", "custom_field_options"),
				),
			},
			importStep("zendesk_user_field.lookup"),
			{
				Config: e.config(`
resource "zendesk_user_field" "check" {
  key   = "%[1]s_check"
  type  = "checkbox"
  title = "VIP"
  tag   = ""
}

resource "zendesk_user_field" "re" {
  key                   = "%[1]s_re"
  type                  = "regexp"
  title                 = "Employee ID"
  regexp_for_validation = "^EMP[0-9]+$"
}

resource "zendesk_user_field" "lookup" {
  key                      = "%[1]s_lookup"
  type                     = "lookup"
  title                    = "Manager"
  relationship_target_type = "zen:user"
  relationship_filter      = jsonencode({})
}`, key),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("user_fields", &check, "tag", nil),
					e.fakeEquals("user_fields", &re, "regexp_for_validation", "^EMP[0-9]+$"),
					e.fakeEquals("user_fields", &lookup, "relationship_filter", nil),
				),
			},
		},
	})
}

func TestAccUserField_systemField(t *testing.T) {
	e := newTestEnv(t)
	id := e.Fake.Seed("user_fields", fake.Object{
		"key": "system_plan", "type": "text", "title": "Plan", "raw_title": "Plan", "description": "",
		"raw_description": "", "active": true, "system": true, "position": 1, "regexp_for_validation": nil,
	})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_user_field.test
  id = "system_plan"
}

resource "zendesk_user_field" "test" {
  key    = "system_plan"
  type   = "text"
  title  = "Plan"
  active = false
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_user_field.test", "system", "true"),
					e.fakeEquals("user_fields", &id, "active", false),
				),
			},
			{
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key   = "system_plan"
  type  = "text"
  title = "Renamed"
}`),
				ExpectError: fieldErr("System fields can't be changed"),
			},
			{
				Config: e.config(`
resource "zendesk_user_field" "test" {
  key         = "system_plan"
  type        = "text"
  title       = "Plan"
  description = "Changed"
}`),
				ExpectError: fieldErr("System fields can't be changed"),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("user_fields", id); !ok {
				return fmt.Errorf("the system field was deleted")
			}
			return nil
		},
	})
}

func TestAccUserField_validation(t *testing.T) {
	e := newTestEnv(t)
	taken := fieldKey(e, "taken")
	e.Fake.Seed("user_fields", fake.Object{"key": taken, "type": "text", "title": "Taken", "active": true, "system": false})
	step := func(key, body, want string) resource.TestStep {
		return resource.TestStep{
			Config:      e.config("resource \"zendesk_user_field\" \"test\" {\n  key = %q\n  title = \"T\"\n%s\n}", key, body),
			ExpectError: fieldErr(want),
		}
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			step("123", `type = "text"`, `must contain only letters, numbers and underscores`),
			step("has-dash", `type = "text"`, `must contain only letters, numbers and underscores`),
			step(fieldKey(e, "k"), `type = "partialcreditcard"`, `value must be one of`),
			step(fieldKey(e, "k"), `type = "dropdown"`, `Options are required for this type`),
			step(fieldKey(e, "k"), `type = "text"
  custom_field_options = [{ name = "A", value = "a" }]`, `Options aren't allowed for this type`),
			step(fieldKey(e, "k"), `type = "dropdown"
  custom_field_options = [{ name = "A", value = "A" }]`, `must be lowercase`),
			step(taken, `type = "text"`, `Key: has already been taken`),
		},
	})
}
