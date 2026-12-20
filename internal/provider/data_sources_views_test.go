// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccViewDataSources(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	title := e.name("lookup")
	fieldID := viewSeedTicketField(e, e.name("plan"))
	id := e.Fake.Seed("views", fake.Object{
		"title": title, "raw_title": title, "description": "found", "active": false, "default": false,
		"position": int64(0), "restriction": fake.Object{"type": "Group", "id": fake.DefaultGroupID, "ids": []any{fake.DefaultGroupID}},
		"conditions": fake.Object{
			"all": []any{
				fake.Object{"field": "status", "operator": "less_than", "value": "solved"},
				fake.Object{"field": "custom_fields_" + fieldID, "operator": "is", "value": "enterprise"},
			},
			"any": []any{fake.Object{"field": "custom_status_id", "operator": "includes", "value": []any{"1001", "1002"}}},
		},
		"execution": fake.Object{"columns": []any{"nice_id", fieldID}, "group_by": nil, "group_order": nil,
			"sort_by": "updated", "sort_order": "asc"},
	})
	viewSeedView(e, e.name("twin"), 20, nil)
	viewSeedView(e, e.name("twin"), 21, nil)
	// Another agent's personal view isn't listed.
	viewSeedView(e, e.name("theirs"), 22, fake.Object{"type": "User", "id": fake.AgentUserID})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
data "zendesk_view" "by_title" {
  title = %q
}

data "zendesk_view" "by_title_any_case" {
  title = upper(%q)
}

data "zendesk_view" "by_id" {
  id = %q
}

data "zendesk_views" "all" {}
`, title, title, id),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "description", "found"),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "active", "false"),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "conditions.all.1.custom_field_id", fieldID),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "conditions.any.0.values.1", "1002"),
					resource.TestCheckNoResourceAttr("data.zendesk_view.by_title", "conditions.any.0.value"),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "execution.columns.1", fieldID),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "execution.group_by", ""),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "execution.sort_by", "updated"),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "restriction.type", "Group"),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title", "restriction.ids.0", fake.IDString(fake.DefaultGroupID)),
					resource.TestCheckResourceAttr("data.zendesk_view.by_title_any_case", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_view.by_id", "title", title),
					// The standard views, the lookup view and the twins, by
					// position; the other agent's personal view is left out.
					resource.TestCheckResourceAttr("data.zendesk_views.all", "views.#", "7"),
					resource.TestCheckResourceAttr("data.zendesk_views.all", "views.0.id", id),
					resource.TestCheckResourceAttr("data.zendesk_views.all", "views.1.title", "Your unsolved tickets"),
					resource.TestCheckResourceAttr("data.zendesk_views.all", "views.1.default", "true"),
					resource.TestCheckNoResourceAttr("data.zendesk_views.all", "views.1.restriction"),
				),
			},
			{
				Config:      e.config(`data "zendesk_view" "x" { title = %q }`, e.name("twin")),
				ExpectError: regexp.MustCompile(`2 objects of type zendesk_view are named`),
			},
			{
				Config:      e.config(`data "zendesk_view" "x" { title = "nobody" }`),
				ExpectError: regexp.MustCompile(`no zendesk_view has the title "nobody"`),
			},
			{
				Config:      e.config(`data "zendesk_view" "x" { id = "1" }`),
				ExpectError: regexp.MustCompile(`HTTP 404`),
			},
			{
				Config: e.config(`
data "zendesk_view" "x" {
  id    = %q
  title = %q
}`, id, title),
				ExpectError: regexp.MustCompile(`(?s)These attributes cannot be configured together|Invalid Attribute Combination`),
			},
			{
				// A valid last step, which the post-test destroy uses.
				Config: e.config(`data "zendesk_views" "all" {}`),
			},
		},
	})
}

// Views listed without details are read one by one.
func TestAccViewDataSources_listWithoutDetails(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Views.ViewListOmitsDetails = true
	title := e.name("details")
	viewSeedView(e, title, 0, nil)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
data "zendesk_view" "x" {
  title = %q
}

data "zendesk_views" "all" {}
`, title),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_view.x", "conditions.all.0.field", "status"),
				resource.TestCheckResourceAttr("data.zendesk_views.all", "views.0.conditions.all.0.field", "status"),
				resource.TestCheckResourceAttr("data.zendesk_views.all", "views.0.execution.columns.0", "status"),
			),
		}},
	})
}
