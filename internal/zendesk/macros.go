// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"net/url"
	"strings"
)

// Macros are actions agents apply to tickets by hand. The list includes
// active and inactive macros, and agents' personal macros for admins.
var Macros = Collection{
	Kind:     "macros",
	ListPath: "/api/v2/macros",
	ListKey:  "macros",
	ItemKey:  "macro",
	ItemPath: func(id string) string { return "/api/v2/macros/" + url.PathEscape(id) },
	Cursor:   true,
}

// Macro is a macro. Description is "" when Zendesk returns null.
type Macro struct {
	ID          int64             `json:"id"`
	Title       string            `json:"title"`
	RawTitle    string            `json:"raw_title"`
	Description string            `json:"description"`
	Active      bool              `json:"active"`
	Position    int64             `json:"position"`
	Default     bool              `json:"default"`
	Restriction *MacroRestriction `json:"restriction"`
	Actions     []RuleAction      `json:"actions"`
	CreatedAt   string            `json:"created_at"`
	UpdatedAt   string            `json:"updated_at"`
}

// DisplayTitle is the title as configured: raw_title keeps dynamic content
// placeholders that title renders.
func (m Macro) DisplayTitle() string {
	if m.RawTitle != "" {
		return m.RawTitle
	}
	return m.Title
}

// MacroRestriction limits a macro to groups or to one user. A nil or empty
// restriction leaves the macro available to every agent.
type MacroRestriction struct {
	// Type is "Group" or "User".
	Type string
	// ID is the user, or the first group. "" when absent.
	ID string
	// IDs are the groups.
	IDs []string
}

// UnmarshalJSON reads IDs as strings or numbers.
func (r *MacroRestriction) UnmarshalJSON(b []byte) error {
	var p struct {
		Type json.RawMessage   `json:"type"`
		ID   json.RawMessage   `json:"id"`
		IDs  []json.RawMessage `json:"ids"`
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*r = MacroRestriction{Type: ruleString(p.Type), ID: ruleString(p.ID)}
	for _, raw := range p.IDs {
		if id := ruleString(raw); id != "" {
			r.IDs = append(r.IDs, id)
		}
	}
	return nil
}

// GroupIDs returns the groups of a group restriction: ids, or id when
// Zendesk sends only that. Nil for other restrictions.
func (r *MacroRestriction) GroupIDs() []string {
	if r == nil || !strings.EqualFold(r.Type, "group") {
		return nil
	}
	if len(r.IDs) > 0 {
		return r.IDs
	}
	if r.ID != "" {
		return []string{r.ID}
	}
	return nil
}

// UserID returns the user of a user restriction, or "".
func (r *MacroRestriction) UserID() string {
	if r == nil || !strings.EqualFold(r.Type, "user") {
		return ""
	}
	return r.ID
}
