// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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

// RawAccountSettings are the account's settings by group and name, as
// Zendesk sends them. Numbers are json.Number.
type RawAccountSettings map[string]map[string]any

// GetRawAccountSettings reads every account setting.
func (c *Client) GetRawAccountSettings(ctx context.Context) (RawAccountSettings, error) {
	var out struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	if err := c.Get(ctx, "/api/v2/account/settings", nil, &out); err != nil {
		return nil, err
	}
	return acctDecodeGroups(out.Settings)
}

// UpdateAccountSettings sends the given settings, by group and name, and
// returns every account setting. Settings left out keep their value.
func (c *Client) UpdateAccountSettings(ctx context.Context, groups map[string]map[string]any) (RawAccountSettings, error) {
	var out struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	if err := c.Write(ctx, "account_settings", http.MethodPut, "/api/v2/account/settings",
		map[string]any{"settings": groups}, &out); err != nil {
		return nil, err
	}
	if out.Settings == nil {
		return c.GetRawAccountSettings(ctx)
	}
	return acctDecodeGroups(out.Settings)
}

// acctDecodeGroups decodes each settings group that is an object; other
// values are skipped.
func acctDecodeGroups(in map[string]json.RawMessage) (RawAccountSettings, error) {
	out := RawAccountSettings{}
	for name, raw := range in {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || raw[0] != '{' {
			continue
		}
		group := map[string]any{}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&group); err != nil {
			return nil, fmt.Errorf("decoding the %s settings: %w", name, err)
		}
		out[name] = group
	}
	return out, nil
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
