// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// fieldClient returns a fake account and a client for it.
func fieldClient(t *testing.T) (*fake.Server, *zendesk.Client) {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	c, err := zendesk.New(zendesk.Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken},
		zendesk.WithBaseURL(srv.URL),
		zendesk.WithBackoff(zendesk.Backoff{Base: time.Millisecond, ServerMax: 10 * time.Millisecond, RateLimitMax: 10 * time.Millisecond}),
		zendesk.WithLimiter(zendesk.NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func TestTicketFieldIsRemovable(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		f    zendesk.TicketField
		want bool
	}{
		{zendesk.TicketField{Type: "text"}, true},
		{zendesk.TicketField{Type: "multi_lookup"}, true},
		{zendesk.TicketField{Type: "subject"}, false},
		{zendesk.TicketField{Type: "subject", Removable: &yes}, true},
		{zendesk.TicketField{Type: "tagger", Removable: &no}, false},
	}
	for _, c := range cases {
		if got := c.f.IsRemovable(); got != c.want {
			t.Errorf("%s (removable %v): got %v, want %v", c.f.Type, c.f.Removable, got, c.want)
		}
	}
}

func TestTicketFieldsList(t *testing.T) {
	srv, c := fieldClient(t)
	srv.MaxPageSize = 3
	ctx := context.Background()
	fields, err := zendesk.List[zendesk.TicketField](ctx, c, zendesk.TicketFields)
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != len(srv.Objects("ticket_fields")) {
		t.Fatalf("listed %d fields, want %d", len(fields), len(srv.Objects("ticket_fields")))
	}
	if !sort.SliceIsSorted(fields, func(i, j int) bool { return fields[i].ID < fields[j].ID }) {
		t.Error("cursor pagination lists fields by ID")
	}
	types := map[string]bool{}
	for _, f := range fields {
		if f.IsRemovable() {
			t.Errorf("system field %s (%s) is removable", f.Title, f.Type)
		}
		types[f.Type] = true
	}
	for _, typ := range []string{"subject", "description", "status", "tickettype", "priority", "group", "assignee"} {
		if !types[typ] {
			t.Errorf("no system field of type %s", typ)
		}
	}
	if n := srv.CallCount("GET /api/v2/ticket_fields"); n < 3 {
		t.Errorf("%d list calls, want one per page", n)
	}
}
