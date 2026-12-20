// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// acctSeedUser adds a user out of band and returns its ID. A zero
// customRoleID means none.
func acctSeedUser(e *testEnv, name, role string, customRoleID int64, active bool) string {
	u := fake.Object{
		"name": name, "email": nil, "role": role, "custom_role_id": nil, "active": active, "suspended": false,
		"last_login_at": nil, "two_factor_auth_enabled": nil,
	}
	if customRoleID != 0 {
		u["custom_role_id"] = customRoleID
	}
	return e.Fake.Seed("users", u)
}

func TestAccUsersDataSource_byRole(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MaxPageSize = 2
	admin := acctSeedUser(e, "Second Admin", "admin", 0, true)
	e.Fake.Mutate("users", admin, func(o fake.Object) {
		o["email"] = "second@example.com"
		o["last_login_at"] = "2026-12-01T10:00:00Z"
		o["two_factor_auth_enabled"] = true
		o["suspended"] = true
	})
	staff := acctSeedUser(e, "Staff", "agent", fake.StaffRoleID, true)
	light := acctSeedUser(e, "Light", "agent", fake.LightAgentRoleID, true)
	acctSeedUser(e, "Deleted", "agent", fake.StaffRoleID, false)
	acctSeedUser(e, "Customer", "end-user", 0, true)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
data "zendesk_users" "admins" {
  role = "admin"
}

data "zendesk_users" "agents" {
  role = "agent"
}

data "zendesk_users" "staff" {
  role           = "agent"
  custom_role_id = %q
}`, fake.IDString(fake.StaffRoleID)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.#", "2"),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.0.id", fake.IDString(fake.AdminUserID)),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.0.email", "admin@example.com"),
				resource.TestCheckNoResourceAttr("data.zendesk_users.admins", "users.0.last_login_at"),
				resource.TestCheckNoResourceAttr("data.zendesk_users.admins", "users.0.two_factor_auth_enabled"),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.1.id", admin),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.1.last_login_at", "2026-12-01T10:00:00Z"),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.1.two_factor_auth_enabled", "true"),
				resource.TestCheckResourceAttr("data.zendesk_users.admins", "users.1.suspended", "true"),
				resource.TestCheckResourceAttr("data.zendesk_users.agents", "users.#", "3"),
				resource.TestCheckResourceAttr("data.zendesk_users.agents", "users.0.id", fake.IDString(fake.AgentUserID)),
				resource.TestCheckNoResourceAttr("data.zendesk_users.agents", "users.0.custom_role_id"),
				resource.TestCheckResourceAttr("data.zendesk_users.agents", "users.1.id", staff),
				resource.TestCheckNoResourceAttr("data.zendesk_users.agents", "users.1.email"),
				resource.TestCheckResourceAttr("data.zendesk_users.agents", "users.2.id", light),
				resource.TestCheckResourceAttr("data.zendesk_users.agents", "users.2.custom_role_id", fake.IDString(fake.LightAgentRoleID)),
				resource.TestCheckResourceAttr("data.zendesk_users.staff", "users.#", "1"),
				resource.TestCheckResourceAttr("data.zendesk_users.staff", "users.0.id", staff),
				resource.TestCheckResourceAttr("data.zendesk_users.staff", "custom_role_id", fake.IDString(fake.StaffRoleID)),
				func(*terraform.State) error {
					for _, c := range e.Fake.Calls() {
						if c.Route == "GET /api/v2/users" && (c.Query.Get("role") == "" || c.Query.Get("page[size]") == "") {
							return fmt.Errorf("users listed without a role filter or cursor pagination: %s", c.Query.Encode())
						}
					}
					if n := e.Fake.CallCount("GET /api/v2/users"); n < 4 {
						return fmt.Errorf("%d user list requests, want pages of two", n)
					}
					return nil
				},
			),
		}},
	})
}

// A list that ignores permission_set still only yields users with the
// custom role.
func TestAccUsersDataSource_permissionSetIgnored(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.UsersIgnorePermissionSet = true
	staff := acctSeedUser(e, "Staff", "agent", fake.StaffRoleID, true)
	acctSeedUser(e, "Light", "agent", fake.LightAgentRoleID, true)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
data "zendesk_users" "staff" {
  role           = "agent"
  custom_role_id = %q
}`, fake.IDString(fake.StaffRoleID)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_users.staff", "users.#", "1"),
				resource.TestCheckResourceAttr("data.zendesk_users.staff", "users.0.id", staff),
			),
		}},
	})
}

func TestAccUsersDataSource_errors(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      e.config(`data "zendesk_users" "x" {}`),
				ExpectError: regexp.MustCompile(`The argument "role" is required`),
			},
			{
				Config: e.config(`
data "zendesk_users" "x" {
  role = "owner"
}`),
				ExpectError: regexp.MustCompile(`Attribute role value must be one of`),
			},
			{
				Config: e.config(`
data "zendesk_users" "x" {
  role           = "agent"
  custom_role_id = "staff"
}`),
				ExpectError: regexp.MustCompile(`must be a numeric ID`),
			},
			{
				PreConfig: func() {
					e.Fake.FailNext("GET /api/v2/users", 1, fake.Failure{Status: http.StatusForbidden, Code: "Forbidden", Description: "No access"})
				},
				Config: e.config(`
data "zendesk_users" "x" {
  role           = "agent"
  custom_role_id = "1"
}`),
				ExpectError: regexp.MustCompile(`(?s)Listing users with role "agent" failed.*need the Enterprise plan`),
			},
		},
	})
}
