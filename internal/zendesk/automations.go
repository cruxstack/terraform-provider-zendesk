// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// Automations are time-based business rules, checked every hour.
var Automations = Collection{
	Kind:     "automations",
	ListPath: "/api/v2/automations",
	ListKey:  "automations",
	ItemKey:  "automation",
	ItemPath: func(id string) string { return "/api/v2/automations/" + url.PathEscape(id) },
	Cursor:   true,
}

// Automation is a time-based business rule.
type Automation struct {
	ID         int64          `json:"id"`
	Title      string         `json:"title"`
	RawTitle   string         `json:"raw_title"`
	Active     bool           `json:"active"`
	Position   int64          `json:"position"`
	Default    bool           `json:"default"`
	Conditions RuleConditions `json:"conditions"`
	Actions    []RuleAction   `json:"actions"`
	CreatedAt  string         `json:"created_at"`
	UpdatedAt  string         `json:"updated_at"`
}

// DisplayTitle is the title as configured: raw_title keeps dynamic content
// placeholders that title renders.
func (a Automation) DisplayTitle() string {
	if a.RawTitle != "" {
		return a.RawTitle
	}
	return a.Title
}
