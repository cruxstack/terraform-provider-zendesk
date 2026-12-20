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

func TestAccGroupDataSources(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("lookup")
	id := e.Fake.Seed("groups", fake.Object{"name": name, "description": "found", "is_public": false, "default": false, "deleted": false})
	gone := e.Fake.Seed("groups", fake.Object{"name": e.name("gone"), "description": "", "is_public": true, "default": false, "deleted": true})
	e.Fake.Seed("groups", fake.Object{"name": e.name("twin"), "description": "", "is_public": true, "default": false, "deleted": false})
	e.Fake.Seed("groups", fake.Object{"name": e.name("twin"), "description": "", "is_public": true, "default": false, "deleted": false})
	var numeric string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
data "zendesk_group" "by_name" {
  name = %q
}

data "zendesk_group" "by_name_any_case" {
  name = upper(%q)
}

data "zendesk_group" "by_id" {
  id = %q
}

data "zendesk_groups" "all" {}
`, name, name, id),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.zendesk_group.by_name", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_group.by_name", "description", "found"),
					resource.TestCheckResourceAttr("data.zendesk_group.by_name", "is_public", "false"),
					resource.TestCheckResourceAttr("data.zendesk_group.by_name_any_case", "id", id),
					resource.TestCheckResourceAttr("data.zendesk_group.by_id", "name", name),
					// The default group, the lookup group and the twins; the
					// deleted group is left out.
					resource.TestCheckResourceAttr("data.zendesk_groups.all", "groups.#", "4"),
					resource.TestCheckResourceAttr("data.zendesk_groups.all", "groups.0.name", "Support"),
					resource.TestCheckResourceAttr("data.zendesk_groups.all", "groups.1.id", id),
				),
			},
			{
				Config:      e.config(`data "zendesk_group" "x" { name = %q }`, e.name("twin")),
				ExpectError: regexp.MustCompile(`2 objects of type zendesk_group are named`),
			},
			{
				Config:      e.config(`data "zendesk_group" "x" { name = "nobody" }`),
				ExpectError: regexp.MustCompile(`no zendesk_group is named "nobody"`),
			},
			{
				Config:      e.config(`data "zendesk_group" "x" { id = %q }`, gone),
				ExpectError: regexp.MustCompile(`deleted`),
			},
			{
				Config:      e.config(`data "zendesk_group" "x" { id = "1" }`),
				ExpectError: regexp.MustCompile(`HTTP 404`),
			},
			{
				Config: e.config(`
data "zendesk_group" "x" {
  id   = %q
  name = %q
}`, id, name),
				ExpectError: regexp.MustCompile(`(?s)These attributes cannot be configured together|Invalid Attribute Combination`),
			},
			{
				// A numeric name is a name, not an ID.
				PreConfig: func() {
					numeric = e.Fake.Seed("groups", fake.Object{"name": "2024", "description": "", "is_public": true, "default": false, "deleted": false})
				},
				Config: e.config(`data "zendesk_group" "numeric" { name = "2024" }`),
				Check: func(s *terraform.State) error {
					return resource.TestCheckResourceAttr("data.zendesk_group.numeric", "id", numeric)(s)
				},
			},
		},
	})
}
