// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func fieldTicketFieldGone(e *testEnv, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object("ticket_fields", *id); ok {
			return fmt.Errorf("ticket field %s was not deleted", *id)
		}
		return nil
	}
}

func TestAccTicketField_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("order")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type              = "text"
  title             = %q
  description       = "The order number"
  agent_description = "From the shop"
  required          = true
  visible_in_portal = true
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &id),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "title_in_portal", title),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "active", "true"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "editable_in_portal", "false"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "removable", "true"),
					resource.TestCheckNoResourceAttr("zendesk_ticket_field.test", "custom_field_options"),
					e.fakeEquals("ticket_fields", &id, "agent_description", "From the shop"),
					e.fakeEquals("ticket_fields", &id, "required", true),
				),
			},
			importStep("zendesk_ticket_field.test"),
			importByStep("zendesk_ticket_field.test", title),
			importByStep("zendesk_ticket_field.test", strings.ToUpper(title)),
			{
				// Omitted optional attributes keep Zendesk's value.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = %q
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            e.fakeEquals("ticket_fields", &id, "description", "The order number"),
			},
			{
				// "" and false reach Zendesk; title_in_portal follows a new
				// title while it was never set on its own.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type              = "text"
  title             = "%s-renamed"
  description       = ""
  agent_description = ""
  required          = false
  visible_in_portal = false
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "title_in_portal", title+"-renamed"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "description", ""),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "agent_description", ""),
					e.fakeEquals("ticket_fields", &id, "description", ""),
					e.fakeEquals("ticket_fields", &id, "agent_description", ""),
					e.fakeEquals("ticket_fields", &id, "required", false),
					e.fakeEquals("ticket_fields", &id, "visible_in_portal", false),
				),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type            = "text"
  title           = "%s-2"
  title_in_portal = "Order number"
}`, title),
				Check: e.fakeEquals("ticket_fields", &id, "title_in_portal", "Order number"),
			},
			{
				// Once set on its own, title_in_portal stays.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = "%s-3"
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "title_in_portal", "Order number"),
					e.fakeEquals("ticket_fields", &id, "title_in_portal", "Order number"),
				),
			},
		},
		CheckDestroy: fieldTicketFieldGone(e, &id),
	})
}

func TestAccTicketField_titleInPortalIndependent(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Fields.TitleInPortalIndependent = true
	title := e.name("portal")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = %q
}`, title),
				Check: captureID("zendesk_ticket_field.test", &id),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = "%s-renamed"
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "title_in_portal", title),
					e.fakeEquals("ticket_fields", &id, "title_in_portal", title),
				),
			},
		},
	})
}

// A new title with title_in_portal kept at the old title: both are sent,
// so Zendesk doesn't copy the new title into title_in_portal.
func TestAccTicketField_titleChangeKeepsPortalTitle(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("keep")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = %q
}`, title),
				Check: captureID("zendesk_ticket_field.test", &id),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type            = "text"
  title           = "%[1]s-renamed"
  title_in_portal = %[1]q
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("ticket_fields", &id, "title", title+"-renamed"),
					e.fakeEquals("ticket_fields", &id, "title_in_portal", title),
				),
			},
		},
	})
}

func TestAccTicketField_options(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("plan")
	var id, gold, silver string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [
    { name = "Gold", value = "gold", default = true },
    { name = "Silver", value = "silver" },
  ]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &id),
					fieldCaptureAttr("zendesk_ticket_field.test", "custom_field_options.0.id", &gold),
					fieldCaptureAttr("zendesk_ticket_field.test", "custom_field_options.1.id", &silver),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.0.default", "true"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.1.default", "false"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.1.allow_solving", "false"),
					e.fieldCheckOptions("ticket_fields", &id, "gold", "silver"),
				),
			},
			importStep("zendesk_ticket_field.test"),
			{
				// Options are matched by value: a rename and a new order keep
				// the IDs, and Zendesk keeps the order sent.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [
    { name = "Silver", value = "silver" },
    { name = "Gold plan", value = "gold" },
    { name = "Bronze", value = "bronze", allow_solving = true },
  ]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fieldCheckOptions("ticket_fields", &id, "silver", "gold", "bronze"),
					e.fieldCheckOptionID("ticket_fields", &id, "gold", &gold),
					e.fieldCheckOptionID("ticket_fields", &id, "silver", &silver),
					resource.TestCheckResourceAttrPtr("zendesk_ticket_field.test", "custom_field_options.1.id", &gold),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.1.name", "Gold plan"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.1.default", "true"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.2.allow_solving", "true"),
					func(*terraform.State) error {
						// Every option goes in the request, kept ones with their IDs.
						body := fieldLastBody(e, "PUT /api/v2/ticket_fields/{id}")
						opts, _ := body["ticket_field"].(map[string]any)["custom_field_options"].([]any)
						if len(opts) != 3 || fmt.Sprint(opts[1].(map[string]any)["id"]) != gold {
							return fmt.Errorf("the update sent %v", opts)
						}
						if _, ok := opts[2].(map[string]any)["id"]; ok {
							return fmt.Errorf("the new option was sent with an ID: %v", opts[2])
						}
						return nil
					},
				),
			},
			{
				// Out-of-band reorder: the plan restores the order.
				PreConfig: func() {
					e.Fake.Mutate("ticket_fields", id, func(o fake.Object) {
						opts := o["custom_field_options"].([]any)
						opts[0], opts[2] = opts[2], opts[0]
					})
				},
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [
    { name = "Silver", value = "silver" },
    { name = "Gold plan", value = "gold" },
    { name = "Bronze", value = "bronze", allow_solving = true },
  ]
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fieldCheckOptions("ticket_fields", &id, "silver", "gold", "bronze"),
			},
			{
				// Left-out options are deleted.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [
    { name = "Gold plan", value = "gold" },
    { name = "Bronze", value = "bronze" },
  ]
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fieldCheckOptions("ticket_fields", &id, "gold", "bronze"),
					e.fieldCheckOptionID("ticket_fields", &id, "gold", &gold),
				),
			},
			{
				// Omitted options are left as Zendesk has them.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
		CheckDestroy: fieldTicketFieldGone(e, &id),
	})
}

// Moving the default to another option clears it on the old one.
func TestAccTicketField_optionDefaultMoves(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("default")
	var id string
	cfg := func(goldDefault, silverDefault string) string {
		return e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = %q
  custom_field_options = [
    { name = "Gold", value = "gold"%s },
    { name = "Silver", value = "silver"%s },
  ]
}`, title, goldDefault, silverDefault)
	}
	defaults := func() map[string]any {
		out := map[string]any{}
		o, _ := e.Fake.Object("ticket_fields", id)
		for _, opt := range o["custom_field_options"].([]any) {
			m := opt.(map[string]any)
			out[fmt.Sprint(m["value"])] = m["default"]
		}
		return out
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(", default = true", ""), Check: captureID("zendesk_ticket_field.test", &id)},
			{
				Config: cfg("", ", default = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.0.default", "false"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.1.default", "true"),
					func(*terraform.State) error {
						if d := defaults(); d["gold"] != false || d["silver"] != true {
							return fmt.Errorf("defaults in Zendesk: %v", d)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestAccTicketField_multiselectKeepsTagCase(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Fields.KeepTagCase = true
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "multiselect"
  title = %q
  custom_field_options = [
    { name = "One", value = "one" },
    { name = "Two", value = "two" },
  ]
}`, e.name("multi")),
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_ticket_field.test", &id),
				e.fieldCheckOptions("ticket_fields", &id, "one", "two"),
			),
		}},
	})
}

func TestAccTicketField_drift(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("drift")
	var id, first string
	cfg := e.config(`
resource "zendesk_ticket_field" "test" {
  type   = "checkbox"
  title  = %q
  tag    = "needs_review"
  active = true
}`, title)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &id),
					captureID("zendesk_ticket_field.test", &first),
					e.fakeEquals("ticket_fields", &id, "tag", "needs_review"),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("ticket_fields", id, func(o fake.Object) {
						o["active"] = false
						o["tag"] = "other"
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("ticket_fields", &id, "active", true),
					e.fakeEquals("ticket_fields", &id, "tag", "needs_review"),
				),
			},
			{
				// A field deleted in the UI is created again.
				PreConfig: func() { e.Fake.Remove("ticket_fields", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field.test", plancheck.ResourceActionCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &id),
					func(*terraform.State) error {
						if id == first {
							return fmt.Errorf("the field was not created again")
						}
						return nil
					},
				),
			},
			{
				// "" clears the tag.
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "checkbox"
  title = %q
  tag   = ""
}`, title),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "tag", ""),
					e.fakeEquals("ticket_fields", &id, "tag", nil),
				),
			},
		},
	})
}

func TestAccTicketField_typeReplaces(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("replace")
	var first, second string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = %q
}`, title),
				Check: captureID("zendesk_ticket_field.test", &first),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "textarea"
  title = %q
}`, title),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field.test", plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &second),
					fieldTicketFieldGone(e, &first),
					e.fakeEquals("ticket_fields", &second, "type", "textarea"),
				),
			},
		},
	})
}

func TestAccTicketField_validation(t *testing.T) {
	e := newTestEnv(t)
	step := func(body, want string) resource.TestStep {
		return resource.TestStep{
			Config:      e.config("resource \"zendesk_ticket_field\" \"test\" {\n  title = %q\n%s\n}", e.name("invalid"), body),
			ExpectError: fieldErr(want),
		}
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			step(`type = "text"
  custom_field_options = [{ name = "A", value = "a" }]`, `Options aren't allowed for this type`),
			step(`type = "text"
  tag = "x"`, `tag is for checkbox fields only`),
			step(`type = "text"
  regexp_for_validation = "^a$"`, `regexp_for_validation is for regexp fields only`),
			step(`type = "text"
  relationship_target_type = "zen:user"`, `relationship_target_type is for lookup fields only`),
			step(`type = "tagger"`, `Options are required for this type`),
			step(`type = "subject"`, `Not a custom ticket field type`),
			step(`type = "lookup"`, `relationship_target_type is required for this type`),
			step(`type = "lookup"
  relationship_target_type = "zen:user"
  relationship_filter = "[1]"`, `Invalid JSON object`),
			step(`type = "tagger"
  custom_field_options = [{ name = "A", value = "a" }, { name = "B", value = "a" }]`, `Duplicate option value`),
			step(`type = "tagger"
  custom_field_options = [{ name = "A", value = "Gold" }]`, `must be lowercase`),
			step(`type = "tagger"
  custom_field_options = [{ name = "A", value = "gold plan" }]`, `must not be empty or contain whitespace`),
			step(`type = "checkbox"
  tag = "VIP"`, `must be lowercase`),
			// Zendesk's own validation errors reach the user.
			step(`type = "regexp"`, `Regexp for validation: cannot be blank`),
		},
	})
}

func TestAccTicketField_systemField(t *testing.T) {
	e := newTestEnv(t)
	subject := fieldSystemID(t, e, "subject")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
import {
  to = zendesk_ticket_field.subject
  id = "Subject"
}

resource "zendesk_ticket_field" "subject" {
  type              = "subject"
  title             = "Subject"
  agent_description = "One line"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.subject", "id", subject),
					resource.TestCheckResourceAttr("zendesk_ticket_field.subject", "removable", "false"),
					e.fakeEquals("ticket_fields", &subject, "agent_description", "One line"),
				),
			},
			{
				Config: e.config(`
resource "zendesk_ticket_field" "subject" {
  type  = "subject"
  title = "Summary"
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_ticket_field.subject", "title_in_portal", "Summary"),
					e.fakeEquals("ticket_fields", &subject, "title", "Summary"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("ticket_fields", subject); !ok {
				return fmt.Errorf("the system field was deleted")
			}
			return nil
		},
	})
}

func TestAccTicketField_lookupFilter(t *testing.T) {
	for _, kept := range []bool{false, true} {
		t.Run(fmt.Sprintf("emptyFilterKept=%v", kept), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Fields.EmptyFilterKept = kept
			title := e.name("lookup")
			var id, first string
			cfg := func(target, filter string) string {
				return e.config(`
resource "zendesk_ticket_field" "test" {
  type                     = "lookup"
  title                    = %q
  relationship_target_type = %q
  relationship_filter      = %s
}`, title, target, filter)
			}
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config: cfg("zen:user", `jsonencode({ all = [{ field = "role", operator = "is", value = "Agent" }] })`),
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_ticket_field.test", &id),
							captureID("zendesk_ticket_field.test", &first),
							e.checkFake("ticket_fields", &id, func(o fake.Object) error {
								if o["relationship_filter"] == nil {
									return fmt.Errorf("the filter was not set")
								}
								return nil
							}),
						),
					},
					importStep("zendesk_ticket_field.test"),
					{
						// Formatting differences plan nothing.
						Config:           cfg("zen:user", `"{\"all\": [ {\"value\": \"Agent\", \"operator\": \"is\", \"field\": \"role\"} ]}"`),
						ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
					},
					{
						// {} clears the filter.
						Config: cfg("zen:user", `jsonencode({})`),
						Check: e.checkFake("ticket_fields", &id, func(o fake.Object) error {
							if o["relationship_filter"] != nil {
								return fmt.Errorf("the filter is %v, want none", o["relationship_filter"])
							}
							return nil
						}),
					},
					{
						Config: cfg("zen:organization", `jsonencode({})`),
						ConfigPlanChecks: resource.ConfigPlanChecks{
							PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_ticket_field.test", plancheck.ResourceActionDestroyBeforeCreate)},
						},
						Check: resource.ComposeAggregateTestCheckFunc(
							captureID("zendesk_ticket_field.test", &id),
							fieldTicketFieldGone(e, &first),
						),
					},
				},
			})
		})
	}
}

func TestAccTicketField_dynamicContentTitle(t *testing.T) {
	e := newTestEnv(t)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "tagger"
  title = "{{dc.plan_title}}"
  custom_field_options = [{ name = "{{dc.plan_gold}}", value = "gold" }]
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_ticket_field.test", &id),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "title", "{{dc.plan_title}}"),
					resource.TestCheckResourceAttr("zendesk_ticket_field.test", "custom_field_options.0.name", "{{dc.plan_gold}}"),
					e.fakeEquals("ticket_fields", &id, "title", "dc:plan_title"),
				),
			},
			importStep("zendesk_ticket_field.test"),
		},
	})
}

func TestAccTicketField_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	title := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/ticket_fields", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_ticket_field" "test" {
  type  = "text"
  title = %q
}`, title),
			Check: func(*terraform.State) error {
				n := 0
				for _, f := range e.Fake.Objects("ticket_fields") {
					if f["title"] == title {
						n++
					}
				}
				if n != 1 || e.Fake.CallCount("POST /api/v2/ticket_fields") != 1 {
					return fmt.Errorf("%d fields titled %q after %d creates, want 1 and 1", n, title,
						e.Fake.CallCount("POST /api/v2/ticket_fields"))
				}
				return nil
			},
		}},
	})
}

// TestAccTicketField_trialUpdateLimit updates more fields than a trial
// account's ticket-fields-update limit allows in a minute. The fake's clock
// jumps to the end of the minute just before the limit runs out, so the
// provider's pause is a second.
func TestAccTicketField_trialUpdateLimit(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Profile = fake.TrialProfile()
	limit := e.Fake.Profile.Endpoints["PUT /api/v2/ticket_fields/{id}"].Total
	n := limit + 5

	var mu sync.Mutex
	start := time.Now()
	base := start.Truncate(time.Minute).Add(time.Second)
	offset := base.Sub(start)
	var puts []time.Time
	e.Fake.Now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(offset)
	}
	e.Fake.Inject = func(c fake.Call) *fake.Failure {
		if c.Route != "PUT /api/v2/ticket_fields/{id}" {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		puts = append(puts, time.Now())
		if len(puts) == limit-1 {
			now := time.Now().Add(offset)
			offset += now.Truncate(time.Minute).Add(time.Minute - 300*time.Millisecond).Sub(now)
		}
		return nil
	}

	cfg := func(suffix string) string {
		return e.config(`
resource "zendesk_ticket_field" "test" {
  count = %d
  type  = "text"
  title = "%s-${count.index}%s"
}`, n, e.name("bulk"), suffix)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg("")},
			{
				Config: cfg("-renamed"),
				Check: func(*terraform.State) error {
					mu.Lock()
					defer mu.Unlock()
					if len(puts) != n {
						return fmt.Errorf("%d updates reached Zendesk, want %d", len(puts), n)
					}
					if gap := puts[limit].Sub(puts[limit-1]); gap < 500*time.Millisecond {
						return fmt.Errorf("the update after the limit came %s after the last allowed one; want a pause", gap)
					}
					renamed := 0
					for _, f := range e.Fake.Objects("ticket_fields") {
						if strings.HasSuffix(fmt.Sprint(f["title"]), "-renamed") {
							renamed++
						}
					}
					if renamed != n {
						return fmt.Errorf("%d fields renamed, want %d", renamed, n)
					}
					return nil
				},
			},
		},
	})
}
