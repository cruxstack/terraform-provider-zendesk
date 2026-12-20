// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// ruleTestClient returns a client for a new fake account.
func ruleTestClient(t *testing.T) (*Client, *fake.Server) {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	c, err := New(Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken},
		WithBaseURL(srv.URL),
		WithBackoff(Backoff{Base: time.Millisecond, ServerMax: 10 * time.Millisecond, RateLimitMax: 10 * time.Millisecond}),
		WithLimiter(NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	return c, srv
}

func TestTriggerUnmarshal(t *testing.T) {
	cases := []struct {
		in       string
		category string
		has      bool
	}{
		{`{"id":1,"category_id":"10026"}`, "10026", true},
		{`{"id":1,"category_id":10026}`, "10026", true},
		{`{"id":1,"category_id":null}`, "", true},
		{`{"id":1}`, "", false},
	}
	for _, c := range cases {
		var tr Trigger
		if err := json.Unmarshal([]byte(c.in), &tr); err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if tr.ID != 1 || tr.CategoryID != c.category || tr.HasCategoryID != c.has {
			t.Errorf("%s: got ID %d, category %q, has %t", c.in, tr.ID, tr.CategoryID, tr.HasCategoryID)
		}
	}
	tr := Trigger{Title: "Assign priority tag", RawTitle: "{{dc.assign_priority_tag}}"}
	if tr.DisplayTitle() != "{{dc.assign_priority_tag}}" {
		t.Errorf("DisplayTitle = %q", tr.DisplayTitle())
	}
	if (Trigger{Title: "Plain"}).DisplayTitle() != "Plain" {
		t.Error("DisplayTitle ignores title without raw_title")
	}
}

func TestListTriggersInCategoryPages(t *testing.T) {
	c, srv := ruleTestClient(t)
	srv.MaxPageSize = 2
	cat := srv.Seed("trigger_categories", fake.Object{"id": "5001", "name": "paged", "position": int64(3)})
	for i := 0; i < 5; i++ {
		srv.Seed("triggers", fake.Object{"title": "t", "active": i%2 == 0, "position": int64(i + 1), "category_id": cat,
			"conditions": fake.Object{"all": []any{}, "any": []any{}}, "actions": []any{}})
	}
	ts, err := ListTriggersInCategory(context.Background(), c, cat)
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 5 {
		t.Fatalf("listed %d triggers, want 5 (active and inactive)", len(ts))
	}
	for _, tr := range ts {
		if tr.CategoryID != cat {
			t.Errorf("trigger %d has category %q", tr.ID, tr.CategoryID)
		}
	}
	if n := srv.CallCount("GET /api/v2/triggers"); n != 3 {
		t.Errorf("%d list calls, want 3", n)
	}
}

func TestUpdateManyTriggersLimit(t *testing.T) {
	c, srv := ruleTestClient(t)
	items := make([]map[string]any, MaxTriggersPerUpdateMany+1)
	err := UpdateManyTriggers(context.Background(), c, items)
	if err == nil || !strings.Contains(err.Error(), "at most 100") {
		t.Fatalf("err = %v", err)
	}
	if n := srv.CallCount("PUT /api/v2/triggers/update_many"); n != 0 {
		t.Errorf("%d calls sent", n)
	}
}
