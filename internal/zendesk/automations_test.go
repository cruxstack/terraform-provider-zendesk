// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAutomationUnmarshal(t *testing.T) {
	// The docs' list example.
	raw := `{"actions":[{"field":"status","value":"open"}],"active":false,
		"conditions":{"all":[{"field":"status","operator":"less_than","value":"solved"}],"any":[]},
		"id":26,"position":9,"raw_title":"{{dc.assign_priority_tag}}","title":"Assign priority tag"}`
	var a Automation
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	if a.ID != 26 || a.Active || a.Position != 9 || len(a.Conditions.All) != 1 || len(a.Actions) != 1 {
		t.Errorf("decoded %+v", a)
	}
	if a.DisplayTitle() != "{{dc.assign_priority_tag}}" {
		t.Errorf("DisplayTitle = %q", a.DisplayTitle())
	}
	if (Automation{Title: "Plain"}).DisplayTitle() != "Plain" {
		t.Error("DisplayTitle ignores title without raw_title")
	}
}

func ruleAutomationBody(title string, all []map[string]any, actions []map[string]any) map[string]any {
	return map[string]any{
		"title":      title,
		"conditions": map[string]any{"all": all, "any": []any{}},
		"actions":    actions,
	}
}

func TestAutomationsAgainstFake(t *testing.T) {
	c, srv := ruleTestClient(t)
	ctx := context.Background()
	srv.MaxPageSize = 2

	pending := []map[string]any{
		{"field": "status", "operator": "is", "value": "pending"},
		{"field": "PENDING", "operator": "greater_than", "value": "48"},
	}
	tagged := []map[string]any{{"field": "current_tags", "value": "chased"}}
	notChased := append([]map[string]any{{"field": "current_tags", "operator": "not_includes", "value": "chased"}}, pending...)

	a, err := Create[Automation](ctx, c, Automations, ruleAutomationBody("chase", notChased, tagged))
	if err != nil {
		t.Fatal(err)
	}
	if !a.Active || a.Default || len(a.Conditions.All) != 3 {
		t.Errorf("created %+v", a)
	}

	// Seeded defaults, active and inactive, plus the new one, over pages.
	all, err := List[Automation](ctx, c, Automations)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 || all[3].ID != a.ID {
		t.Fatalf("listed %d automations, last %d", len(all), all[len(all)-1].ID)
	}
	if n := srv.CallCount("GET /api/v2/automations"); n != 2 {
		t.Errorf("%d list calls, want 2 pages", n)
	}

	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"no time condition", ruleAutomationBody("x", pending[:1], tagged), fake.RuleAutomationNoTimeCondition},
		{"no ticket condition", ruleAutomationBody("x", pending[1:], []map[string]any{{"field": "priority", "value": "high"}}),
			fake.RuleAutomationNoPropertyCondition},
		{"not nullified", ruleAutomationBody("x", pending, []map[string]any{{"field": "priority", "value": "high"}}),
			fake.RuleAutomationNotNullified},
		{"identical", ruleAutomationBody("twin", notChased, tagged), fake.RuleAutomationIdentical},
		{"time condition in any", map[string]any{
			"title":      "x",
			"conditions": map[string]any{"all": notChased, "any": pending[1:]},
			"actions":    tagged,
		}, "can only be used in all"},
		{"no actions", ruleAutomationBody("x", notChased, nil), "Actions: cannot be blank"},
	}
	for _, tc := range cases {
		_, err := Create[Automation](ctx, c, Automations, tc.body)
		if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want a 422 with %q", tc.name, err, tc.want)
		}
	}

	// An inactive twin is allowed; top-level all and any are read too.
	twin, err := Create[Automation](ctx, c, Automations, map[string]any{
		"title": "twin", "active": false, "all": notChased, "any": []any{}, "actions": tagged,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(twin.Conditions.All) != 3 {
		t.Errorf("top-level all gave %d conditions", len(twin.Conditions.All))
	}

	// An update that sends only actions clears the conditions.
	_, err = Update[Automation](ctx, c, Automations, ID(a.ID), map[string]any{"actions": tagged})
	if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), fake.RuleAutomationNoTimeCondition) {
		t.Errorf("actions-only update: got %v", err)
	}

	for _, d := range all[:3] {
		err := Delete(ctx, c, Automations, ID(d.ID))
		if locked := d.Title == fake.CloseTicketAutomationTitle; locked != (KindOf(err) == KindForbidden) {
			t.Errorf("deleting %q: %v", d.Title, err)
		}
	}
}

func TestAutomationNumericValues(t *testing.T) {
	c, srv := ruleTestClient(t)
	srv.Quirks.Rules.AutomationNumericValues = true
	a, err := Create[Automation](context.Background(), c, Automations, ruleAutomationBody("hours", []map[string]any{
		{"field": "status", "operator": "is", "value": "pending"},
		{"field": "PENDING", "operator": "is", "value": "24"},
	}, []map[string]any{{"field": "group_id", "value": ID(fake.DefaultGroupID)}}))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(a.Conditions.All[1].Value); got != "24" {
		t.Errorf("hours stored as %s, want a number", got)
	}
	if got := string(a.Actions[0].Value); got != ID(fake.DefaultGroupID) {
		t.Errorf("group_id stored as %s, want a number", got)
	}
}
