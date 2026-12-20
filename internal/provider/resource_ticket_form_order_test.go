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

// fieldFakeFormOrder returns the names of the faked forms by position.
func fieldFakeFormOrder(e *testEnv) []string {
	forms := e.Fake.Objects("ticket_forms")
	fake.SortBy(forms, "position")
	out := make([]string, len(forms))
	for i, f := range forms {
		out[i] = strings.TrimPrefix(fmt.Sprint(f["name"]), e.Prefix+"-")
	}
	return out
}

func (e *testEnv) fieldCheckFormOrder(want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := fieldFakeFormOrder(e); strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("forms are in the order %v, want %v", got, want)
		}
		return nil
	}
}

func TestAccTicketFormOrder(t *testing.T) {
	e := newTestEnv(t)
	forms := fmt.Sprintf(`
resource "zendesk_ticket_form" "a" { name = "%[1]s-a" }
resource "zendesk_ticket_form" "b" { name = "%[1]s-b" }
resource "zendesk_ticket_form" "c" { name = "%[1]s-c" }
`, e.Prefix)
	order := func(ids string) string {
		return e.config(forms+`
resource "zendesk_ticket_form_order" "test" {
  ticket_form_ids = [%s]
}`, ids)
	}
	var reorders int
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: order(`zendesk_ticket_form.c.id, zendesk_ticket_form.a.id`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_form_order.test", "id", "ticket_form_order"),
					e.fieldCheckFormOrder("c", "a", "Default Ticket Form", "b"),
				),
			},
			importByStep("zendesk_ticket_form_order.test", "ticket_form_order", "ticket_form_ids"),
			{
				Config: order(`zendesk_ticket_form.a.id, zendesk_ticket_form.b.id`),
				Check:  e.fieldCheckFormOrder("a", "b", "c", "Default Ticket Form"),
			},
			{
				// Drift: a reorder in the UI is put back.
				PreConfig: func() {
					for _, f := range e.Fake.Objects("ticket_forms") {
						if f["name"] == e.name("b") {
							e.Fake.Mutate("ticket_forms", fake.IDString(f["id"]), func(o fake.Object) { o["position"] = 0 })
						}
					}
				},
				Config: order(`zendesk_ticket_form.a.id, zendesk_ticket_form.b.id`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_form_order.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fieldCheckFormOrder("a", "b", "c", "Default Ticket Form"),
					func(*terraform.State) error {
						reorders = e.Fake.CallCount("PUT /api/v2/ticket_forms/reorder")
						return nil
					},
				),
			},
			{
				Config:      order(`"999"`),
				ExpectError: fieldErr("No ticket form has the ID 999"),
			},
			{
				ResourceName:  "zendesk_ticket_form_order.test",
				ImportState:   true,
				ImportStateId: "forms",
				ExpectError:   fieldErr(`The import ID must be "ticket_form_order"`),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			// Destroying the order leaves it as it is.
			if n := e.Fake.CallCount("PUT /api/v2/ticket_forms/reorder"); n != reorders {
				return fmt.Errorf("destroy sent %d reorders", n-reorders)
			}
			return nil
		},
	})
}
