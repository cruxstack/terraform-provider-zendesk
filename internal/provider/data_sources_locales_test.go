// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccLocalesDataSource_basic(t *testing.T) {
	e := newTestEnv(t)
	addr := "data.zendesk_locales.all"
	cfg := e.config(`data "zendesk_locales" "all" {}`)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", fake.Subdomain),
					resource.TestCheckResourceAttr(addr, "locales.#", "2"),
					resource.TestCheckResourceAttr(addr, "locales.0.id", "1"),
					resource.TestCheckResourceAttr(addr, "locales.0.locale", "en-US"),
					resource.TestCheckResourceAttr(addr, "locales.0.name", "English"),
					resource.TestCheckResourceAttr(addr, "locales.1.locale", "de"),
				),
			},
			{
				// The account's locales follow its settings; the default comes first.
				PreConfig: func() {
					e.Fake.MutateAccountSettings(func(s fake.Object) {
						s["localization"] = fake.Object{"locale_ids": []any{1, 67}, "default_locale_identifier": "fr"}
					})
				},
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "locales.#", "3"),
					resource.TestCheckResourceAttr(addr, "locales.0.locale", "fr"),
					resource.TestCheckResourceAttr(addr, "locales.0.id", "16"),
					resource.TestCheckResourceAttr(addr, "locales.1.locale", "en-US"),
					resource.TestCheckResourceAttr(addr, "locales.2.name", "日本語"),
				),
			},
		},
	})
}
