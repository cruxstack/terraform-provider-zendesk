// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

const ruleWebhookPut = "PUT /api/v2/webhooks/{id}"

// ruleCheckCreds checks the credentials the fake holds for a webhook.
func ruleCheckCreds(e *testEnv, id *string, typ string, data map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		c, ok := e.Fake.WebhookCredentials(*id)
		if typ == "" {
			if ok {
				return fmt.Errorf("webhook %s still has credentials %v", *id, c)
			}
			return nil
		}
		if !ok {
			return fmt.Errorf("webhook %s has no credentials", *id)
		}
		want := map[string]any{"type": typ, "data": data}
		if ruleJSON(c) != ruleJSON(want) {
			return fmt.Errorf("webhook %s credentials are %s, want %s", *id, ruleJSON(c), ruleJSON(want))
		}
		return nil
	}
}

// ruleCheckLastPutSentCreds checks whether the last webhook PUT carried
// credentials.
func ruleCheckLastPutSentCreds(e *testEnv, want bool) resource.TestCheckFunc {
	return func(*terraform.State) error {
		body, err := ruleLastBody(e, ruleWebhookPut)
		if err != nil {
			return err
		}
		hook, _ := body["webhook"].(map[string]any)
		auth, _ := hook["authentication"].(map[string]any)
		if _, sent := auth["data"]; sent != want {
			return fmt.Errorf("the last PUT sent credentials: %t, want %t (body %s)", sent, want, ruleJSON(body))
		}
		return nil
	}
}

func TestAccWebhook_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("hook")
	var id string
	webhook := func(extra string) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
%s
}`, name, extra)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: webhook(`
  description   = "Ticket events"
  subscriptions = ["conditional_ticket_events"]
  custom_headers = {
    "X-Source" = "zendesk"
  }
  authentication = {
    type         = "bearer_token"
    add_position = "header"
    token        = "secret-1"
  }
  authentication_version = 1`),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_webhook.test", &id),
					resource.TestMatchResourceAttr("zendesk_webhook.test", "id", regexp.MustCompile(`^01[0-9A-Z]{24}$`)),
					resource.TestCheckResourceAttr("zendesk_webhook.test", "description", "Ticket events"),
					resource.TestCheckResourceAttr("zendesk_webhook.test", "custom_headers.X-Source", "zendesk"),
					resource.TestCheckResourceAttr("zendesk_webhook.test", "authentication.type", "bearer_token"),
					resource.TestCheckNoResourceAttr("zendesk_webhook.test", "authentication.token"),
					e.fakeEquals("webhooks", &id, "description", "Ticket events"),
					ruleCheckCreds(e, &id, "bearer_token", map[string]string{"token": "secret-1"}),
				),
			},
			importStep("zendesk_webhook.test", "authentication_version"),
			importByStep("zendesk_webhook.test", name, "authentication_version"),
			{
				// A new token alone isn't sent: the PUT keeps the stored one.
				Config: webhook(`
  description   = "Ticket events v2"
  subscriptions = ["conditional_ticket_events"]
  custom_headers = {
    "X-Source" = "zendesk"
  }
  authentication = {
    type         = "bearer_token"
    add_position = "header"
    token        = "secret-2"
  }
  authentication_version = 1`),
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("webhooks", &id, "description", "Ticket events v2"),
					ruleCheckLastPutSentCreds(e, false),
					ruleCheckCreds(e, &id, "bearer_token", map[string]string{"token": "secret-1"}),
				),
			},
			{
				// A new authentication_version sends it.
				Config: webhook(`
  description   = "Ticket events v2"
  subscriptions = ["conditional_ticket_events"]
  custom_headers = {
    "X-Source" = "zendesk"
  }
  authentication = {
    type         = "bearer_token"
    add_position = "header"
    token        = "secret-2"
  }
  authentication_version = 2`),
				Check: resource.ComposeAggregateTestCheckFunc(
					ruleCheckLastPutSentCreds(e, true),
					ruleCheckCreds(e, &id, "bearer_token", map[string]string{"token": "secret-2"}),
				),
			},
			{
				// A new authentication type sends its credentials.
				Config: webhook(`
  description   = "Ticket events v2"
  subscriptions = ["conditional_ticket_events"]
  custom_headers = {
    "X-Source" = "zendesk"
  }
  authentication = {
    type         = "basic_auth"
    add_position = "header"
    username     = "zendesk"
    password     = "hunter2"
  }
  authentication_version = 2`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_webhook.test", "authentication.type", "basic_auth"),
					resource.TestCheckNoResourceAttr("zendesk_webhook.test", "authentication.password"),
					ruleCheckCreds(e, &id, "basic_auth", map[string]string{"username": "zendesk", "password": "hunter2"}),
				),
			},
			{
				// Omitted optional attributes keep Zendesk's values.
				Config: webhook(`
  authentication = {
    type         = "basic_auth"
    add_position = "header"
    username     = "zendesk"
    password     = "hunter2"
  }
  authentication_version = 2`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_webhook.test", "subscriptions.#", "1"),
					e.fakeEquals("webhooks", &id, "description", "Ticket events v2"),
					e.fakeEquals("webhooks", &id, "custom_headers", map[string]any{"X-Source": "zendesk"}),
				),
			},
			{
				// "" and {} clear; removing authentication deletes it.
				Config: e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "inactive"
  description    = ""
  custom_headers = {}
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_webhook.test", "description", ""),
					resource.TestCheckResourceAttr("zendesk_webhook.test", "custom_headers.%", "0"),
					resource.TestCheckNoResourceAttr("zendesk_webhook.test", "authentication"),
					e.fakeEquals("webhooks", &id, "description", ""),
					e.fakeEquals("webhooks", &id, "status", "inactive"),
					e.checkFake("webhooks", &id, func(o fake.Object) error {
						if h, ok := o["custom_headers"].(map[string]any); ok && len(h) > 0 {
							return fmt.Errorf("custom headers weren't cleared: %v", h)
						}
						if _, ok := o["authentication"]; ok {
							return fmt.Errorf("authentication wasn't removed: %v", o["authentication"])
						}
						return nil
					}),
					ruleCheckCreds(e, &id, "", nil),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if _, ok := e.Fake.Object("webhooks", id); ok {
				return fmt.Errorf("webhook %s was not deleted", id)
			}
			return nil
		},
	})
}

// With null ignored, only {} clears the headers.
func TestAccWebhook_clearHeadersWhenNullIgnored(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Rules.WebhookNullHeadersIgnored = true
	name := e.name("headers")
	var id string
	cfg := func(headers string) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  custom_headers = %s
}`, name, headers)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(`{ "X-Source" = "zendesk" }`), Check: captureID("zendesk_webhook.test", &id)},
			{
				Config: cfg(`{}`),
				Check: e.checkFake("webhooks", &id, func(o fake.Object) error {
					if h, ok := o["custom_headers"].(map[string]any); ok && len(h) > 0 {
						return fmt.Errorf("custom headers weren't cleared: %v", h)
					}
					return nil
				}),
			},
		},
	})
}

func TestAccWebhook_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	var id string
	cfg := e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  description    = "managed"
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["conditional_ticket_events"]
  authentication = {
    type         = "api_key"
    add_position = "header"
    header_name  = "X-Api-Key"
    header_value = "key-1"
  }
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_webhook.test", &id),
					ruleCheckCreds(e, &id, "api_key", map[string]string{"name": "X-Api-Key", "value": "key-1"}),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("webhooks", id, func(o fake.Object) {
						o["description"] = "changed in the UI"
						o["status"] = "inactive"
					})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_webhook.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("webhooks", &id, "description", "managed"),
					e.fakeEquals("webhooks", &id, "status", "active"),
					ruleCheckLastPutSentCreds(e, false),
				),
			},
			{
				// Authentication removed in the UI is added back, with credentials.
				PreConfig: func() {
					e.Fake.Mutate("webhooks", id, func(o fake.Object) { delete(o, "authentication") })
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_webhook.test", plancheck.ResourceActionUpdate)},
				},
				Check: ruleCheckLastPutSentCreds(e, true),
			},
			{
				PreConfig: func() { e.Fake.Remove("webhooks", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_webhook.test", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccWebhook_validation(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(attrs string) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name     = "invalid"
  endpoint = "https://hooks.example.com/zendesk"
  status   = "active"
%s
}`, attrs)
	}
	steps := []struct{ attrs, err string }{
		{`
  http_method    = "POST"
  request_format = "json"
  authentication = {
    type         = "bearer_token"
    add_position = "header"
  }`, `Missing token`},
		{`
  http_method    = "POST"
  request_format = "json"
  authentication = {
    type         = "basic_auth"
    add_position = "header"
    username     = "u"
    password     = "p"
    token        = "t"
  }`, `Unexpected token`},
		{`
  http_method            = "POST"
  request_format         = "json"
  authentication_version = 1`, `authentication`},
		{`
  http_method    = "GET"
  request_format = "json"
  subscriptions  = ["zen:event-type:user.deleted"]`, `Event webhooks must use POST`},
		{`
  http_method    = "POST"
  request_format = "xml"
  subscriptions  = ["zen:event-type:user.deleted"]`, `Event webhooks must use json`},
		{`
  http_method    = "POST"
  request_format = "json"
  subscriptions  = ["conditional_ticket_events", "zen:event-type:user.deleted"]`, `conditional_ticket_events must be alone`},
		{`
  http_method    = "FETCH"
  request_format = "json"`, `value must be one of`},
	}
	var ts []resource.TestStep
	for _, s := range steps {
		ts = append(ts, resource.TestStep{Config: cfg(s.attrs), ExpectError: regexp.MustCompile(s.err)})
	}
	e.test(resource.TestCase{Steps: ts})
}

// Changing the authentication type needs the new credentials in the
// configuration.
func TestAccWebhook_typeChangeNeedsCredentials(t *testing.T) {
	e := newTestEnv(t)
	cfg := func(auth string) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  authentication = %s
}`, e.name("type"), auth)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{Config: cfg(`{ type = "bearer_token", add_position = "header", token = "t" }`)},
			{Config: cfg(`{ type = "bearer_token", add_position = "header" }`), PlanOnly: true},
			{
				Config:      cfg(`{ type = "basic_auth", add_position = "header", username = "u" }`),
				ExpectError: regexp.MustCompile(`Missing password`),
			},
		},
	})
}

func TestAccWebhook_subscriptions(t *testing.T) {
	cfg := func(e *testEnv, subs string) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = %s
}`, e.name("subs"), subs)
	}
	t.Run("changeable", func(t *testing.T) {
		e := newTestEnv(t)
		var id string
		e.test(resource.TestCase{
			Steps: []resource.TestStep{
				{Config: cfg(e, `["conditional_ticket_events"]`), Check: captureID("zendesk_webhook.test", &id)},
				{
					Config: cfg(e, `["zen:event-type:user.deleted", "zen:event-type:user.created"]`),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_webhook.test", plancheck.ResourceActionUpdate)},
					},
					Check: e.fakeEquals("webhooks", &id, "subscriptions", []any{"zen:event-type:user.created", "zen:event-type:user.deleted"}),
				},
			},
		})
	})
	t.Run("fixed", func(t *testing.T) {
		e := newTestEnv(t)
		e.Fake.Quirks.Rules.WebhookSubscriptionsFixed = true
		e.test(resource.TestCase{
			Steps: []resource.TestStep{
				{Config: cfg(e, `["conditional_ticket_events"]`)},
				{
					Config:      cfg(e, `["zen:event-type:user.deleted"]`),
					ExpectError: regexp.MustCompile(`subscriptions can't be changed`),
				},
			},
		})
	})
}

func TestAccWebhook_deleteInUse(t *testing.T) {
	hook := func(e *testEnv) string {
		return e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["conditional_ticket_events"]
}`, e.name("used"))
	}
	callWebhook := func(id string) fake.Object {
		return fake.Object{"field": "notification_webhook", "value": []any{id, `{"id":"{{ticket.id}}"}`}}
	}
	t.Run("refused", func(t *testing.T) {
		e := newTestEnv(t)
		var id, triggerID string
		e.test(resource.TestCase{
			Steps: []resource.TestStep{
				{Config: hook(e), Check: captureID("zendesk_webhook.test", &id)},
				{
					// A trigger outside Terraform still calls the webhook.
					PreConfig: func() {
						triggerID = ruleSeedTrigger(e, e.name("caller"), ruleDefaultCategoryID(e), 99, true, callWebhook(id))
					},
					Config:      e.config(""),
					ExpectError: regexp.MustCompile(`(?s)remove it from their\s+actions first.*WebhookInUse`),
				},
				{
					PreConfig: func() { e.Fake.Remove("triggers", triggerID) },
					Config:    e.config(""),
				},
			},
			CheckDestroy: func(*terraform.State) error {
				if _, ok := e.Fake.Object("webhooks", id); ok {
					return fmt.Errorf("webhook %s was not deleted", id)
				}
				return nil
			},
		})
	})
	t.Run("allowed", func(t *testing.T) {
		e := newTestEnv(t)
		e.Fake.Quirks.Rules.WebhookDeleteInUseAllowed = true
		var id string
		e.test(resource.TestCase{
			Steps: []resource.TestStep{
				{Config: hook(e), Check: captureID("zendesk_webhook.test", &id)},
				{
					PreConfig: func() { ruleSeedTrigger(e, e.name("caller"), ruleDefaultCategoryID(e), 99, true, callWebhook(id)) },
					Config:    e.config(""),
					Check: func(*terraform.State) error {
						if _, ok := e.Fake.Object("webhooks", id); ok {
							return fmt.Errorf("webhook %s was not deleted", id)
						}
						return nil
					},
				},
			},
		})
	})
}

func TestAccWebhook_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/webhooks", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  authentication = {
    type         = "bearer_token"
    add_position = "header"
    token        = "once"
  }
}`, name),
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_webhook.test", &id),
				ruleCheckCreds(e, &id, "bearer_token", map[string]string{"token": "once"}),
				func(*terraform.State) error {
					if n := len(e.Fake.Objects("webhooks")); n != 1 {
						return fmt.Errorf("%d webhooks, want 1", n)
					}
					if n := e.Fake.CallCount("POST /api/v2/webhooks"); n != 1 {
						return fmt.Errorf("%d creates sent, want 1", n)
					}
					return nil
				},
			),
		}},
	})
}

func TestAccWebhook_limitAndImportErrors(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Rules.WebhookLimit = 2
	ruleSeedWebhook(e, "Twin")
	ruleSeedWebhook(e, "twin")
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_webhook" "test" {
  name           = %q
  endpoint       = "https://hooks.example.com/zendesk"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
}`, e.name("third")),
				ExpectError: regexp.MustCompile(`(?s)webhook limit.*WebhookLimitExceeded`),
			},
			{
				// Exact case wins; a name matching several objects fails.
				Config: e.config(`
import {
  to = zendesk_webhook.twin
  id = "TWIN"
}

resource "zendesk_webhook" "twin" {
  name           = "Twin"
  endpoint       = "https://hooks.example.com/Twin"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
}`),
				ExpectError: regexp.MustCompile(`2 objects of type zendesk_webhook are named "TWIN"`),
			},
			{
				Config: e.config(`
import {
  to = zendesk_webhook.missing
  id = "nothing-here"
}

resource "zendesk_webhook" "missing" {
  name           = "nothing-here"
  endpoint       = "https://hooks.example.com/none"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
}`),
				ExpectError: regexp.MustCompile(`no zendesk_webhook has the ID or name "nothing-here"`),
			},
		},
	})
}
