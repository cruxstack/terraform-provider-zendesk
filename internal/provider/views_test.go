// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// Shared helpers for the views tests: views, view order, SLA policies and
// SLA policy order.

// viewSeedTicketField adds a custom ticket field to the fake, for views and
// SLA policies to reference, and returns its ID.
func viewSeedTicketField(e *testEnv, title string) string {
	return e.Fake.Seed("ticket_fields", fake.Object{
		"type": "tagger", "title": title, "raw_title": title, "active": true, "removable": true, "position": 9999,
	})
}

// viewSeedView adds a view to the fake, out of band, and returns its ID.
func viewSeedView(e *testEnv, title string, position int64, restriction any) string {
	return e.Fake.Seed("views", fake.Object{
		"title": title, "raw_title": title, "description": "", "active": true, "default": false,
		"position": position, "restriction": restriction,
		"conditions": fake.Object{"all": []any{fake.Object{"field": "status", "operator": "is", "value": "open"}}, "any": []any{}},
		"execution": fake.Object{"columns": []any{"status"}, "group_by": nil, "group_order": nil, "sort_by": "created",
			"sort_order": "desc"},
	})
}

// viewSeedSLAPolicy adds an SLA policy to the fake and returns its ID.
func viewSeedSLAPolicy(e *testEnv, title string, position int64) string {
	return e.Fake.Seed("sla_policies", fake.Object{
		"title": title, "description": "", "position": position,
		"filter":         fake.Object{"all": []any{}, "any": []any{}},
		"policy_metrics": []any{},
	})
}

// viewFakeOrder returns the IDs of kind in the fake by position, then ID,
// skipping personal views.
func viewFakeOrder(e *testEnv, kind string) []string {
	type entry struct{ id, pos int64 }
	var items []entry
	for _, o := range e.Fake.Objects(kind) {
		if r, ok := o["restriction"].(map[string]any); ok && r["type"] == "User" {
			continue
		}
		id, _ := fake.Int(o["id"])
		pos, _ := fake.Int(o["position"])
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

// viewCheckFirst checks that the fake orders kind with want first. IDs
// are resolved when the check runs.
func viewCheckFirst(e *testEnv, kind string, want ...*string) func(*terraform.State) error {
	return func(*terraform.State) error {
		ids := make([]string, len(want))
		for i, p := range want {
			ids[i] = *p
		}
		got := viewFakeOrder(e, kind)
		if !viewHasPrefix(got, ids) {
			return fmt.Errorf("%s order is %v, want %v first", kind, got, ids)
		}
		return nil
	}
}

// viewLastBody decodes the body of the last call to route.
func viewLastBody(e *testEnv, route string) (map[string]any, error) {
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

// viewJSON formats a value for comparisons.
func viewJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// viewFakeJSON checks a value of a faked object at a dotted path.
func viewFakeJSON(e *testEnv, kind string, id *string, key, want string) func(*terraform.State) error {
	return e.checkFake(kind, id, func(o fake.Object) error {
		var v any = o
		for _, k := range strings.Split(key, ".") {
			m, _ := v.(map[string]any)
			v = m[k]
		}
		if got := viewJSON(v); got != want {
			return fmt.Errorf("%s %s: %s is %s, want %s", kind, *id, key, got, want)
		}
		return nil
	})
}
