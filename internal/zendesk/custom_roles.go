// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
)

// CustomRoles are custom agent roles, on Enterprise plans and above.
var CustomRoles = Collection{
	Kind:     "custom_roles",
	ListPath: "/api/v2/custom_roles",
	ListKey:  "custom_roles",
	ItemKey:  "custom_role",
	ItemPath: func(id string) string { return "/api/v2/custom_roles/" + url.PathEscape(id) },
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

// ConfigurationMap decodes the role's configuration. Numbers are
// json.Number. A missing configuration is an empty map.
func (r CustomRole) ConfigurationMap() (map[string]any, error) {
	out := map[string]any{}
	raw := bytes.TrimSpace(r.Configuration)
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("decoding the configuration of custom role %d: %w", r.ID, err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
