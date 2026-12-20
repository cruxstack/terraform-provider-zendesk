// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// TriggerCategories group ticket triggers. Their IDs are strings.
var TriggerCategories = Collection{
	Kind:     "trigger_categories",
	ListPath: "/api/v2/trigger_categories",
	ListKey:  "trigger_categories",
	ItemKey:  "trigger_category",
	ItemPath: func(id string) string { return "/api/v2/trigger_categories/" + url.PathEscape(id) },
	Cursor:   true,
}

// TriggerCategory is a ticket trigger category.
type TriggerCategory struct {
	ID        string `json:"-"`
	Name      string `json:"name"`
	Position  int64  `json:"position"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// UnmarshalJSON accepts the ID as a string or a number.
func (t *TriggerCategory) UnmarshalJSON(b []byte) error {
	type plain TriggerCategory
	var p struct {
		plain
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = TriggerCategory(p.plain)
	t.ID = ruleString(p.ID)
	return nil
}

// PatchTriggerCategory updates a category. Zendesk documents PATCH, not
// PUT, for categories.
func PatchTriggerCategory(ctx context.Context, c *Client, id string, body map[string]any) (*TriggerCategory, error) {
	var wrapper map[string]json.RawMessage
	err := c.Write(ctx, TriggerCategories.Kind, http.MethodPatch, TriggerCategories.ItemPath(id),
		map[string]any{TriggerCategories.ItemKey: body}, &wrapper)
	if err != nil {
		return nil, err
	}
	if len(wrapper) == 0 {
		return Read[TriggerCategory](ctx, c, TriggerCategories, id)
	}
	return unwrap[TriggerCategory](wrapper, TriggerCategories.ItemKey)
}

// ruleString returns a JSON string, or the literal text of a number or
// boolean. null and missing values give "".
func ruleString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	var v string
	if json.Unmarshal(raw, &v) == nil {
		return v
	}
	return s
}
