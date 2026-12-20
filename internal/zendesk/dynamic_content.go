// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// DynamicContentItems are dynamic content items. The list endpoint supports
// cursor pagination and includes each item's variants.
var DynamicContentItems = Collection{
	Kind:     "dynamic_content_items",
	ListPath: "/api/v2/dynamic_content/items",
	ListKey:  "items",
	ItemKey:  "item",
	ItemPath: func(id string) string { return "/api/v2/dynamic_content/items/" + url.PathEscape(id) },
	Cursor:   true,
}

// DynamicContentItem is a dynamic content item and its variants.
type DynamicContentItem struct {
	ID              int64                   `json:"id"`
	Name            string                  `json:"name"`
	DefaultLocaleID int64                   `json:"default_locale_id"`
	Placeholder     string                  `json:"placeholder"`
	Outdated        bool                    `json:"outdated"`
	Variants        []DynamicContentVariant `json:"variants"`
	CreatedAt       string                  `json:"created_at"`
	UpdatedAt       string                  `json:"updated_at"`
}

// DynamicContentVariant is the content of an item for one locale.
type DynamicContentVariant struct {
	ID        int64  `json:"id"`
	LocaleID  int64  `json:"locale_id"`
	Content   string `json:"content"`
	Active    bool   `json:"active"`
	Default   bool   `json:"default"`
	Outdated  bool   `json:"outdated"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func variantsPath(itemID string) string {
	return DynamicContentItems.ItemPath(itemID) + "/variants"
}

// CreateDynamicContentVariant adds a variant to an item. Variant writes
// drop the items' list snapshot, which includes variants.
func CreateDynamicContentVariant(ctx context.Context, c *Client, itemID string, body map[string]any) (*DynamicContentVariant, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Write(ctx, DynamicContentItems.Kind, http.MethodPost, variantsPath(itemID), map[string]any{"variant": body}, &wrapper); err != nil {
		return nil, err
	}
	return unwrap[DynamicContentVariant](wrapper, "variant")
}

// UpdateDynamicContentVariant changes a variant. Only the keys in body
// change.
func UpdateDynamicContentVariant(ctx context.Context, c *Client, itemID, variantID string, body map[string]any) error {
	return c.Write(ctx, DynamicContentItems.Kind, http.MethodPut, variantsPath(itemID)+"/"+url.PathEscape(variantID), map[string]any{"variant": body}, nil)
}

// DeleteDynamicContentVariant deletes a variant. A 404 counts as success.
func DeleteDynamicContentVariant(ctx context.Context, c *Client, itemID, variantID string) error {
	err := c.Write(ctx, DynamicContentItems.Kind, http.MethodDelete, variantsPath(itemID)+"/"+url.PathEscape(variantID), nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}
