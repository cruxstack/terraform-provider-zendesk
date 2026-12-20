// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccAccountDataSource_basic(t *testing.T) {
	e := newTestEnv(t)
	addr := "data.zendesk_account.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`data "zendesk_account" "this" {}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "id", fake.Subdomain),
				resource.TestCheckResourceAttr(addr, "subdomain", fake.Subdomain),
				resource.TestCheckResourceAttr(addr, "credential_type", "access_token"),
				resource.TestCheckResourceAttr(addr, "user.id", fake.IDString(fake.AdminUserID)),
				resource.TestCheckResourceAttr(addr, "user.name", "Fake Admin"),
				resource.TestCheckResourceAttr(addr, "user.email", "admin@example.com"),
				resource.TestCheckResourceAttr(addr, "user.role", "admin"),
				resource.TestCheckNoResourceAttr(addr, "user.custom_role_id"),
				resource.TestCheckResourceAttr(addr, "rate_limit", "2500"),
				resource.TestCheckResourceAttr(addr, "request_budget", "1000000"),
				resource.TestCheckResourceAttr(addr, "default_brand_id", fake.IDString(fake.DefaultBrandID)),
				resource.TestCheckResourceAttr(addr, "time_zone", "Eastern Time (US & Canada)"),
				resource.TestCheckResourceAttr(addr, "iana_time_zone", "America/New_York"),
				resource.TestCheckResourceAttr(addr, "default_locale", "en-US"),
				resource.TestCheckResourceAttr(addr, "locale_ids.#", "2"),
				resource.TestCheckResourceAttr(addr, "locale_ids.0", "1"),
				resource.TestCheckResourceAttr(addr, "locale_ids.1", "8"),
				resource.TestCheckResourceAttr(addr, "agent_workspace", "true"),
				resource.TestCheckResourceAttr(addr, "multiple_organizations", "false"),
				// Zendesk sends api_token_access as the string "true".
				resource.TestCheckResourceAttr(addr, "api_token_access", "true"),
				resource.TestCheckResourceAttr(addr, "api_password_access_end_users", "false"),
			),
		}},
	})
}

// Settings Zendesk leaves out are null, and booleans sent as strings are
// read.
func TestAccAccountDataSource_sparseSettings(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MutateAccountSettings(func(s fake.Object) {
		delete(s, "agents")
		delete(s, "user")
		s["api"] = fake.Object{"api_token_access": "false", "api_password_access_end_users": nil}
		s["localization"] = fake.Object{"locale_ids": []any{}}
	})
	addr := "data.zendesk_account.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`data "zendesk_account" "this" {}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(addr, "agent_workspace"),
				resource.TestCheckNoResourceAttr(addr, "multiple_organizations"),
				resource.TestCheckResourceAttr(addr, "api_token_access", "false"),
				resource.TestCheckNoResourceAttr(addr, "api_password_access_end_users"),
				resource.TestCheckResourceAttr(addr, "locale_ids.#", "0"),
				resource.TestCheckResourceAttr(addr, "default_locale", ""),
			),
		}},
	})
}

func TestAccAccountDataSource_agentWithCustomRole(t *testing.T) {
	e := newTestEnv(t)
	agentID := fake.IDString(fake.AgentUserID)
	e.Fake.Mutate("users", agentID, func(o fake.Object) { o["custom_role_id"] = fake.StaffRoleID })
	addr := "data.zendesk_account.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.acctConfigAs(fake.AgentToken, `data "zendesk_account" "this" {}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "user.id", agentID),
				resource.TestCheckResourceAttr(addr, "user.role", "agent"),
				resource.TestCheckResourceAttr(addr, "user.custom_role_id", fake.IDString(fake.StaffRoleID)),
			),
		}},
	})
}

func TestAccAccountDataSource_clientCredentials(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "zendesk" {
  subdomain     = %q
  client_id     = %q
  client_secret = %q
}

data "zendesk_account" "this" {}`, fake.Subdomain, fake.ClientID, fake.ClientSecret),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_account.this", "credential_type", "client_credentials"),
				resource.TestCheckResourceAttr("data.zendesk_account.this", "user.role", "admin"),
			),
		}},
	})
}
