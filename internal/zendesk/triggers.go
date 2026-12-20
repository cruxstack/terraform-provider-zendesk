// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Triggers are ticket triggers. Writes to triggers and to their order share
// this Kind, so they are serialized.
var Triggers = Collection{
	Kind:     "triggers",
	ListPath: "/api/v2/triggers",
	ListKey:  "triggers",
	ItemKey:  "trigger",
	ItemPath: func(id string) string { return "/api/v2/triggers/" + url.PathEscape(id) },
	Cursor:   true,
}

// Trigger is a ticket trigger.
type Trigger struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	RawTitle    string `json:"raw_title"`
	Description string `json:"description"`
	Active      bool   `json:"active"`
	Position    int64  `json:"position"`
	Default     bool   `json:"default"`
	// CategoryID is "" when the trigger has no category.
	CategoryID string `json:"-"`
	// HasCategoryID reports whether the response included category_id at
	// all, so a list response that leaves it out can be told apart from a
	// trigger without a category.
	HasCategoryID bool           `json:"-"`
	Conditions    RuleConditions `json:"conditions"`
	Actions       []RuleAction   `json:"actions"`
	CreatedAt     string         `json:"created_at"`
	UpdatedAt     string         `json:"updated_at"`
}

// UnmarshalJSON reads category_id as a string or a number and records
// whether it was present.
func (t *Trigger) UnmarshalJSON(b []byte) error {
	type plain Trigger
	var p struct {
		plain
		CategoryID json.RawMessage `json:"category_id"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*t = Trigger(p.plain)
	t.CategoryID = ruleString(p.CategoryID)
	t.HasCategoryID = len(p.CategoryID) > 0
	return nil
}

// DisplayTitle is the title as configured: raw_title keeps dynamic content
// placeholders that title renders.
func (t Trigger) DisplayTitle() string {
	if t.RawTitle != "" {
		return t.RawTitle
	}
	return t.Title
}

// RuleConditions are the all (AND) and any (OR) condition lists of a
// business rule.
type RuleConditions struct {
	All []RuleCondition `json:"all"`
	Any []RuleCondition `json:"any"`
}

// RuleCondition is one condition. Operator and value are kept raw because
// Zendesk returns strings, numbers, booleans, arrays or nothing.
type RuleCondition struct {
	Field    string          `json:"field"`
	Operator json.RawMessage `json:"operator"`
	Value    json.RawMessage `json:"value"`
}

// RuleAction is one action. Value is kept raw for the same reason.
type RuleAction struct {
	Field string          `json:"field"`
	Value json.RawMessage `json:"value"`
}

// ListTriggersInCategory lists every trigger, active or not, in a category.
func ListTriggersInCategory(ctx context.Context, c *Client, categoryID string) ([]Trigger, error) {
	raws, err := c.ListAll(ctx, Triggers.ListPath, url.Values{"category_id": {categoryID}}, Triggers.ListKey, Triggers.Cursor)
	if err != nil {
		return nil, err
	}
	out := make([]Trigger, 0, len(raws))
	for _, raw := range raws {
		var t Trigger
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil, fmt.Errorf("decoding triggers: %w", err)
		}
		out = append(out, t)
	}
	return out, nil
}

// MaxTriggersPerUpdateMany is the most triggers one update_many request
// accepts.
const MaxTriggersPerUpdateMany = 100

// UpdateManyTriggers sets the position, active status or category of up to
// MaxTriggersPerUpdateMany triggers. Zendesk ignores other properties.
func UpdateManyTriggers(ctx context.Context, c *Client, items []map[string]any) error {
	if len(items) > MaxTriggersPerUpdateMany {
		return fmt.Errorf("update_many accepts at most %d triggers, got %d", MaxTriggersPerUpdateMany, len(items))
	}
	return c.Write(ctx, Triggers.Kind, http.MethodPut, Triggers.ListPath+"/update_many", map[string]any{"triggers": items}, nil)
}
