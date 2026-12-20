// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccMacroDataSources(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	title := e.name("lookup")
	fieldID := ruleSeedTicketField(e, e.name("reason"))
	id := e.Fake.Seed("macros", fake.Object{
		"title": title, "raw_title": title, "description": nil, "active": false, "default": false, "position": 7,
		"restriction": fake.Object{"type": "Group", "id": fake.DefaultGroupID, "ids": []any{fake.DefaultGroupID}},
		"actions": []any{
			fake.Object{"field": "comment_value", "value": []any{"channel:web", "On it."}},
			fake.Object{"field": "custom_fields_" + fieldID, "value": "triaged"},
		},
	})
	personal := e.Fake.Seed("macros", fake.Object{
		"title": e.name("personal"), "raw_title": e.name("personal"), "description": "mine", "active": true,
		"default": false, "position": 8, "restriction": fake.Object{"type": "User", "id": fake.AgentUserID},
		"actions": []any{fake.Object{"field": "status", "value": "open"}},
	})
	for i := 0; i < 2; i++ {
		e.Fake.Seed("macros", fake.Object{
			"title": e.name("twin"), "raw_title": e.name("twin"), "description": "", "active": true, "default": false,
			"restriction": nil, "actions": []any{fake.Object{"field": "status", "value": "open"}},
		})
	}
	var numeric string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
data "zendesk_macro" "by_title" {
  title = %q
}

data "zendesk_macro" "by_title_any_case" {
  title = upper(%q)
}

data "zendesk_macro" "by_id" {
  id = %q
}

data "zendesk_macros" "all" {}
`, title, title, personal),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "active", "false"),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "description", ""),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "position", "7"),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "restriction.group_ids.0", fake.IDString(fake.DefaultGroupID)),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "actions.0.field", "comment_value"),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "actions.0.values.1", "On it."),
					resource.TestCheckNoResourceAttr("data.zendesk_macro.by_title", "actions.0.value"),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "actions.1.custom_field_id", fieldID),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title", "actions.1.value", "triaged"),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_title_any_case", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_id", "title", e.name("personal")),
					resource.TestCheckResourceAttr("data.zendesk_macro.by_id", "restriction.user_id", fake.IDString(fake.AgentUserID)),
					// Two standard macros, the inactive lookup macro, the
					// personal macro and the twins, alphabetically.
					resource.TestCheckResourceAttr("data.zendesk_macros.all", "macros.#", "6"),
					resource.TestCheckResourceAttr("data.zendesk_macros.all", "macros.0.title", "Customer not responding"),
					resource.TestCheckResourceAttr("data.zendesk_macros.all", "macros.2.id", id),
					resource.TestCheckResourceAttr("data.zendesk_macros.all", "macros.2.active", "false"),
					resource.TestCheckResourceAttr("data.zendesk_macros.all", "macros.3.restriction.user_id", fake.IDString(fake.AgentUserID)),
				),
			},
			{
				Config:      e.config(`data "zendesk_macro" "x" { title = %q }`, e.name("twin")),
				ExpectError: regexp.MustCompile(`2 objects of type zendesk_macro are named`),
			},
			{
				Config:      e.config(`data "zendesk_macro" "x" { title = "nobody" }`),
				ExpectError: regexp.MustCompile(`no zendesk_macro is named "nobody"`),
			},
			{
				Config:      e.config(`data "zendesk_macro" "x" { id = "1" }`),
				ExpectError: regexp.MustCompile(`HTTP 404`),
			},
			{
				Config: e.config(`
data "zendesk_macro" "x" {
  id    = %q
  title = %q
}`, id, title),
				ExpectError: regexp.MustCompile(`(?s)These attributes cannot be configured together|Invalid Attribute Combination`),
			},
			{
				// A numeric title is a title, not an ID.
				PreConfig: func() {
					numeric = e.Fake.Seed("macros", fake.Object{
						"title": "2024", "raw_title": "2024", "description": "", "active": true, "default": false,
						"restriction": nil, "actions": []any{fake.Object{"field": "status", "value": "open"}},
					})
				},
				Config: e.config(`data "zendesk_macro" "numeric" { title = "2024" }`),
				Check: func(s *terraform.State) error {
					return resource.TestCheckResourceAttr("data.zendesk_macro.numeric", "id", numeric)(s)
				},
			},
		},
	})
}
