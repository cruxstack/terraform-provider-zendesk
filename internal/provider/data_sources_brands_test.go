// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccBrandDataSource_byIDAndSubdomain(t *testing.T) {
	e := newTestEnv(t)
	defaultID := fake.IDString(fake.DefaultBrandID)
	sub := e.name("ds")
	host := sub + ".example.com"
	id := acctSeedBrand(e, "Data", sub, host)
	e.Fake.Mutate("brands", id, func(o fake.Object) { o["ticket_form_ids"] = []any{int64(11), int64(12)} })
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
data "zendesk_brand" "default" {
  id = %q
}

data "zendesk_brand" "by_subdomain" {
  subdomain = upper(%q)
}`, defaultID, sub),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "subdomain", fake.Subdomain),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "name", "Example"),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "default", "true"),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "host_mapping", ""),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "brand_url", "https://example.zendesk.com"),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "help_center_state", "enabled"),
				resource.TestCheckResourceAttr("data.zendesk_brand.default", "ticket_form_ids.#", "0"),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "id", id),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "subdomain", sub),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "host_mapping", host),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "brand_url", "https://"+host),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "active", "true"),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "ticket_form_ids.#", "2"),
				resource.TestCheckResourceAttr("data.zendesk_brand.by_subdomain", "ticket_form_ids.1", "12"),
			),
		}},
	})
}

func TestAccBrandDataSource_errors(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.BrandSoftDelete = true
	a := acctSeedBrand(e, "Twin A", "twin", nil)
	b := acctSeedBrand(e, "Twin B", "Twin", nil)
	deleted := acctSeedBrand(e, "Gone", e.name("gone"), nil)
	e.Fake.Mutate("brands", deleted, func(o fake.Object) { o["is_deleted"] = true })
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
data "zendesk_brand" "test" {
  id        = "1"
  subdomain = "twin"
}`),
				ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured: \[id,subdomain\]`),
			},
			{
				Config:      e.config(`data "zendesk_brand" "test" {}`),
				ExpectError: regexp.MustCompile(`Exactly one of these attributes must be configured: \[id,subdomain\]`),
			},
			{
				Config: e.config(`
data "zendesk_brand" "test" {
  subdomain = "twin"
}`),
				ExpectError: regexp.MustCompile(fmt.Sprintf(`Brands %s, %s have the subdomain "twin"; use id instead`, a, b)),
			},
			{
				Config: e.config(`
data "zendesk_brand" "test" {
  id = "999"
}`),
				ExpectError: regexp.MustCompile(`(?s)Reading brand 999 failed.*HTTP 404`),
			},
			{
				Config: e.config(`
data "zendesk_brand" "test" {
  id = %q
}`, deleted),
				ExpectError: regexp.MustCompile(fmt.Sprintf(`Brand %s is deleted`, deleted)),
			},
			{
				Config: e.config(`
data "zendesk_brand" "test" {
  subdomain = %q
}`, e.name("gone")),
				ExpectError: regexp.MustCompile(`No brand the credential can see has the subdomain`),
			},
		},
	})
}

func TestAccBrandDataSource_agentHostMappingNull(t *testing.T) {
	e := newTestEnv(t)
	id := acctSeedBrand(e, "Hidden", e.name("hidden"), "hidden.example.com")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.acctConfigAs(fake.AgentToken, `
data "zendesk_brand" "test" {
  id = %q
}`, id),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr("data.zendesk_brand.test", "host_mapping"),
				resource.TestCheckResourceAttr("data.zendesk_brand.test", "brand_url", "https://hidden.example.com"),
			),
		}},
	})
}

func TestAccBrandsDataSource_sortedAcrossPages(t *testing.T) {
	for _, byID := range []bool{false, true} {
		t.Run(fmt.Sprintf("cursorByID=%t", byID), func(t *testing.T) {
			e := newTestEnv(t)
			e.Fake.MaxPageSize = 2
			e.Fake.Quirks.Accounts.BrandCursorByID = byID
			e.Fake.Quirks.Accounts.BrandSoftDelete = true
			acctSeedBrand(e, "zulu", e.name("zulu"), nil)
			acctSeedBrand(e, "Alpha", e.name("alpha"), "alpha.example.com")
			acctSeedBrand(e, "mike", e.name("mike"), nil)
			gone := acctSeedBrand(e, "Bravo", e.name("bravo"), nil)
			e.Fake.Mutate("brands", gone, func(o fake.Object) { o["is_deleted"] = true })
			e.test(resource.TestCase{
				Steps: []resource.TestStep{{
					Config: e.config(`data "zendesk_brands" "all" {}`),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.#", "4"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.0.name", "Alpha"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.0.host_mapping", "alpha.example.com"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.1.name", "Example"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.1.default", "true"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.2.name", "mike"),
						resource.TestCheckResourceAttr("data.zendesk_brands.all", "brands.3.name", "zulu"),
						func(*terraform.State) error {
							if n := e.Fake.CallCount("GET /api/v2/brands"); n < 3 {
								return fmt.Errorf("%d brand list requests, want at least 3 pages", n)
							}
							return nil
						},
					),
				}},
			})
		})
	}
}
