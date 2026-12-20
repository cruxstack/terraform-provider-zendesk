// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

func TestDynamicContentVariants(t *testing.T) {
	srv, c := contentClient(t)
	ctx := context.Background()
	item, err := zendesk.Create[zendesk.DynamicContentItem](ctx, c, zendesk.DynamicContentItems, map[string]any{
		"name": "Snowboard Problem", "default_locale_id": 1,
		"variants": []map[string]any{{"locale_id": 1, "content": "Hi", "default": true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.Placeholder != "{{dc.snowboard_problem}}" || len(item.Variants) != 1 || !item.Variants[0].Default {
		t.Errorf("created item: %+v", item)
	}
	id := zendesk.ID(item.ID)
	if items, err := zendesk.List[zendesk.DynamicContentItem](ctx, c, zendesk.DynamicContentItems); err != nil || len(items) != 1 {
		t.Fatalf("items: %v, %v", items, err)
	}
	v, err := zendesk.CreateDynamicContentVariant(ctx, c, id, map[string]any{"locale_id": 8, "content": "Hallo", "default": false})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zendesk.CreateDynamicContentVariant(ctx, c, id, map[string]any{"locale_id": 8, "content": "Again"}); zendesk.KindOf(err) != zendesk.KindInvalid {
		t.Errorf("a second variant for a locale: %v", err)
	}
	if err := zendesk.UpdateDynamicContentVariant(ctx, c, id, zendesk.ID(v.ID), map[string]any{"default": true}); err != nil {
		t.Fatal(err)
	}
	// Variant writes drop the item snapshot.
	items, err := zendesk.List[zendesk.DynamicContentItem](ctx, c, zendesk.DynamicContentItems)
	if err != nil || len(items[0].Variants) != 2 || items[0].DefaultLocaleID != 8 {
		t.Fatalf("item after variant writes: %+v, %v", items, err)
	}
	old := items[0].Variants[0]
	if err := zendesk.UpdateDynamicContentVariant(ctx, c, id, zendesk.ID(v.ID), map[string]any{"active": false}); zendesk.KindOf(err) != zendesk.KindInvalid {
		t.Errorf("deactivating the default variant: %v", err)
	}
	if err := zendesk.DeleteDynamicContentVariant(ctx, c, id, zendesk.ID(old.ID)); err != nil {
		t.Fatal(err)
	}
	if err := zendesk.DeleteDynamicContentVariant(ctx, c, id, zendesk.ID(old.ID)); err != nil {
		t.Errorf("deleting a deleted variant: %v", err)
	}
	srv.Quirks.Content.DynamicContentScope = true
	if _, err := zendesk.Read[zendesk.DynamicContentItem](ctx, c, zendesk.DynamicContentItems, id); zendesk.StatusOf(err) != 403 {
		t.Errorf("reading without dynamic_content:read: %v", err)
	}
}
