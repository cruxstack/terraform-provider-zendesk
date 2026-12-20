// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestProviderSchemaIsValid(t *testing.T) {
	ctx := context.Background()
	p := New("test")()
	var resp provider.SchemaResponse
	p.Schema(ctx, provider.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	pp := p.(*Provider)
	if len(pp.Resources(ctx)) == 0 || len(pp.DataSources(ctx)) == 0 {
		t.Fatal("no resources or data sources registered")
	}
}

const groupsLookup = `
data "zendesk_group" "support" {
  name = "Support"
}`

func TestAccProvider_clientCredentials(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "zendesk" {
  subdomain      = %q
  client_id      = %q
  client_secret  = %q
  token_lifetime = 600
}
`, fake.Subdomain, fake.ClientID, fake.ClientSecret) + groupsLookup,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_group.support", "default", "true"),
				func(*terraform.State) error {
					total, noExpiry := e.Fake.Minted()
					if total == 0 || noExpiry != 0 {
						return fmt.Errorf("minted %d tokens, %d without expires_in; want tokens that expire", total, noExpiry)
					}
					return nil
				},
			),
		}},
	})
}

func TestAccProvider_clientCredentialsScope(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.SecurityScope = true
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "zendesk" {
  subdomain     = %q
  client_id     = %q
  client_secret = %q
  scope         = "read write security:read"
}

data "zendesk_security_settings" "this" {}
`, fake.Subdomain, fake.ClientID, fake.ClientSecret),
			Check: resource.TestCheckResourceAttr("data.zendesk_security_settings.this", "id", fake.Subdomain),
		}},
	})
}

func TestAccProvider_environment(t *testing.T) {
	e := newTestEnv(t)
	t.Setenv(EnvSubdomain, fake.Subdomain)
	t.Setenv(EnvAccessToken, fake.AdminToken)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: `provider "zendesk" {}` + groupsLookup,
			Check:  resource.TestCheckResourceAttr("data.zendesk_group.support", "name", "Support"),
		}},
	})
}

// One half of the client credentials in the config, the other in the
// environment.
func TestAccProvider_clientSecretFromEnvironment(t *testing.T) {
	e := newTestEnv(t)
	t.Setenv(EnvClientSecret, fake.ClientSecret)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "zendesk" {
  subdomain = %q
  client_id = %q
}
`, fake.Subdomain, fake.ClientID) + groupsLookup,
			Check: resource.TestCheckResourceAttr("data.zendesk_group.support", "default", "true"),
		}},
	})
}

func TestAccProvider_accessTokenWinsOverClientCredentials(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "zendesk" {
  subdomain     = %q
  access_token  = %q
  client_id     = %q
  client_secret = "wrong"
}
`, fake.Subdomain, fake.AdminToken, fake.ClientID) + groupsLookup,
			Check: func(*terraform.State) error {
				if total, _ := e.Fake.Minted(); total != 0 {
					return fmt.Errorf("minted %d tokens, want none", total)
				}
				return nil
			},
		}},
	})
}

func TestAccProvider_errors(t *testing.T) {
	e := newTestEnv(t)
	t.Setenv(EnvSubdomain, "")
	t.Setenv(EnvAccessToken, "")
	t.Setenv(EnvClientID, "")
	t.Setenv(EnvClientSecret, "")
	for name, tc := range map[string]struct{ cfg, err string }{
		"no credentials": {
			fmt.Sprintf(`provider "zendesk" { subdomain = %q }`, fake.Subdomain),
			`Missing Zendesk credentials`,
		},
		"no subdomain": {
			fmt.Sprintf(`provider "zendesk" { access_token = %q }`, fake.AdminToken),
			`Missing Zendesk subdomain`,
		},
		"bad subdomain": {
			fmt.Sprintf(`provider "zendesk" {
  subdomain    = "example.zendesk.com"
  access_token = %q
}`, fake.AdminToken),
			`must be a subdomain`,
		},
		"half of client credentials": {
			fmt.Sprintf(`provider "zendesk" {
  subdomain = %q
  client_id = %q
}`, fake.Subdomain, fake.ClientID),
			`client_secret`,
		},
		"rejected token": {
			fmt.Sprintf(`provider "zendesk" {
  subdomain    = %q
  access_token = "expired"
}`, fake.Subdomain),
			`Connecting to Zendesk failed`,
		},
		"short token lifetime": {
			fmt.Sprintf(`provider "zendesk" {
  subdomain      = %q
  client_id      = %q
  client_secret  = %q
  token_lifetime = 60
}`, fake.Subdomain, fake.ClientID, fake.ClientSecret),
			`token_lifetime`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e.test(resource.TestCase{
				Steps: []resource.TestStep{{
					Config:      tc.cfg + groupsLookup,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

func TestAccProvider_invalidBudgetEnvironment(t *testing.T) {
	e := newTestEnv(t)
	t.Setenv(EnvMaxRequestsPerMinute, "lots")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config:      e.providerConfig() + groupsLookup,
			ExpectError: regexp.MustCompile(`Invalid ` + EnvMaxRequestsPerMinute),
		}},
	})
}
