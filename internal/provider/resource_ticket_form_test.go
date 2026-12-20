// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// fieldFormFields declares the ticket fields the form tests use.
func fieldFormFields(e *testEnv) string {
	return fmt.Sprintf(`
resource "zendesk_ticket_field" "kind" {
  type  = "tagger"
  title = "%[1]s-kind"
  custom_field_options = [
    { name = "Hardware", value = "hardware" },
    { name = "Software", value = "software" },
  ]
}

resource "zendesk_ticket_field" "urgent" {
  type  = "checkbox"
  title = "%[1]s-urgent"
}

resource "zendesk_ticket_field" "serial" {
  type  = "text"
  title = "%[1]s-serial"
}

resource "zendesk_ticket_field" "model" {
  type  = "text"
  title = "%[1]s-model"
}
`, e.Prefix)
}

// fieldFakeFormFieldIDs returns a faked form's ticket_field_ids.
func fieldFakeFormFieldIDs(e *testEnv, id string) []string {
	o, _ := e.Fake.Object("ticket_forms", id)
	list, _ := o["ticket_field_ids"].([]any)
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = fake.IDString(v)
	}
	return out
}

func fieldFormGone(e *testEnv, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object("ticket_forms", *id); ok {
			return fmt.Errorf("ticket form %s was not deleted", *id)
		}
		return nil
	}
}

func TestAccTicketForm_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("problem")
	subject, description := fieldSystemID(t, e, "subject"), fieldSystemID(t, e, "description")
	var id, first string
	full := e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name             = %q
  display_name     = "Report a problem"
  end_user_visible = true
  ticket_field_ids = [
    zendesk_ticket_field.kind.id,
    zendesk_ticket_field.urgent.id,
    zendesk_ticket_field.serial.id,
    zendesk_ticket_field.model.id,
  ]
  agent_conditions = [{
    parent_field_id = zendesk_ticket_field.kind.id
    value           = "hardware"
    child_fields = [
      {
        id                   = zendesk_ticket_field.serial.id
        is_required          = true
        required_on_statuses = { type = "SOME_STATUSES", statuses = ["solved", "pending"] }
      },
      { id = zendesk_ticket_field.model.id },
    ]
  }]
  end_user_conditions = [{
    parent_field_id = zendesk_ticket_field.urgent.id
    value           = "true"
    child_fields    = [{ id = zendesk_ticket_field.serial.id, is_required = true }]
  }]
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: full,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_form.test", &id),
					captureID("zendesk_ticket_form.test", &first),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "ticket_field_ids.#", "4"),
					resource.TestCheckResourceAttrPair("zendesk_ticket_form.test", "ticket_field_ids.0", "zendesk_ticket_field.kind", "id"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "default", "false"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "in_all_brands", "true"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "0"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "agent_conditions.0.child_fields.1.is_required", "false"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "agent_conditions.0.child_fields.1.required_on_statuses.type", "NO_STATUSES"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "end_user_conditions.0.value", "true"),
					func(*terraform.State) error {
						// Zendesk adds subject and description to every form.
						ids := fieldFakeFormFieldIDs(e, id)
						if len(ids) != 6 || ids[0] != subject || ids[1] != description {
							return fmt.Errorf("the form's fields are %v", ids)
						}
						// A checkbox parent's value is sent as a boolean.
						o, _ := e.Fake.Object("ticket_forms", id)
						cond := o["end_user_conditions"].([]any)[0].(map[string]any)
						if cond["value"] != true {
							return fmt.Errorf("the end-user condition value is %#v, want true", cond["value"])
						}
						return nil
					},
				),
			},
			importStep("zendesk_ticket_form.test", "ticket_field_ids"),
			importByStep("zendesk_ticket_form.test", name, "ticket_field_ids"),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config:           e.config(fieldFormFields(e)+`resource "zendesk_ticket_form" "test" { name = %q }`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				// "", false and [] reach Zendesk; field order changes.
				Config: e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name                = "%s-renamed"
  display_name        = ""
  end_user_visible    = false
  active              = false
  ticket_field_ids    = [zendesk_ticket_field.serial.id, zendesk_ticket_field.kind.id]
  agent_conditions    = []
  end_user_conditions = []
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "ticket_field_ids.#", "2"),
					resource.TestCheckResourceAttrPair("zendesk_ticket_form.test", "ticket_field_ids.0", "zendesk_ticket_field.serial", "id"),
					e.fakeEquals("ticket_forms", &id, "display_name", ""),
					e.fakeEquals("ticket_forms", &id, "end_user_visible", false),
					e.fakeEquals("ticket_forms", &id, "active", false),
					e.fakeEquals("ticket_forms", &id, "agent_conditions", []any{}),
					e.fakeEquals("ticket_forms", &id, "end_user_conditions", []any{}),
				),
			},
			{
				// Drift: a field taken off the form in the UI is put back.
				PreConfig: func() {
					e.Fake.Mutate("ticket_forms", id, func(o fake.Object) {
						ids := o["ticket_field_ids"].([]any)
						o["ticket_field_ids"] = ids[:len(ids)-1]
						o["name"], o["raw_name"] = "UI", "UI"
					})
				},
				Config: e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name             = "%s-renamed"
  ticket_field_ids = [zendesk_ticket_field.serial.id, zendesk_ticket_field.kind.id]
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_form.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("ticket_forms", &id, "name", name+"-renamed"),
					func(*terraform.State) error {
						if ids := fieldFakeFormFieldIDs(e, id); len(ids) != 4 {
							return fmt.Errorf("the form's fields are %v", ids)
						}
						return nil
					},
				),
			},
			{
				PreConfig: func() { e.Fake.Remove("ticket_forms", id) },
				Config: e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name             = "%s-renamed"
  ticket_field_ids = [zendesk_ticket_field.serial.id, zendesk_ticket_field.kind.id]
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_form.test", plancheck.ResourceActionCreate)},
				},
				Check: captureID("zendesk_ticket_form.test", &id),
			},
		},
		CheckDestroy: resource.ComposeAggregateTestCheckFunc(fieldFormGone(e, &id), fieldFormGone(e, &first)),
	})
}

// TestAccTicketForm_importWithSystemFields imports a form whose system
// fields the configuration leaves out, from the third page of an offset
// list.
func TestAccTicketForm_importWithSystemFields(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	subject, description := fieldIntID(t, fieldSystemID(t, e, "subject")), fieldIntID(t, fieldSystemID(t, e, "description"))
	custom := e.Fake.Seed("ticket_fields", fake.Object{"type": "text", "title": e.name("custom"), "raw_title": e.name("custom"),
		"removable": true, "active": true})
	customID := fieldIntID(t, custom)
	for i := 0; i < 3; i++ {
		e.Fake.Seed("ticket_forms", fake.Object{"name": e.name(fmt.Sprintf("other-%d", i)), "position": 2 + i,
			"ticket_field_ids": []any{subject, description}, "in_all_brands": true, "restricted_brand_ids": []any{}})
	}
	name := e.name("seeded")
	id := e.Fake.Seed("ticket_forms", fake.Object{
		"name": name, "raw_name": name, "display_name": nil, "position": 9, "active": true, "end_user_visible": true,
		"in_all_brands": true, "restricted_brand_ids": []any{}, "ticket_field_ids": []any{subject, customID, description},
		"agent_conditions": []any{}, "end_user_conditions": []any{},
	})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_ticket_form.test
  id = %q
}

resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = [%q]
}`, name, name, custom),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_form.test", plancheck.ResourceActionNoop)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "id", id),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "ticket_field_ids.#", "3"),
					func(*terraform.State) error {
						if n := e.Fake.CallCount("GET /api/v2/ticket_forms"); n < 3 {
							return fmt.Errorf("%d list calls, want every page", n)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccTicketForm_systemFieldPlacement(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Fields.InjectAllSystemFields = true
	e.Fake.Quirks.Fields.AppendSystemFields = true
	subject := fieldSystemID(t, e, "subject")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = [zendesk_ticket_field.serial.id, %q, zendesk_ticket_field.kind.id]
}`, e.name("placement"), subject),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_form.test", &id),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "ticket_field_ids.#", "3"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "ticket_field_ids.1", subject),
					func(*terraform.State) error {
						if ids := fieldFakeFormFieldIDs(e, id); len(ids) != 10 || ids[1] != subject {
							return fmt.Errorf("the form's fields are %v", ids)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccTicketForm_brands(t *testing.T) {
	for _, lists := range []bool{false, true} {
		t.Run(fmt.Sprintf("allBrandsListsBrands=%v", lists), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Fields.AllBrandsListsBrands = lists
			a := e.Fake.Seed("brands", fake.Object{"name": e.name("a"), "subdomain": "a", "active": true, "default": true})
			b := e.Fake.Seed("brands", fake.Object{"name": e.name("b"), "subdomain": "b", "active": true, "default": false})
			name := e.name("branded")
			var id string
			cfg := func(body string) string {
				return e.config("resource \"zendesk_ticket_form\" \"test\" {\n  name = %q\n%s\n}", name, body)
			}
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: cfg(fmt.Sprintf(`  in_all_brands = false
  restricted_brand_ids = [%q]`, a)),
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_ticket_form.test", &id),
							resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "1"),
							e.fakeEquals("ticket_forms", &id, "in_all_brands", false),
						),
					},
					{
						Config: cfg(fmt.Sprintf(`  in_all_brands = true
  restricted_brand_ids = [%q]`, a)),
						ExpectError: fieldErr("restricted_brand_ids is only for forms limited to some brands"),
					},
					importStep("zendesk_ticket_form.test"),
					{
						// restricted_brand_ids is empty in state while the form is
						// in every brand, whatever Zendesk lists.
						Config: cfg(`  in_all_brands = true`),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "0"),
							e.fakeEquals("ticket_forms", &id, "in_all_brands", true),
						),
					},
					importStep("zendesk_ticket_form.test"),
					{
						Config: cfg(fmt.Sprintf(`  in_all_brands = false
  restricted_brand_ids = [%q, %q]`, a, b)),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "2"),
							e.fakeEquals("ticket_forms", &id, "in_all_brands", false),
						),
					},
					{
						Config:           cfg(""),
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					},
					{
						Config: cfg(`  in_all_brands = true`),
						Check:  resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "0"),
					},
					{
						// Back to some brands without naming them: Zendesk decides.
						Config: cfg(`  in_all_brands = false`),
						Check:  e.fakeEquals("ticket_forms", &id, "in_all_brands", false),
					},
					{
						Config: cfg(`  in_all_brands = true`),
						Check:  e.fakeEquals("ticket_forms", &id, "in_all_brands", true),
					},
					{
						// Brands without in_all_brands limit the form to them.
						Config: cfg(fmt.Sprintf(`  restricted_brand_ids = [%q]`, b)),
						Check: resource.ComposeAggregateTestCheckFunc(
							resource.TestCheckResourceAttr("zendesk_ticket_form.test", "in_all_brands", "false"),
							resource.TestCheckResourceAttr("zendesk_ticket_form.test", "restricted_brand_ids.#", "1"),
							e.fakeEquals("ticket_forms", &id, "in_all_brands", false),
						),
					},
				},
			})
		})
	}
}

func TestAccTicketForm_sortedConditions(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Fields.SortFormConditions = true
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name = %q
  ticket_field_ids = [
    zendesk_ticket_field.kind.id,
    zendesk_ticket_field.urgent.id,
    zendesk_ticket_field.serial.id,
    zendesk_ticket_field.model.id,
  ]
  agent_conditions = [
    {
      parent_field_id = zendesk_ticket_field.urgent.id
      value           = "true"
      child_fields    = [{ id = zendesk_ticket_field.model.id }, { id = zendesk_ticket_field.serial.id }]
    },
    {
      parent_field_id = zendesk_ticket_field.kind.id
      value           = "software"
      child_fields    = [{ id = zendesk_ticket_field.model.id }]
    },
    {
      parent_field_id = zendesk_ticket_field.kind.id
      value           = "hardware"
      child_fields    = [{ id = zendesk_ticket_field.serial.id }]
    },
  ]
}`, e.name("sorted")),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_form.test", &id),
					resource.TestCheckResourceAttrPair("zendesk_ticket_form.test", "agent_conditions.0.parent_field_id", "zendesk_ticket_field.urgent", "id"),
					resource.TestCheckResourceAttr("zendesk_ticket_form.test", "agent_conditions.1.value", "software"),
					resource.TestCheckResourceAttrPair("zendesk_ticket_form.test", "agent_conditions.0.child_fields.0.id", "zendesk_ticket_field.model", "id"),
					e.checkFake("ticket_forms", &id, func(o fake.Object) error {
						var values []string
						for _, c := range o["agent_conditions"].([]any) {
							values = append(values, fmt.Sprint(c.(map[string]any)["value"]))
						}
						if strings.Index(strings.Join(values, ","), "hardware") > strings.Index(strings.Join(values, ","), "software") {
							return fmt.Errorf("the fake didn't sort the conditions: %v", values)
						}
						return nil
					}),
				),
			},
		},
	})
}

func TestAccTicketForm_defaultForm(t *testing.T) {
	e := newTestEnv(t)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_ticket_form.default
  id = "Default Ticket Form"
}

resource "zendesk_ticket_form" "default" {
  name         = "Default Ticket Form"
  display_name = "Contact support"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_form.default", &id),
					resource.TestCheckResourceAttr("zendesk_ticket_form.default", "default", "true"),
					e.fakeEquals("ticket_forms", &id, "display_name", "Contact support"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("ticket_forms", id); !ok {
				return fmt.Errorf("the default form was deleted")
			}
			return nil
		},
	})
}

func TestAccTicketForm_validation(t *testing.T) {
	e := newTestEnv(t)
	cond := func(child string) string {
		return e.config(fieldFormFields(e)+`
resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = [zendesk_ticket_field.kind.id, zendesk_ticket_field.serial.id]
  agent_conditions = [{
    parent_field_id = zendesk_ticket_field.kind.id
    value           = "hardware"
    child_fields    = [%s]
  }]
}`, e.name("invalid"), child)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = ["1", "1"]
}`, e.name("dupes")),
				ExpectError: fieldErr("duplicate values"),
			},
			{
				Config:      cond(`{ id = zendesk_ticket_field.serial.id, required_on_statuses = { type = "SOME_STATUSES" } }`),
				ExpectError: fieldErr("statuses is required for SOME_STATUSES"),
			},
			{
				Config:      cond(`{ id = zendesk_ticket_field.serial.id, required_on_statuses = { type = "ALL_STATUSES", statuses = ["open"] } }`),
				ExpectError: fieldErr("statuses is only for SOME_STATUSES"),
			},
			{
				Config:      cond(`{ id = zendesk_ticket_field.serial.id, required_on_statuses = { type = "SOMETIMES" } }`),
				ExpectError: fieldErr("value must be one of"),
			},
			{
				// Zendesk rejects a child field that isn't on the form.
				Config:      cond(`{ id = zendesk_ticket_field.model.id }`),
				ExpectError: fieldErr("isn't on the form"),
			},
		},
	})
}

func TestAccTicketForm_unknownField(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = ["999"]
}`, e.name("unknown")),
			ExpectError: fieldErr("ticket field 999 doesn't exist"),
		}},
	})
	if n := strings.Count(fmt.Sprint(e.Fake.Objects("ticket_forms")), e.name("unknown")); n != 0 {
		t.Errorf("a form was created")
	}
}

// A failed ticket field list is reported, not read as a form without
// system fields.
func TestAccTicketForm_fieldListFails(t *testing.T) {
	e := newTestEnv(t)
	cfg := e.config(`
resource "zendesk_ticket_form" "test" {
  name = %q
}`, e.name("listing"))
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() {
					e.Fake.FailNext("GET /api/v2/ticket_fields", 1, fake.Failure{Status: http.StatusForbidden})
				},
				Config:      cfg,
				ExpectError: fieldErr("Listing ticket fields failed"),
			},
			{Config: cfg},
		},
	})
}

// When required_on_statuses changes and is_required isn't configured,
// is_required is left to Zendesk rather than copied from state.
func TestAccTicketForm_requiredFlagsChangeTogether(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(child string) string {
		return e.config("%s", fieldFormFields(e)+fmt.Sprintf(`
resource "zendesk_ticket_form" "test" {
  name             = %q
  ticket_field_ids = [zendesk_ticket_field.kind.id, zendesk_ticket_field.serial.id]
  agent_conditions = [{
    parent_field_id = zendesk_ticket_field.kind.id
    value           = "hardware"
    child_fields    = [%s]
  }]
}`, e.name("flags"), child))
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(`{ id = zendesk_ticket_field.serial.id }`)},
			{
				Config: cfg(`{ id = zendesk_ticket_field.serial.id, required_on_statuses = { type = "ALL_STATUSES" } }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectUnknownValue("zendesk_ticket_form.test",
						tfjsonpath.New("agent_conditions").AtSliceIndex(0).AtMapKey("child_fields").AtSliceIndex(0).AtMapKey("is_required"))},
				},
			},
		},
	})
}
