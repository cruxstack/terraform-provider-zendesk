// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package zendesk

import "encoding/json"

// CustomRoles are custom agent roles, on Enterprise plans and above.
var CustomRoles = Collection{
	Kind:     "custom_roles",
	ListPath: "/api/v2/custom_roles",
	ListKey:  "custom_roles",
	ItemKey:  "custom_role",
	ItemPath: func(id string) string { return "/api/v2/custom_roles/" + id },
}

// CustomRole is a custom agent role.
type CustomRole struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	RoleType        int64           `json:"role_type"`
	TeamMemberCount int64           `json:"team_member_count"`
	Configuration   json.RawMessage `json:"configuration"`
	CreatedAt       string          `json:"created_at"`
	UpdatedAt       string          `json:"updated_at"`
}
