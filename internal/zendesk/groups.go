// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// Groups are agent groups.
var Groups = Collection{
	Kind:     "groups",
	ListPath: "/api/v2/groups",
	ListKey:  "groups",
	ItemKey:  "group",
	ItemPath: func(id string) string { return "/api/v2/groups/" + url.PathEscape(id) },
	Query:    url.Values{"exclude_deleted": {"true"}},
	Cursor:   true,
}

// Group is an agent group.
type Group struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	IsPublic    bool   `json:"is_public"`
	Default     bool   `json:"default"`
	Deleted     bool   `json:"deleted"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}
