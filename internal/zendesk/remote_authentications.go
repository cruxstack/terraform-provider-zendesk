// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// RemoteAuthentications are the account's enterprise SSO configurations.
var RemoteAuthentications = Collection{
	Kind:     "remote_authentications",
	ListPath: "/api/v2/remote_authentications",
	ListKey:  "remote_authentications",
	ItemKey:  "remote_authentication",
	ItemPath: func(id string) string { return "/api/v2/remote_authentications/" + url.PathEscape(id) },
}

// RemoteAuthentication is an SSO configuration. The masked secrets Zendesk
// returns are deliberately not decoded.
type RemoteAuthentication struct {
	ID                            int64   `json:"id"`
	Name                          string  `json:"name"`
	AuthMode                      int64   `json:"auth_mode"`
	AuthModeName                  string  `json:"auth_mode_name"`
	IsActive                      bool    `json:"is_active"`
	Agent                         bool    `json:"agent"`
	AgentPrimary                  bool    `json:"agent_primary"`
	EndUser                       bool    `json:"end_user"`
	EndUserPrimary                bool    `json:"end_user_primary"`
	CanDisplayButtonToEndUsers    bool    `json:"can_display_button_to_end_users"`
	CanDisplayButtonToTeamMembers bool    `json:"can_display_button_to_team_members"`
	Label                         *string `json:"label"`
	Priority                      *int64  `json:"priority"`
	RemoteLoginURL                *string `json:"remote_login_url"`
	RemoteLogoutURL               *string `json:"remote_logout_url"`
	IPRanges                      *string `json:"ip_ranges"`
	Fingerprint                   *string `json:"fingerprint"`
	UpdateExternalIDs             *bool   `json:"update_external_ids"`
	AuthFlow                      *string `json:"auth_flow"`
	AutoDiscovery                 *bool   `json:"auto_discovery"`
	ClientID                      *string `json:"client_id"`
	IssuerURL                     *string `json:"issuer_url"`
	AuthURL                       *string `json:"auth_url"`
	TokenURL                      *string `json:"token_url"`
	UserInfoURL                   *string `json:"user_info_url"`
	JWKSURL                       *string `json:"jwks_url"`
	Scope                         *string `json:"scope"`
}
