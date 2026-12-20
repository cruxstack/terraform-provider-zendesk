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

func TestMacroRestrictionUnmarshal(t *testing.T) {
	cases := []struct {
		in     string
		groups []string
		user   string
	}{
		{`null`, nil, ""},
		{`{}`, nil, ""},
		{`{"type":"Group","id":1,"ids":[1,2]}`, []string{"1", "2"}, ""},
		{`{"type":"Group","ids":["3","4"]}`, []string{"3", "4"}, ""},
		{`{"type":"Group","id":5}`, []string{"5"}, ""},
		{`{"type":"group","id":"6","ids":[]}`, []string{"6"}, ""},
		{`{"type":"User","id":"12345"}`, nil, "12345"},
		{`{"type":"User","id":7}`, nil, "7"},
	}
	for _, c := range cases {
		var m Macro
		if err := json.Unmarshal([]byte(`{"id":1,"restriction":`+c.in+`}`), &m); err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got := m.Restriction.GroupIDs(); strings.Join(got, ",") != strings.Join(c.groups, ",") {
			t.Errorf("%s: groups %v, want %v", c.in, got, c.groups)
		}
		if got := m.Restriction.UserID(); got != c.user {
			t.Errorf("%s: user %q, want %q", c.in, got, c.user)
		}
	}
	var m Macro
	if err := json.Unmarshal([]byte(`{"id":1,"description":null,"title":"t"}`), &m); err != nil || m.Description != "" {
		t.Errorf("null description: %q, %v", m.Description, err)
	}
}

func TestMacrosAgainstFake(t *testing.T) {
	c, srv := ruleTestClient(t)
	ctx := context.Background()
	srv.MaxPageSize = 1
	group := ID(fake.DefaultGroupID)

	m, err := Create[Macro](ctx, c, Macros, map[string]any{
		"title":       "Apply tier 1",
		"active":      false,
		"actions":     []any{map[string]any{"field": "comment_mode_is_public", "value": "false"}},
		"restriction": map[string]any{"type": "Group", "id": fake.DefaultGroupID, "ids": []int64{fake.DefaultGroupID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Active || strings.Join(m.Restriction.GroupIDs(), ",") != group {
		t.Errorf("created %+v", m)
	}

	// Every macro, active and inactive, alphabetically, over pages.
	all, err := List[Macro](ctx, c, Macros)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, it := range all {
		titles = append(titles, it.Title)
	}
	if got := strings.Join(titles, "|"); got != "Apply tier 1|Customer not responding|Take it!" {
		t.Errorf("listed %s", got)
	}

	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"no actions", map[string]any{"title": "x", "actions": []any{}}, "Actions: cannot be blank"},
		{"notification", map[string]any{"title": "x", "actions": []any{
			map[string]any{"field": "notification_user", "value": []any{"requester_id", "s", "b"}},
		}}, "not available in macros"},
		{"missing group", map[string]any{"title": "x", "actions": []any{map[string]any{"field": "status", "value": "open"}},
			"restriction": map[string]any{"type": "Group", "ids": []any{1}}}, "group 1 doesn't exist"},
		{"missing user", map[string]any{"title": "x", "actions": []any{map[string]any{"field": "status", "value": "open"}},
			"restriction": map[string]any{"type": "User", "id": 1}}, "user 1 doesn't exist"},
		{"bad type", map[string]any{"title": "x", "actions": []any{map[string]any{"field": "status", "value": "open"}},
			"restriction": map[string]any{"type": "Team", "id": 1}}, "type must be Group or User"},
	}
	for _, tc := range cases {
		_, err := Create[Macro](ctx, c, Macros, tc.body)
		if KindOf(err) != KindInvalid || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want a 422 with %q", tc.name, err, tc.want)
		}
	}

	// null removes the restriction; quirks change how it reads back.
	srv.Quirks.Rules.MacroRestrictionEmptyObject = true
	srv.Quirks.Rules.MacroEmptyDescriptionNull = true
	m, err = Update[Macro](ctx, c, Macros, ID(m.ID), map[string]any{"restriction": nil, "description": ""})
	if err != nil {
		t.Fatal(err)
	}
	if m.Restriction == nil || m.Restriction.Type != "" || m.Description != "" {
		t.Errorf("updated restriction %+v, description %q", m.Restriction, m.Description)
	}
	if o, _ := srv.Object("macros", ID(m.ID)); o["description"] != nil {
		t.Errorf("description stored as %#v, want null", o["description"])
	}
}
