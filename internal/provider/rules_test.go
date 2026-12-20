// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// Shared helpers for the rules tests: webhooks, trigger categories,
// triggers and trigger order.

// ruleSeedTicketField adds a custom ticket field to the fake, for triggers
// to reference, and returns its ID.
func ruleSeedTicketField(e *testEnv, title string) string {
	return e.Fake.Seed("ticket_fields", fake.Object{
		"type": "tagger", "title": title, "raw_title": title, "active": true, "removable": true, "position": 9999,
	})
}

// ruleSeedWebhook adds a webhook called by triggers and returns its ID.
func ruleSeedWebhook(e *testEnv, name string) string {
	return e.Fake.Seed("webhooks", fake.Object{
		"id":   fmt.Sprintf("01JSEED%019d", len(e.Fake.Objects("webhooks"))+1),
		"name": name, "endpoint": "https://hooks.example.com/" + name,
		"http_method": "POST", "request_format": "json", "status": "active", "description": "",
		"subscriptions": []any{"conditional_ticket_events"},
	})
}

// ruleSeedTrigger adds a trigger to the fake, out of band, and returns its
// ID.
func ruleSeedTrigger(e *testEnv, title, categoryID string, position int64, active bool, actions ...any) string {
	if len(actions) == 0 {
		actions = []any{fake.Object{"field": "current_tags", "value": "seeded"}}
	}
	return e.Fake.Seed("triggers", fake.Object{
		"title": title, "raw_title": title, "description": "", "active": active, "default": false,
		"position": position, "category_id": categoryID,
		"conditions": fake.Object{"all": []any{}, "any": []any{}}, "actions": actions,
	})
}

// ruleDefaultCategoryID returns the account's default trigger category.
func ruleDefaultCategoryID(e *testEnv) string {
	for _, c := range e.Fake.Objects("trigger_categories") {
		if c["name"] == fake.DefaultTriggerCategoryName {
			return fake.IDString(c["id"])
		}
	}
	e.t.Fatal("the fake has no default trigger category")
	return ""
}

// ruleFakeOrder returns a category's trigger IDs in firing order, as the
// fake holds them.
func ruleFakeOrder(e *testEnv, categoryID string) []string {
	type entry struct {
		id, pos int64
	}
	var items []entry
	for _, t := range e.Fake.Objects("triggers") {
		if fake.IDString(t["category_id"]) != categoryID {
			continue
		}
		id, _ := fake.Int(t["id"])
		pos, _ := fake.Int(t["position"])
		items = append(items, entry{id, pos})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].pos != items[j].pos {
			return items[i].pos < items[j].pos
		}
		return items[i].id < items[j].id
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = fake.IDString(it.id)
	}
	return out
}

// ruleCheckOrder checks a category's firing order in the fake. IDs are
// resolved when the check runs, so they may be captured by earlier checks.
func ruleCheckOrder(e *testEnv, categoryID *string, want ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		ids := make([]string, len(want))
		for i, p := range want {
			ids[i] = *p
		}
		if got := ruleFakeOrder(e, *categoryID); strings.Join(got, ",") != strings.Join(ids, ",") {
			return fmt.Errorf("category %s order is %v, want %v", *categoryID, got, ids)
		}
		return nil
	}
}

// ruleLastBody decodes the body of the last call to route.
func ruleLastBody(e *testEnv, route string) (map[string]any, error) {
	calls := e.Fake.Calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Route != route {
			continue
		}
		var body map[string]any
		if err := json.Unmarshal(calls[i].Body, &body); err != nil {
			return nil, fmt.Errorf("decoding the %s body: %w", route, err)
		}
		return body, nil
	}
	return nil, fmt.Errorf("no call to %s", route)
}

// ruleDo sends a request to the fake as the admin would from the UI, and
// returns the status.
func ruleDo(e *testEnv, method, path string, body any) int {
	var rd io.Reader
	if body != nil {
		rd = strings.NewReader(ruleJSON(body))
	}
	req, err := http.NewRequest(method, e.Fake.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+fake.AdminToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// ruleJSON formats a value for comparisons.
func ruleJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
