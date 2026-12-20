// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// acctSetting reads a setting from the fake.
func (e *testEnv) acctSetting(group, key string) any {
	var v any
	e.Fake.MutateAccountSettings(func(s fake.Object) {
		g, _ := s[group].(map[string]any)
		v = g[key]
	})
	return v
}

// acctSettingEquals checks a setting in the fake.
func (e *testEnv) acctSettingEquals(group, key string, want any) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := fmt.Sprint(e.acctSetting(group, key)); got != fmt.Sprint(want) {
			return fmt.Errorf("setting %s.%s is %s, want %v", group, key, got, want)
		}
		return nil
	}
}

// acctLastSettingsBody returns the settings sent by the last PUT.
func (e *testEnv) acctLastSettingsBody() (map[string]any, error) {
	body, err := e.acctLastBody("PUT /api/v2/account/settings")
	if err != nil {
		return nil, err
	}
	s, _ := body["settings"].(map[string]any)
	return s, nil
}

func TestAccAccountSettings_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	addr := "zendesk_account_settings.this"
	var puts int
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  tickets = {
    comments_public_by_default = false
    agent_ticket_deletion      = true
  }
  branding = {
    header_color = "1F73B7"
  }
  rule = {
    macro_order = "position"
  }
  api = {
    api_token_access = false
  }
  localization = {
    time_zone = "Pacific Time (US & Canada)"
  }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", fake.Subdomain),
					resource.TestCheckResourceAttr(addr, "tickets.comments_public_by_default", "false"),
					resource.TestCheckResourceAttr(addr, "tickets.agent_ticket_deletion", "true"),
					resource.TestCheckResourceAttr(addr, "branding.header_color", "1F73B7"),
					resource.TestCheckResourceAttr(addr, "rule.macro_order", "position"),
					resource.TestCheckResourceAttr(addr, "api.api_token_access", "false"),
					resource.TestCheckResourceAttr(addr, "localization.time_zone", "Pacific Time (US & Canada)"),
					// Unconfigured settings are adopted.
					resource.TestCheckResourceAttr(addr, "tickets.tagging", "true"),
					resource.TestCheckResourceAttr(addr, "user.agent_created_welcome_emails", "true"),
					resource.TestCheckResourceAttr(addr, "brands.default_brand_id", fake.IDString(fake.DefaultBrandID)),
					resource.TestCheckResourceAttr(addr, "ticket_form.ticket_forms_instructions", "Please choose your issue below"),
					e.acctSettingEquals("tickets", "comments_public_by_default", false),
					e.acctSettingEquals("branding", "header_color", "1F73B7"),
					e.acctSettingEquals("localization", "iana_time_zone", "America/Los_Angeles"),
					// Zendesk keeps api_token_access as a string.
					e.acctSettingEquals("api", "api_token_access", "false"),
					func(*terraform.State) error {
						sent, err := e.acctLastSettingsBody()
						if err != nil {
							return err
						}
						var buf strings.Builder
						enc := json.NewEncoder(&buf)
						enc.SetEscapeHTML(false)
						_ = enc.Encode(sent)
						want := `{"api":{"api_token_access":false},"branding":{"header_color":"1F73B7"},` +
							`"localization":{"time_zone":"Pacific Time (US & Canada)"},"rule":{"macro_order":"position"},` +
							`"tickets":{"agent_ticket_deletion":true,"comments_public_by_default":false}}`
						if b := strings.TrimSpace(buf.String()); b != want {
							return fmt.Errorf("sent %s, want only the configured settings %s", b, want)
						}
						return nil
					},
				),
			},
			importStep(addr),
			importByStep(addr, "EXAMPLE"),
			{
				// Settings left out keep Zendesk's value and aren't sent.
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  tickets = {
    comments_public_by_default = false
  }
}`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.acctSettingEquals("rule", "macro_order", "position"),
					e.acctSettingEquals("tickets", "agent_ticket_deletion", true),
				),
			},
			{
				// false and "" are sent.
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  agents = {
    agent_workspace = false
  }
  ticket_form = {
    ticket_forms_instructions = ""
  }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "agents.agent_workspace", "false"),
					resource.TestCheckResourceAttr(addr, "ticket_form.ticket_forms_instructions", ""),
					resource.TestCheckResourceAttr(addr, "tickets.comments_public_by_default", "false"),
					e.acctSettingEquals("agents", "agent_workspace", false),
					e.acctSettingEquals("ticket_form", "ticket_forms_instructions", ""),
					func(*terraform.State) error {
						puts = e.Fake.CallCount("PUT /api/v2/account/settings")
						return nil
					},
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if n := e.Fake.CallCount("PUT /api/v2/account/settings"); n != puts {
				return fmt.Errorf("destroy sent %d settings updates", n-puts)
			}
			if got := e.acctSetting("agents", "agent_workspace"); got != false {
				return fmt.Errorf("destroy changed agent_workspace to %v", got)
			}
			return nil
		},
	})
}

func TestAccAccountSettings_adoptOnly(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`resource "zendesk_account_settings" "this" {}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("zendesk_account_settings.this", "agents.agent_workspace", "true"),
				resource.TestCheckResourceAttr("zendesk_account_settings.this", "branding.text_color", "FFFFFF"),
				func(*terraform.State) error {
					if n := e.Fake.CallCount("PUT /api/v2/account/settings"); n != 0 {
						return fmt.Errorf("%d settings updates sent, want 0", n)
					}
					return nil
				},
			),
		}},
	})
}

func TestAccAccountSettings_drift(t *testing.T) {
	e := newTestEnv(t)
	addr := "zendesk_account_settings.this"
	cfg := e.config(`
resource "zendesk_account_settings" "this" {
  user = {
    tagging = false
  }
}`)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				// A configured setting changed in the UI is put back.
				PreConfig: func() {
					e.Fake.MutateAccountSettings(func(s fake.Object) { s["user"].(map[string]any)["tagging"] = true })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: e.acctSettingEquals("user", "tagging", false),
			},
			{
				// Others are only read.
				PreConfig: func() {
					e.Fake.MutateAccountSettings(func(s fake.Object) { s["rule"].(map[string]any)["macro_order"] = "position" })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttr(addr, "rule.macro_order", "position"),
			},
		},
	})
}

func TestAccAccountSettings_defaultBrand(t *testing.T) {
	e := newTestEnv(t)
	brand := acctSeedBrand(e, "Hardware", e.name("hw"), nil)
	defaultBrand := fake.IDString(fake.DefaultBrandID)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  brands = {
    default_brand_id             = %q
    require_brand_on_new_tickets = true
  }
}`, brand),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_account_settings.this", "brands.default_brand_id", brand),
					e.fakeEquals("brands", &brand, "default", true),
					e.fakeEquals("brands", &defaultBrand, "default", false),
					e.acctSettingEquals("brands", "require_brand_on_new_tickets", true),
				),
			},
			{
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  brands = {
    default_brand_id = "999"
  }
}`),
				ExpectError: regexp.MustCompile(`(?s)Updating the account settings failed.*must be an active brand`),
			},
		},
	})
}

// Zendesk sends every boolean as a string.
func TestAccAccountSettings_stringBooleans(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.SettingsStringBooleans = true
	addr := "zendesk_account_settings.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  device_metadata = {
    hide_ip = true
  }
}`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "device_metadata.hide_ip", "true"),
					resource.TestCheckResourceAttr(addr, "device_metadata.enabled", "true"),
					resource.TestCheckResourceAttr(addr, "tickets.private_attachments", "false"),
				),
			},
			importStep(addr),
		},
	})
}

// Zendesk takes an IANA time zone and reports its own name; the
// configured name is kept.
func TestAccAccountSettings_timeZoneIANA(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.SettingsTimeZoneIANA = true
	addr := "zendesk_account_settings.this"
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_account_settings" "this" {
  localization = {
    time_zone = "Europe/Berlin"
  }
}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "localization.time_zone", "Europe/Berlin"),
				e.acctSettingEquals("localization", "time_zone", "Berlin"),
			),
		}},
	})
}

func TestAccAccountSettings_timeZoneInvalid(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_account_settings" "this" {
  localization = {
    time_zone = "Europe/Berlin"
  }
}`),
			ExpectError: regexp.MustCompile(`(?s)Updating the account settings failed.*not a valid time zone`),
		}},
	})
}

// Zendesk uppercases colors; the configured spelling is kept.
func TestAccAccountSettings_colorsUppercased(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Accounts.SettingsColorsUppercased = true
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_account_settings" "this" {
  branding = {
    text_color = "fafafa"
  }
}`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("zendesk_account_settings.this", "branding.text_color", "fafafa"),
				e.acctSettingEquals("branding", "text_color", "FAFAFA"),
			),
		}},
	})
}

// A setting Zendesk ignores fails the update, naming the setting.
func TestAccAccountSettings_notApplied(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: e.config(`resource "zendesk_account_settings" "this" {}`)},
			{
				PreConfig: func() {
					e.Fake.MutateAccountSettings(func(s fake.Object) { delete(s, "device_metadata") })
				},
				Config: e.config(`
resource "zendesk_account_settings" "this" {
  device_metadata = {
    hide_location = true
  }
}`),
				ExpectError: regexp.MustCompile(`(?s)The account settings doesn't match the configuration.*device_metadata.hide_location: sent\s+true, Zendesk has nothing`),
			},
		},
	})
}

// On create, a setting Zendesk ignores is a warning: the planned value is
// kept, and the next plan shows the difference.
func TestAccAccountSettings_notAppliedOnCreate(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.MutateAccountSettings(func(s fake.Object) { delete(s, "device_metadata") })
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_account_settings" "this" {
  device_metadata = {
    hide_location = true
  }
}`),
			Check:              resource.TestCheckResourceAttr("zendesk_account_settings.this", "device_metadata.hide_location", "true"),
			ExpectNonEmptyPlan: true,
		}},
	})
}

func TestAccAccountSettings_validation(t *testing.T) {
	e := newTestEnv(t)
	for _, tc := range []struct{ hcl, want string }{
		{`branding = { header_color = "#1F73B7" }`, `must be a hex color without #`},
		{`rule = { macro_order = "random" }`, `value must\s+be one of`},
		{`brands = { default_brand_id = "main" }`, `must be a numeric ID`},
		{`localization = { time_zone = "" }`, `string length must be at least 1`},
	} {
		e.test(resource.TestCase{
			Steps: []resource.TestStep{{
				Config:      e.config("resource \"zendesk_account_settings\" \"this\" {\n  %s\n}", tc.hcl),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(tc.want),
			}},
		})
	}
}

func TestAccAccountSettings_importOtherAccount(t *testing.T) {
	e := newTestEnv(t)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
import {
  to = zendesk_account_settings.this
  id = "other"
}

resource "zendesk_account_settings" "this" {}`),
			ExpectError: regexp.MustCompile(`(?s)Import the settings with the.*subdomain.*connected to`),
		}},
	})
}

func TestAcctFieldValue(t *testing.T) {
	color := acctSettingColor("header_color", "x")
	obj := map[string]any{"header_color": "1F73B7", "on": "true", "id": json.Number("360000000001"), "zero": json.Number("0")}
	if got := acctFieldValue(color, obj, types.StringValue("1f73b7")); got.(types.String).ValueString() != "1f73b7" {
		t.Errorf("color with prior = %v, want the prior spelling", got)
	}
	if got := acctFieldValue(color, obj, types.StringNull()); got.(types.String).ValueString() != "1F73B7" {
		t.Errorf("color without prior = %v", got)
	}
	if got := acctFieldValue(acctSettingBool("on", "x"), obj, nil); !got.Equal(types.BoolValue(true)) {
		t.Errorf("string boolean = %v", got)
	}
	if got := acctFieldValue(acctField{key: "id", kind: acctIDField}, obj, nil); !got.Equal(types.StringValue("360000000001")) {
		t.Errorf("id = %v", got)
	}
	if got := acctFieldValue(acctField{key: "zero", kind: acctIDField}, obj, nil); !got.IsNull() {
		t.Errorf("zero id = %v, want null", got)
	}
	if got := acctFieldValue(acctSettingBool("missing", "x"), obj, nil); !got.IsNull() {
		t.Errorf("missing = %v, want null", got)
	}
	raw := acctField{key: "text", kind: acctStringField, rawKey: "raw_text"}
	if got := acctFieldValue(raw, map[string]any{"text": "Hello", "raw_text": "{{dc.hello}}"}, nil); !got.Equal(types.StringValue("{{dc.hello}}")) {
		t.Errorf("raw = %v", got)
	}
}

func TestAcctFieldsBody(t *testing.T) {
	fields := []acctField{
		acctSettingBool("a", "x"), acctSettingBool("b", "x"),
		{key: "id", kind: acctIDField}, {key: "s", kind: acctStringField},
	}
	attrTypes := acctFieldTypes(fields)
	obj := func(vals map[string]attr.Value) types.Object {
		all := map[string]attr.Value{"a": types.BoolNull(), "b": types.BoolNull(), "id": types.StringNull(), "s": types.StringNull()}
		for k, v := range vals {
			all[k] = v
		}
		return types.ObjectValueMust(attrTypes, all)
	}
	cfg := obj(map[string]attr.Value{"a": types.BoolValue(false), "id": types.StringValue("42"), "s": types.StringValue("")})
	plan := obj(map[string]attr.Value{
		"a": types.BoolValue(false), "b": types.BoolValue(true), "id": types.StringValue("42"), "s": types.StringValue(""),
	})
	got := acctFieldsBody(fields, cfg, plan)
	if fmt.Sprint(got) != "map[a:false id:42 s:]" {
		t.Errorf("body = %v, want only the configured settings", got)
	}
	if got := acctFieldsBody(fields, types.ObjectNull(attrTypes), plan); len(got) != 0 {
		t.Errorf("body without configuration = %v", got)
	}
}

func TestAcctQuotedList(t *testing.T) {
	if got := acctQuotedList([]string{"a"}, "or"); got != "`a`" {
		t.Errorf("one = %q", got)
	}
	if got := acctQuotedList([]string{"a", "b", "c"}, "or"); got != "`a`, `b` or `c`" {
		t.Errorf("three = %q", got)
	}
}
