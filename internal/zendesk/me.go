// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "context"

// User is a Zendesk user, as far as the provider needs it.
type User struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Email        string `json:"email"`
	Role         string `json:"role"`
	RoleType     *int64 `json:"role_type"`
	CustomRoleID *int64 `json:"custom_role_id"`
	Active       bool   `json:"active"`
	Suspended    bool   `json:"suspended"`
}

// Whoami reads the user the credential acts as. It is also the provider's
// first request, which teaches the limiter the account's rate limit.
func (c *Client) Whoami(ctx context.Context) (*User, error) {
	var out struct {
		User *User `json:"user"`
	}
	if err := c.Get(ctx, "/api/v2/users/me", nil, &out); err != nil {
		return nil, err
	}
	if out.User == nil {
		return &User{}, nil
	}
	return out.User, nil
}
