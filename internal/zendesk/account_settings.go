// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"strings"
)

// AccountSettings holds the few account settings the provider reads.
type AccountSettings struct {
	Agents struct {
		AgentWorkspace *bool `json:"agent_workspace"`
	} `json:"agents"`
	API struct {
		APITokenAccess            acctBool `json:"api_token_access"`
		APIPasswordAccessEndUsers acctBool `json:"api_password_access_end_users"`
	} `json:"api"`
	Brands struct {
		DefaultBrandID *int64 `json:"default_brand_id"`
	} `json:"brands"`
	Localization struct {
		LocaleIDs               []int64 `json:"locale_ids"`
		TimeZone                string  `json:"time_zone"`
		IANATimeZone            string  `json:"iana_time_zone"`
		DefaultLocaleIdentifier string  `json:"default_locale_identifier"`
	} `json:"localization"`
	User struct {
		MultipleOrganizations *bool `json:"multiple_organizations"`
	} `json:"user"`
}

// GetAccountSettings reads the account's settings.
func (c *Client) GetAccountSettings(ctx context.Context) (*AccountSettings, error) {
	var out struct {
		Settings AccountSettings `json:"settings"`
	}
	if err := c.Get(ctx, "/api/v2/account/settings", nil, &out); err != nil {
		return nil, err
	}
	return &out.Settings, nil
}

// acctBool is a boolean that Zendesk sometimes sends as the string "true"
// or "false".
type acctBool struct {
	v *bool
}

func (b *acctBool) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return nil
	}
	var v bool
	if json.Unmarshal(raw, &v) == nil {
		b.v = &v
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true":
			v = true
			b.v = &v
		case "false":
			b.v = &v
		}
	}
	return nil
}

// Ptr returns the value, or nil when Zendesk sent none.
func (b acctBool) Ptr() *bool { return b.v }
