// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestTicketFormsInOrder(t *testing.T) {
	srv, c := fieldClient(t)
	srv.MaxPageSize = 1
	ctx := context.Background()
	a := srv.Seed("ticket_forms", fake.Object{"name": "a", "position": 5, "ticket_field_ids": []any{}})
	b := srv.Seed("ticket_forms", fake.Object{"name": "b", "position": 3, "ticket_field_ids": []any{}})

	names := func() []string {
		t.Helper()
		forms, err := zendesk.ListTicketFormsInOrder(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(forms))
		for i, f := range forms {
			out[i] = f.Name
		}
		return out
	}
	if got := names(); len(got) != 3 || got[0] != "Default Ticket Form" || got[1] != "b" || got[2] != "a" {
		t.Errorf("forms by position: %v", got)
	}
	if n := srv.CallCount("GET /api/v2/ticket_forms"); n != 3 {
		t.Errorf("%d list calls, want one per offset page", n)
	}

	var def int64
	for _, f := range srv.Objects("ticket_forms") {
		if f["default"] == true {
			n, _ := fake.Int(f["id"])
			def = n
		}
	}
	ida, _ := fake.Int(a)
	idb, _ := fake.Int(b)
	if err := zendesk.ReorderTicketForms(ctx, c, []int64{ida, idb, def}); err != nil {
		t.Fatal(err)
	}
	// The reorder drops the list snapshot.
	if got := names(); got[0] != "a" || got[1] != "b" || got[2] != "Default Ticket Form" {
		t.Errorf("forms after the reorder: %v", got)
	}
}
