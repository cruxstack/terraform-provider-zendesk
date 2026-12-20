// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"testing"
)

// A webhook PUT returns 204, so Update gives nil and the webhook is read.
func TestWebhookUpdateNoContent(t *testing.T) {
	c, srv := ruleTestClient(t)
	ctx := context.Background()
	body := map[string]any{
		"name": "hook", "endpoint": "https://hooks.example.com/z", "http_method": "POST", "request_format": "json",
		"status": "active", "subscriptions": []string{"conditional_ticket_events"},
		"authentication": map[string]any{"type": "basic_auth", "add_position": "header",
			"data": map[string]any{"username": "u", "password": "p"}},
	}
	w, err := Create[Webhook](ctx, c, Webhooks, body)
	if err != nil {
		t.Fatal(err)
	}
	if routeOf("GET", Webhooks.ItemPath(w.ID)) != "GET /api/v2/webhooks/{id}" {
		t.Errorf("webhook ID %s isn't recognised as an ID in routes", w.ID)
	}
	body["status"] = "inactive"
	delete(body["authentication"].(map[string]any), "data")
	updated, err := Update[Webhook](ctx, c, Webhooks, w.ID, body)
	if err != nil || updated != nil {
		t.Fatalf("Update = %v, %v; want nil, nil", updated, err)
	}
	got, err := Find[Webhook](ctx, c, Webhooks, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "inactive" || got.Authentication == nil || got.Authentication.Type != "basic_auth" {
		t.Errorf("read back %+v", got)
	}
	creds, _ := srv.WebhookCredentials(w.ID)
	if b, _ := json.Marshal(creds); string(b) != `{"data":{"password":"p","username":"u"},"type":"basic_auth"}` {
		t.Errorf("credentials %v were not kept", creds)
	}
	if _, err := Read[Webhook](ctx, c, Webhooks, "01JMISSING0000000000000000"); !IsNotFound(err) {
		t.Errorf("missing webhook: err = %v", err)
	}
}
