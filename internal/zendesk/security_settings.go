// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "context"

// SecuritySettings describe how team members and end users sign in.
type SecuritySettings struct {
	AdminsCanSetUserPasswords            *bool   `json:"admins_can_set_user_passwords"`
	AgentSessionTimeout                  *int64  `json:"agent_session_timeout"`
	EndUserSessionTimeout                *int64  `json:"end_user_session_timeout"`
	MaximumSessionDuration               *int64  `json:"maximum_session_duration"`
	MaximumSessionDurationEnabled        *bool   `json:"maximum_session_duration_enabled"`
	MobileAppAccess                      *bool   `json:"mobile_app_access"`
	MobileAppSessionTimeout              *int64  `json:"mobile_app_session_timeout"`
	Assumable                            *bool   `json:"assumable"`
	AssumableAccountType                 *bool   `json:"assumable_account_type"`
	AssumptionDuration                   *string `json:"assumption_duration"`
	AssumptionExpiration                 *string `json:"assumption_expiration"`
	CSPBlockingEnabled                   *bool   `json:"csp_blocking_enabled"`
	EmailAgentWhenSensitiveFieldsChanged *bool   `json:"email_agent_when_sensitive_fields_changed"`
	TwoFactorLastUpdate                  *string `json:"two_factor_last_update"`
	Authentication                       struct {
		Agent   *RoleAuthentication `json:"agent"`
		EndUser *RoleAuthentication `json:"end_user"`
	} `json:"authentication"`
	IP *struct {
		IPRanges                  *string `json:"ip_ranges"`
		IPRestrictionEnabled      *bool   `json:"ip_restriction_enabled"`
		EnableAgentIPRestrictions *bool   `json:"enable_agent_ip_restrictions"`
	} `json:"ip"`
}

// RoleAuthentication is how team members or end users sign in. Some fields
// are only sent for one of the two.
type RoleAuthentication struct {
	SecurityPolicyID     *int64          `json:"security_policy_id"`
	SecurityPolicyName   *string         `json:"security_policy_name"`
	ZendeskLogin         *bool           `json:"zendesk_login"`
	GoogleLogin          *bool           `json:"google_login"`
	Office365Login       *bool           `json:"office_365_login"`
	RemoteLogin          *bool           `json:"remote_login"`
	FacebookLogin        *bool           `json:"facebook_login"`
	TwitterLogin         *bool           `json:"twitter_login"`
	EnforceSSO           *bool           `json:"enforce_sso"`
	SSOAutoRedirect      *bool           `json:"sso_auto_redirect"`
	PrimaryExternalAuth  *string         `json:"primary_external_auth"`
	TwoFactorEnforce     *bool           `json:"two_factor_enforce"`
	Office365EnforceTID  *bool           `json:"office_365_enforce_tid"`
	Office365AllowedTIDs *string         `json:"office_365_allowed_tids"`
	RemoteBypass         *int64          `json:"remote_bypass"`
	RemoteBypassName     *string         `json:"remote_bypass_name"`
	Password             *PasswordPolicy `json:"password"`
}

// PasswordPolicy is the team members' password policy.
type PasswordPolicy struct {
	PasswordHistoryLength      *int64 `json:"password_history_length"`
	PasswordLength             *int64 `json:"password_length"`
	PasswordComplexity         *int64 `json:"password_complexity"`
	PasswordInMixedCase        *bool  `json:"password_in_mixed_case"`
	FailedAttemptsAllowed      *int64 `json:"failed_attempts_allowed"`
	MaxSequence                *int64 `json:"max_sequence"`
	DisallowLocalPartFromEmail *bool  `json:"disallow_local_part_from_email"`
	PasswordDuration           *int64 `json:"password_duration"`
}

// GetSecuritySettings reads the account's security settings. Admins only.
func (c *Client) GetSecuritySettings(ctx context.Context) (*SecuritySettings, error) {
	var out struct {
		SecuritySettings SecuritySettings `json:"security_settings"`
	}
	if err := c.Get(ctx, "/api/v2/security_settings", nil, &out); err != nil {
		return nil, err
	}
	return &out.SecuritySettings, nil
}
