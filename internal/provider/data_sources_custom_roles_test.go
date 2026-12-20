// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccCustomRolesDataSource_basic(t *testing.T) {
	e := newTestEnv(t)
	staff := fake.IDString(fake.StaffRoleID)
	acctSeedUser(e, "Staff One", "agent", fake.StaffRoleID, true)
	acctSeedUser(e, "Staff Two", "agent", fake.StaffRoleID, true)
	acctSeedUser(e, "Staff Gone", "agent", fake.StaffRoleID, false)
	addr := "data.zendesk_custom_roles.all"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
data "zendesk_custom_roles" "all" {}

output "staff_tickets" {
  value = jsondecode(data.zendesk_custom_roles.all.custom_roles[0].configuration).ticket_access
}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "custom_roles.#", "4"),
				resource.TestCheckResourceAttr(addr, "custom_roles.0.id", staff),
				resource.TestCheckResourceAttr(addr, "custom_roles.0.name", "Staff"),
				resource.TestCheckResourceAttr(addr, "custom_roles.0.role_type", "0"),
				resource.TestCheckResourceAttr(addr, "custom_roles.0.team_member_count", "2"),
				resource.TestCheckResourceAttr(addr, "custom_roles.0.configuration",
					`{"custom_objects":{"shipment":{"scopes":["read"]}},"light_agent":false,"manage_brands":"none",`+
						`"ticket_access":"within-groups","ticket_editing":true}`),
				resource.TestCheckResourceAttr(addr, "custom_roles.3.name", "Light agent"),
				resource.TestCheckResourceAttr(addr, "custom_roles.3.role_type", "1"),
				resource.TestCheckResourceAttr(addr, "custom_roles.3.team_member_count", "0"),
				resource.TestCheckOutput("staff_tickets", "within-groups"),
			),
		}},
	})
}

func TestAccCustomRolesDataSource_planGated(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.NoCustomRoles = true
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config:      e.config(`data "zendesk_custom_roles" "all" {}`),
			ExpectError: regexp.MustCompile(`(?s)Listing custom roles failed.*need the Enterprise plan.*HTTP 403`),
		}},
	})
}

func TestAcctCanonicalJSON(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "{}"},
		{"null", "{}"},
		{`{"b":1,"a":{"d":true,"c":[2,1]}}`, `{"a":{"c":[2,1],"d":true},"b":1}`},
		{` { "x" : "y" } `, `{"x":"y"}`},
	} {
		got, err := acctCanonicalJSON(json.RawMessage(tc.in))
		if err != nil || got != tc.want {
			t.Errorf("acctCanonicalJSON(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := acctCanonicalJSON(json.RawMessage(`{`)); err == nil {
		t.Error("acctCanonicalJSON accepted invalid JSON")
	}
}
