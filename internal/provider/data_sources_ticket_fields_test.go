// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"sort"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccTicketFieldDataSource(t *testing.T) {
	e := newTestEnv(t)
	subject := fieldSystemID(t, e, "subject")
	title := e.name("lookup-me")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "plan" {
  type        = "tagger"
  title       = %q
  description = "Plan"
  custom_field_options = [
    { name = "Gold", value = "gold", default = true },
    { name = "Silver", value = "silver" },
  ]
}

resource "zendesk_ticket_field" "year" {
  type  = "integer"
  title = "2024"
}

data "zendesk_ticket_field" "by_id" {
  id = zendesk_ticket_field.plan.id
}

data "zendesk_ticket_field" "by_title" {
  title = upper(zendesk_ticket_field.plan.title)
}

data "zendesk_ticket_field" "subject" {
  title = "Subject"
}

data "zendesk_ticket_field" "numeric_title" {
  title = zendesk_ticket_field.year.title
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "title", title),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "type", "tagger"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "description", "Plan"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "custom_field_options.#", "2"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "custom_field_options.0.value", "gold"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.by_id", "custom_field_options.0.default", "true"),
					resource.TestCheckResourceAttrPair("data.zendesk_ticket_field.by_id", "custom_field_options.1.id",
						"zendesk_ticket_field.plan", "custom_field_options.1.id"),
					resource.TestCheckResourceAttrPair("data.zendesk_ticket_field.by_title", "id", "zendesk_ticket_field.plan", "id"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.subject", "id", subject),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.subject", "type", "subject"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.subject", "removable", "false"),
					resource.TestCheckResourceAttr("data.zendesk_ticket_field.subject", "custom_field_options.#", "0"),
					resource.TestCheckResourceAttrPair("data.zendesk_ticket_field.numeric_title", "id", "zendesk_ticket_field.year", "id"),
				),
			},
		},
	})
}

func TestAccTicketFieldDataSource_errors(t *testing.T) {
	e := newTestEnv(t)
	dup := e.name("twice")
	for i := 0; i < 2; i++ {
		e.Fake.Seed("ticket_fields", fake.Object{"type": "text", "title": dup, "raw_title": dup, "removable": true, "active": true})
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      e.config(`data "zendesk_ticket_field" "test" { title = %q }`, e.name("missing")),
				ExpectError: fieldErr("no zendesk_ticket_field has the title"),
			},
			{
				Config:      e.config(`data "zendesk_ticket_field" "test" { title = %q }`, dup),
				ExpectError: fieldErr("2 objects of type zendesk_ticket_field are named"),
			},
			{
				Config:      e.config(`data "zendesk_ticket_field" "test" { id = "999" }`),
				ExpectError: fieldErr("Reading ticket field 999 failed"),
			},
			{
				Config: e.config(`
data "zendesk_ticket_field" "test" {
  id    = "1"
  title = "Subject"
}`),
				ExpectError: fieldErr("Invalid Attribute Combination"),
			},
		},
	})
}

func TestAccTicketFieldsDataSource(t *testing.T) {
	e := newTestEnv(t)
	// Three pages of cursor pagination.
	e.Fake.MaxPageSize = 4
	title := e.name("listed")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [{ name = "Gold", value = "gold" }]
}`, title),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [{ name = "Gold", value = "gold" }]
}

data "zendesk_ticket_fields" "all" {
  depends_on = [zendesk_ticket_field.test]
}`, title),
				Check: func(s *terraform.State) error {
					rs := s.RootModule().Resources["data.zendesk_ticket_fields.all"]
					attrs := rs.Primary.Attributes
					want := len(e.Fake.Objects("ticket_fields"))
					if attrs["ticket_fields.#"] != strconv.Itoa(want) {
						return fmt.Errorf("listed %s fields, want %d", attrs["ticket_fields.#"], want)
					}
					var ids []int
					found := false
					for i := 0; i < want; i++ {
						p := fmt.Sprintf("ticket_fields.%d.", i)
						n, _ := strconv.Atoi(attrs[p+"id"])
						ids = append(ids, n)
						if attrs[p+"type"] == "subject" && attrs[p+"removable"] != "false" {
							return fmt.Errorf("subject is listed as removable")
						}
						if attrs[p+"title"] == title {
							found = attrs[p+"custom_field_options.0.value"] == "gold" && attrs[p+"removable"] == "true"
						}
					}
					if !found {
						return fmt.Errorf("the custom field isn't listed with its option: %v", attrs)
					}
					if !sort.IntsAreSorted(ids) {
						return fmt.Errorf("fields aren't ordered by ID: %v", ids)
					}
					if e.Fake.CallCount("GET /api/v2/ticket_fields") < 3 {
						return fmt.Errorf("the list didn't follow the pages")
					}
					return nil
				},
			},
		},
	})
}
