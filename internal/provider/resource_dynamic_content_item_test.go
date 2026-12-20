// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// contentEnableLocales makes locales active in the fake account.
func contentEnableLocales(e *testEnv, ids ...int64) {
	e.Fake.MutateAccountSettings(func(s fake.Object) {
		loc, _ := s["localization"].(map[string]any)
		list := []any{}
		for _, id := range ids {
			list = append(list, id)
		}
		loc["locale_ids"] = list
	})
}

// contentFakeVariants describes a faked item's variants as
// "locale:content:active:default", sorted.
func contentFakeVariants(e *testEnv, id string) []string {
	o, ok := e.Fake.Object("dynamic_content_items", id)
	if !ok {
		return nil
	}
	list, _ := o["variants"].([]any)
	var out []string
	for _, el := range list {
		v, _ := el.(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v:%v:%v", v["locale_id"], v["content"], v["active"], v["default"]))
	}
	sort.Strings(out)
	return out
}

func (e *testEnv) contentCheckVariants(id *string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		sort.Strings(want)
		if got := contentFakeVariants(e, *id); strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("item %s has variants %v, want %v", *id, got, want)
		}
		return nil
	}
}

func contentItemGone(e *testEnv, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object("dynamic_content_items", *id); ok {
			return fmt.Errorf("dynamic content item %s was not deleted", *id)
		}
		return nil
	}
}

func TestAccDynamicContentItem_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	contentEnableLocales(e, 1, 8, 16)
	name := e.name("Order Status")
	placeholder := "{{dc." + strings.ReplaceAll(strings.ReplaceAll(name, "-", "_"), " ", "_") + "}}"
	placeholder = strings.ToLower(placeholder)
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants = [
    { locale_id = "1", content = "Your order is on its way" },
    { locale_id = "8", content = "Ihre Bestellung ist unterwegs", active = false },
  ]
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_dynamic_content_item.test", &id),
					resource.TestCheckResourceAttr("zendesk_dynamic_content_item.test", "placeholder", placeholder),
					resource.TestCheckTypeSetElemNestedAttrs("zendesk_dynamic_content_item.test", "variants.*",
						map[string]string{"locale_id": "1", "active": "true", "default": "true"}),
					resource.TestCheckTypeSetElemNestedAttrs("zendesk_dynamic_content_item.test", "variants.*",
						map[string]string{"locale_id": "8", "active": "false", "default": "false"}),
					e.contentCheckVariants(&id, "1:Your order is on its way:true:true", "8:Ihre Bestellung ist unterwegs:false:false"),
				),
			},
			importStep("zendesk_dynamic_content_item.test"),
			importByStep("zendesk_dynamic_content_item.test", name),
			{
				// An omitted active keeps Zendesk's value; variant order
				// doesn't matter.
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants = [
    { locale_id = "8", content = "Ihre Bestellung ist unterwegs" },
    { locale_id = "1", content = "Your order is on its way" },
  ]
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckTypeSetElemNestedAttrs("zendesk_dynamic_content_item.test", "variants.*",
					map[string]string{"locale_id": "8", "active": "false"}),
			},
			{
				// Rename, move the default to an inactive variant, add a
				// variant and drop the old default.
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = "%s renamed"
  default_locale_id = "8"
  variants = [
    { locale_id = "8", content = "Unterwegs" },
    { locale_id = "16", content = "En route" },
  ]
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_dynamic_content_item.test", "name", name+" renamed"),
					resource.TestCheckResourceAttr("zendesk_dynamic_content_item.test", "placeholder", placeholder),
					resource.TestCheckResourceAttr("zendesk_dynamic_content_item.test", "default_locale_id", "8"),
					e.fakeEquals("dynamic_content_items", &id, "default_locale_id", 8),
					e.contentCheckVariants(&id, "8:Unterwegs:true:true", "16:En route:true:false"),
				),
			},
			{
				// false reaches Zendesk.
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = "%s renamed"
  default_locale_id = "8"
  variants = [
    { locale_id = "8", content = "Unterwegs" },
    { locale_id = "16", content = "En route", active = false, default = false },
  ]
}`, name),
				Check: e.contentCheckVariants(&id, "8:Unterwegs:true:true", "16:En route:false:false"),
			},
		},
		CheckDestroy: contentItemGone(e, &id),
	})
}

func TestAccDynamicContentItem_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants          = [{ locale_id = "1", content = "managed" }]
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg, Check: captureID("zendesk_dynamic_content_item.test", &id)},
			{
				// Content changed and a variant added in the UI are put back.
				PreConfig: func() {
					e.Fake.Mutate("dynamic_content_items", id, func(o fake.Object) {
						list, _ := o["variants"].([]any)
						v, _ := list[0].(map[string]any)
						v["content"] = "changed in the UI"
						o["variants"] = append(list, fake.Object{
							"id": int64(990001), "locale_id": int64(8), "content": "neu", "active": true, "default": false, "outdated": false,
						})
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_dynamic_content_item.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.contentCheckVariants(&id, "1:managed:true:true"),
			},
			{
				PreConfig: func() { e.Fake.Remove("dynamic_content_items", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_dynamic_content_item.test", plancheck.ResourceActionCreate)},
				},
				Check: captureID("zendesk_dynamic_content_item.test", &id),
			},
		},
		CheckDestroy: contentItemGone(e, &id),
	})
}

func TestAccDynamicContentItem_quirks(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Content.DynamicContentCreateIgnoresActive = true
	e.Fake.Quirks.Content.DynamicContentPlaceholderFollowsName = true
	name := e.name("quirks")
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				// Creation ignores active; the provider fixes it after.
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants = [
    { locale_id = "1", content = "Hi" },
    { locale_id = "8", content = "Hallo", active = false },
  ]
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_dynamic_content_item.test", &id),
					e.contentCheckVariants(&id, "1:Hi:true:true", "8:Hallo:false:false"),
				),
			},
			{
				// A rename that changes the placeholder isn't an error.
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = "%s two"
  default_locale_id = "1"
  variants = [
    { locale_id = "1", content = "Hi" },
    { locale_id = "8", content = "Hallo", active = false },
  ]
}`, name),
				Check: resource.TestCheckResourceAttr("zendesk_dynamic_content_item.test", "placeholder",
					"{{dc."+strings.ReplaceAll(name, "-", "_")+"_two}}"),
			},
		},
	})
}

func TestAccDynamicContentItem_errors(t *testing.T) {
	e := newTestEnv(t)
	hcl := func(locale string) string {
		return e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = %q
  variants          = [{ locale_id = %[2]q, content = "x" }]
}`, e.name("errors"), locale)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      hcl("2"),
				ExpectError: contentErr("Variants must use locales the account has active"),
			},
			{
				PreConfig: func() {
					e.Fake.Seed("dynamic_content_items", fake.Object{
						"name": e.name("taken"), "default_locale_id": int64(1), "placeholder": "{{dc.taken}}", "variants": []any{},
					})
				},
				Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants          = [{ locale_id = "1", content = "x" }]
}`, e.name("taken")),
				ExpectError: regexp.MustCompile(`(?s)already\s+exists\s+\(ID\s+\d+\),\s+and\s+names\s+are\s+unique.*import\s+\{`),
			},
			{
				PreConfig:   func() { e.Fake.Quirks.Content.NoDynamicContent = true },
				Config:      hcl("1"),
				ExpectError: contentErr("Dynamic content needs the Professional plan"),
			},
			{
				PreConfig: func() {
					e.Fake.Quirks.Content.NoDynamicContent = false
					e.Fake.Quirks.Content.DynamicContentScope = true
				},
				Config:      hcl("1"),
				ExpectError: contentErr("dynamic_content:write"),
			},
		},
	})
}

func TestAccDynamicContentItem_validation(t *testing.T) {
	e := newTestEnv(t)
	cases := map[string]string{
		`default_locale_id = "1"
  variants = [{ locale_id = "1", content = "a" }, { locale_id = "1", content = "b" }]`: `Locale 1 has more than one variant`,
		`default_locale_id = "8"
  variants = [{ locale_id = "1", content = "a" }]`: `no variant uses that locale`,
		`default_locale_id = "1"
  variants = [{ locale_id = "1", content = "a" }, { locale_id = "8", content = "b", default = true }]`: `has default = true, but default_locale_id is 1`,
		`default_locale_id = "1"
  variants = [{ locale_id = "1", content = "a", active = false }]`: `Zendesk can't deactivate the default variant`,
		`default_locale_id = "en-US"
  variants = [{ locale_id = "1", content = "a" }]`: `must be a numeric locale ID`,
	}
	var steps []resource.TestStep
	for attrs, want := range cases {
		steps = append(steps, resource.TestStep{
			Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name = "x"
  %s
}`, attrs),
			PlanOnly:    true,
			ExpectError: contentErr(want),
		})
	}
	e.test(resource.TestCase{Steps: steps})
}

func TestAccDynamicContentItem_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/dynamic_content/items", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_dynamic_content_item" "test" {
  name              = %q
  default_locale_id = "1"
  variants          = [{ locale_id = "1", content = "once" }]
}`, name),
			Check: func(*terraform.State) error {
				n := 0
				for _, o := range e.Fake.Objects("dynamic_content_items") {
					if o["name"] == name {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("%d items named %q, want 1", n, name)
				}
				return nil
			},
		}},
	})
}
