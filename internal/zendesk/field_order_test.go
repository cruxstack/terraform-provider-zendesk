// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestFieldPositionsAndReorder(t *testing.T) {
	srv, c := contentClient(t)
	ctx := context.Background()
	a := srv.Seed("user_fields", fake.Object{"key": "a", "type": "text", "title": "a", "position": 5})
	b := srv.Seed("user_fields", fake.Object{"key": "b", "type": "text", "title": "b", "position": 2})
	cc := srv.Seed("user_fields", fake.Object{"key": "c", "type": "text", "title": "c", "position": 5})
	ids := func() string {
		t.Helper()
		fs, err := zendesk.ListFieldPositions(ctx, c, zendesk.UserFieldReorder)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, f := range fs {
			out += zendesk.ID(f.ID) + " "
		}
		return out
	}
	if got, want := ids(), b+" "+a+" "+cc+" "; got != want {
		t.Errorf("by position then ID: %q, want %q", got, want)
	}
	ida, _ := fake.Int(a)
	idb, _ := fake.Int(b)
	idc, _ := fake.Int(cc)
	if err := zendesk.ReorderFields(ctx, c, zendesk.UserFieldReorder, []int64{idc, ida, idb}); err != nil {
		t.Fatal(err)
	}
	if got, want := ids(), cc+" "+a+" "+b+" "; got != want {
		t.Errorf("after the reorder: %q, want %q", got, want)
	}
	if err := zendesk.ReorderFields(ctx, c, zendesk.TicketFieldReorder, []int64{999}); zendesk.KindOf(err) != zendesk.KindInvalid {
		t.Errorf("reordering an unknown field: %v", err)
	}
}
