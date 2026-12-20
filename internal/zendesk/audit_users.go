// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// AuditUser is a user as listed for access reviews.
type AuditUser struct {
	ID                   int64   `json:"id"`
	Name                 string  `json:"name"`
	Email                *string `json:"email"`
	Role                 string  `json:"role"`
	CustomRoleID         *int64  `json:"custom_role_id"`
	Active               bool    `json:"active"`
	Suspended            bool    `json:"suspended"`
	LastLoginAt          *string `json:"last_login_at"`
	TwoFactorAuthEnabled *bool   `json:"two_factor_auth_enabled"`
}

// ListUsersByRole lists the users with role ("admin", "agent" or
// "end-user"), optionally only those with a custom role, using cursor
// pagination. The role filter is always sent. The custom role is also
// checked here, in case Zendesk ignores permission_set.
func (c *Client) ListUsersByRole(ctx context.Context, role, customRoleID string) ([]AuditUser, error) {
	if role == "" {
		return nil, fmt.Errorf("listing users needs a role filter")
	}
	q := url.Values{"role": {role}}
	var roleID int64
	if customRoleID != "" {
		n, err := ParseID(customRoleID)
		if err != nil {
			return nil, err
		}
		roleID = n
		q.Set("permission_set", ID(n))
	}
	items, err := c.ListAll(ctx, "/api/v2/users", q, "users", true)
	if err != nil {
		return nil, err
	}
	out := make([]AuditUser, 0, len(items))
	for _, raw := range items {
		var u AuditUser
		if err := json.Unmarshal(raw, &u); err != nil {
			return nil, fmt.Errorf("decoding users: %w", err)
		}
		if roleID != 0 && (u.CustomRoleID == nil || *u.CustomRoleID != roleID) {
			continue
		}
		out = append(out, u)
	}
	return out, nil
}
