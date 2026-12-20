// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccSecuritySettingsDataSource_basic(t *testing.T) {
	e := newTestEnv(t)
	addr := "data.zendesk_security_settings.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`data "zendesk_security_settings" "this" {}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "id", fake.Subdomain),
				resource.TestCheckResourceAttr(addr, "admins_can_set_user_passwords", "false"),
				resource.TestCheckResourceAttr(addr, "agent_session_timeout", "480"),
				resource.TestCheckResourceAttr(addr, "maximum_session_duration", "720"),
				resource.TestCheckResourceAttr(addr, "assumption_duration", "day"),
				resource.TestCheckResourceAttr(addr, "csp_blocking_enabled", "true"),
				resource.TestCheckResourceAttr(addr, "ip_restriction_enabled", "false"),
				resource.TestCheckResourceAttr(addr, "ip_ranges.#", "0"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.security_policy_id", "350"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.security_policy_name", "recommended"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.two_factor_enforce", "true"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.remote_bypass", "2"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.remote_bypass_name", "admins"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.office_365_allowed_tids.#", "0"),
				resource.TestCheckNoResourceAttr(addr, "agent_authentication.primary_external_auth"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.password.password_length", "5"),
				resource.TestCheckResourceAttr(addr, "agent_authentication.password.failed_attempts_allowed", "10"),
				resource.TestCheckNoResourceAttr(addr, "agent_authentication.password.max_sequence"),
				resource.TestCheckNoResourceAttr(addr, "agent_authentication.password.password_duration"),
				resource.TestCheckResourceAttr(addr, "end_user_authentication.zendesk_login", "true"),
				resource.TestCheckResourceAttr(addr, "end_user_authentication.twitter_login", "false"),
				// Not sent for end users.
				resource.TestCheckNoResourceAttr(addr, "end_user_authentication.two_factor_enforce"),
			),
		}},
	})
}

func TestAccSecuritySettingsDataSource_sparse(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MutateSecuritySettings(func(s fake.Object) {
		auth := s["authentication"].(fake.Object)
		agent := auth["agent"].(fake.Object)
		delete(agent, "password")
		agent["office_365_allowed_tids"] = "tenant-a  tenant-b"
		delete(auth, "end_user")
		s["ip"] = fake.Object{"ip_ranges": "10.0.0.0/8 192.168.1.1", "ip_restriction_enabled": true, "enable_agent_ip_restrictions": true}
		delete(s, "mobile_app_access")
	})
	addr := "data.zendesk_security_settings.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`data "zendesk_security_settings" "this" {}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "agent_authentication.password.%"),
					resource.TestCheckResourceAttr(addr, "agent_authentication.office_365_allowed_tids.#", "2"),
					resource.TestCheckResourceAttr(addr, "agent_authentication.office_365_allowed_tids.1", "tenant-b"),
					resource.TestCheckNoResourceAttr(addr, "end_user_authentication.%"),
					resource.TestCheckResourceAttr(addr, "ip_restriction_enabled", "true"),
					resource.TestCheckResourceAttr(addr, "enable_agent_ip_restrictions", "true"),
					resource.TestCheckResourceAttr(addr, "ip_ranges.#", "2"),
					resource.TestCheckResourceAttr(addr, "ip_ranges.0", "10.0.0.0/8"),
					resource.TestCheckNoResourceAttr(addr, "mobile_app_access"),
				),
			},
			{
				PreConfig: func() { e.Fake.MutateSecuritySettings(func(s fake.Object) { delete(s, "ip") }) },
				Config:    e.config(`data "zendesk_security_settings" "this" {}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "ip_restriction_enabled"),
					resource.TestCheckResourceAttr(addr, "ip_ranges.#", "0"),
				),
			},
		},
	})
}

func TestAccSSODataSource_configurations(t *testing.T) {
	e := newTestEnv(t)
	addr := "data.zendesk_sso.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`data "zendesk_sso" "this" {}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", fake.Subdomain),
					resource.TestCheckResourceAttr(addr, "configurations.#", "0"),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Seed("remote_authentications", fake.Object{
						"id": 1234, "name": "JWT Provider", "auth_mode": 3, "auth_mode_name": "jwt", "is_active": true,
						"agent": false, "agent_primary": false, "end_user": true, "end_user_primary": false,
						"can_display_button_to_end_users": false, "can_display_button_to_team_members": false,
						"ip_ranges": nil, "label": "MyJWT", "masked_secret": "16egqn******", "priority": 1,
						"remote_login_url": "https://idp.example.com/jwt/login", "remote_logout_url": "https://idp.example.com/jwt/logout",
						"update_external_ids": false,
					})
					e.Fake.Seed("remote_authentications", fake.Object{
						"id": 5678, "name": "SAML Provider", "auth_mode": 2, "auth_mode_name": "saml", "is_active": false,
						"agent": true, "agent_primary": true, "end_user": false, "end_user_primary": false,
						"can_display_button_to_end_users": false, "can_display_button_to_team_members": true,
						"fingerprint": "AB:CD", "ip_ranges": "10.0.*.* 192.168.1.1", "label": "MySAML", "priority": 2,
						"remote_login_url": "https://idp.example.com/saml/login", "remote_logout_url": "https://idp.example.com/saml/logout",
					})
					e.Fake.Seed("remote_authentications", fake.Object{
						"id": 9012, "name": "OIDC", "auth_mode": 4, "auth_mode_name": "oidc", "is_active": false,
						"agent": false, "agent_primary": false, "end_user": false, "end_user_primary": false,
						"can_display_button_to_end_users": true, "can_display_button_to_team_members": true,
						"auth_flow": "PKCE", "auth_url": "https://idp.example.com/auth", "auto_discovery": false,
						"client_id": "abcdef", "issuer_url": "https://idp.example.com/issuer", "jwks_url": "https://idp.example.com/jwks",
						"masked_client_secret": "SRT2hj******", "label": "MyOIDC", "priority": 1, "remote_login_url": "",
						"remote_logout_url": "", "scope": "openid email", "token_url": "https://idp.example.com/token",
						"user_info_url": "https://idp.example.com/user",
					})
				},
				Config: e.config(`data "zendesk_sso" "this" {}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "configurations.#", "3"),
					resource.TestCheckResourceAttr(addr, "configurations.0.id", "1234"),
					resource.TestCheckResourceAttr(addr, "configurations.0.auth_mode_name", "jwt"),
					resource.TestCheckResourceAttr(addr, "configurations.0.is_active", "true"),
					resource.TestCheckResourceAttr(addr, "configurations.0.update_external_ids", "false"),
					resource.TestCheckResourceAttr(addr, "configurations.0.ip_ranges.#", "0"),
					resource.TestCheckNoResourceAttr(addr, "configurations.0.fingerprint"),
					resource.TestCheckNoResourceAttr(addr, "configurations.0.masked_secret"),
					resource.TestCheckResourceAttr(addr, "configurations.1.auth_mode", "2"),
					resource.TestCheckResourceAttr(addr, "configurations.1.agent_primary", "true"),
					resource.TestCheckResourceAttr(addr, "configurations.1.fingerprint", "AB:CD"),
					resource.TestCheckResourceAttr(addr, "configurations.1.ip_ranges.#", "2"),
					resource.TestCheckResourceAttr(addr, "configurations.1.ip_ranges.0", "10.0.*.*"),
					resource.TestCheckNoResourceAttr(addr, "configurations.1.update_external_ids"),
					resource.TestCheckResourceAttr(addr, "configurations.2.auth_flow", "PKCE"),
					resource.TestCheckResourceAttr(addr, "configurations.2.scope", "openid email"),
					resource.TestCheckResourceAttr(addr, "configurations.2.remote_logout_url", ""),
					resource.TestCheckResourceAttr(addr, "configurations.2.priority", "1"),
				),
			},
		},
	})
}

// Zendesk documents security settings and SSO under the security:read
// scope, which read may not include.
func TestAccSecurityDataSources_securityScope(t *testing.T) {
	for _, ds := range []string{"zendesk_security_settings", "zendesk_sso"} {
		t.Run(ds, func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.Quirks.Accounts.SecurityScope = true
			const scoped = "fake-security-token"
			e.Fake.AddToken(scoped, fake.AdminUserID, "read", "write", "security:read")
			cfg := fmt.Sprintf(`data %q "this" {}`, ds)
			e.test(resource.TestCase{
				Steps: []resource.TestStep{
					{
						Config:      e.config("%s", cfg),
						ExpectError: regexp.MustCompile("(?s)`security:read`.*`read`\\s+may\\s+not\\s+include\\s+it.*HTTP 403"),
					},
					{
						Config: e.acctConfigAs(scoped, "%s", cfg),
						Check:  resource.TestCheckResourceAttr("data."+ds+".this", "id", fake.Subdomain),
					},
				},
			})
		})
	}
}

func TestAccSecurityDataSources_agentForbidden(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      e.acctConfigAs(fake.AgentToken, `data "zendesk_security_settings" "this" {}`),
				ExpectError: regexp.MustCompile(`(?s)Reading the security settings failed.*Only admins can\s+read`),
			},
			{
				Config:      e.acctConfigAs(fake.AgentToken, `data "zendesk_sso" "this" {}`),
				ExpectError: regexp.MustCompile(`(?s)Listing SSO configurations failed.*Only admins can\s+read`),
			},
		},
	})
}
