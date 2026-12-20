// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// contentSeedFields adds fields titled after names and returns their IDs.
func contentSeedFields(e *testEnv, kind string, names ...string) map[string]string {
	ids := map[string]string{}
	for _, n := range names {
		o := fake.Object{"type": "text", "title": n, "position": int64(9999), "active": true}
		if kind != "ticket_fields" {
			o["key"] = n
			o["system"] = false
		}
		ids[n] = e.Fake.Seed(kind, o)
	}
	return ids
}

// contentFakeFieldOrder lists field titles by position, then ID.
func contentFakeFieldOrder(e *testEnv, kind string) []string {
	fields := e.Fake.Objects(kind)
	fake.SortBy(fields, "position")
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = fmt.Sprint(f["title"])
	}
	return out
}

func (e *testEnv) contentCheckFieldOrder(kind string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := contentFakeFieldOrder(e, kind); strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("%s are in the order %v, want %v", kind, got, want)
		}
		return nil
	}
}

func TestAccTicketFieldOrder(t *testing.T) {
	e := newTestEnv(t)
	ids := contentSeedFields(e, "ticket_fields", "a", "b", "c")
	system := []string{"Subject", "Description", "Status", "Ticket status", "Type", "Priority", "Group", "Assignee"}
	order := func(names ...string) string {
		quoted := make([]string, len(names))
		for i, n := range names {
			if id, ok := ids[n]; ok {
				n = id
			}
			quoted[i] = fmt.Sprintf("%q", n)
		}
		return e.config(`
resource "zendesk_ticket_field_order" "test" {
  ticket_field_ids = [%s]
}`, strings.Join(quoted, ", "))
	}
	var reorders int
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: order("c", "a"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field_order.test", "id", "ticket_field_order"),
					e.contentCheckFieldOrder("ticket_fields", append(append([]string{"c", "a"}, system...), "b")...),
				),
			},
			importByStep("zendesk_ticket_field_order.test", "ticket_field_order", "ticket_field_ids"),
			{
				Config: order("a", "b"),
				Check:  e.contentCheckFieldOrder("ticket_fields", append([]string{"a", "b", "c"}, system...)...),
			},
			{
				// Drift: a reorder in the UI is put back.
				PreConfig: func() {
					e.Fake.Mutate("ticket_fields", ids["b"], func(o fake.Object) { o["position"] = int64(0) })
				},
				Config: order("a", "b"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field_order.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.contentCheckFieldOrder("ticket_fields", append([]string{"a", "b", "c"}, system...)...),
					func(*terraform.State) error {
						reorders = e.Fake.CallCount("PUT /api/v2/ticket_fields/reorder")
						return nil
					},
				),
			},
			{
				Config:      order("a", "999"),
				ExpectError: contentErr("No ticket field has the ID 999"),
			},
			{
				ResourceName:  "zendesk_ticket_field_order.test",
				ImportState:   true,
				ImportStateId: "fields",
				ExpectError:   contentErr(`The import ID must be "ticket_field_order"`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			// Destroying the order leaves it as it is.
			if n := e.Fake.CallCount("PUT /api/v2/ticket_fields/reorder"); n != reorders {
				return fmt.Errorf("destroy sent %d reorders", n-reorders)
			}
			return nil
		},
	})
}

func TestAccUserFieldOrder(t *testing.T) {
	e := newTestEnv(t)
	ids := contentSeedFields(e, "user_fields", "a", "b", "c")
	cfg := func(list string) string {
		return e.config(`
resource "zendesk_user_field_order" "test" {
  user_field_ids = [%s]
}`, list)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg(fmt.Sprintf("%q", ids["c"])),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_user_field_order.test", "id", "user_field_order"),
					e.contentCheckFieldOrder("user_fields", "c", "a", "b"),
				),
			},
			importByStep("zendesk_user_field_order.test", "user_field_order", "user_field_ids"),
			{
				// The whole order is sent, so it holds even when Zendesk
				// only moves the listed fields.
				PreConfig: func() { e.Fake.Quirks.Content.ProfileReorderPartial = true },
				Config:    cfg(fmt.Sprintf("%q, %q", ids["b"], ids["a"])),
				Check:     e.contentCheckFieldOrder("user_fields", "b", "a", "c"),
			},
		},
	})
}

func TestAccOrganizationFieldOrder(t *testing.T) {
	e := newTestEnv(t)
	ids := contentSeedFields(e, "organization_fields", "a", "b")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_organization_field_order" "test" {
  organization_field_ids = [%q, %q]
}`, ids["b"], ids["a"]),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_organization_field_order.test", "id", "organization_field_order"),
					e.contentCheckFieldOrder("organization_fields", "b", "a"),
				),
			},
			importByStep("zendesk_organization_field_order.test", "organization_field_order"),
		},
	})
}

func TestAccFieldOrder_validation(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field_order" "test" {
  ticket_field_ids = ["subject"]
}`),
				PlanOnly:    true,
				ExpectError: contentErr("must be a numeric field ID"),
			},
			{
				Config: e.config(`
resource "zendesk_user_field_order" "test" {
  user_field_ids = ["1", "1"]
}`),
				PlanOnly:    true,
				ExpectError: contentErr("This attribute contains duplicate values"),
			},
		},
	})
}
