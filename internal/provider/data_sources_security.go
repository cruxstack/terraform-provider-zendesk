// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	_ datasource.DataSourceWithConfigure = &securitySettingsDataSource{}
	_ datasource.DataSourceWithConfigure = &ssoDataSource{}
)

const acctSecurityHint = "Only admins can read security settings and SSO configurations. Zendesk documents them " +
	"under the `security:read` OAuth scope, and `read` may not include it: if the credential is an admin's, use an " +
	"`access_token` granted `security:read` as well as `read`, or with client credentials add `security:read` to the " +
	"provider's `scope`."

// acctAttrTypes derives the object type of nested attributes from their
// schema, so the two can't drift apart.
func acctAttrTypes(attrs map[string]schema.Attribute) map[string]attr.Type {
	out := make(map[string]attr.Type, len(attrs))
	for k, a := range attrs {
		out[k] = a.GetType()
	}
	return out
}

func acctComputedBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{Computed: true, MarkdownDescription: desc}
}

func acctComputedInt(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{Computed: true, MarkdownDescription: desc}
}

func acctComputedString(desc string) schema.StringAttribute {
	return schema.StringAttribute{Computed: true, MarkdownDescription: desc}
}

func acctComputedList(desc string) schema.ListAttribute {
	return schema.ListAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
}

func acctPasswordAttrs() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"password_history_length": acctComputedInt("How many recent passwords, the current one included, can't be " +
			"reused. Null when history isn't checked."),
		"password_length": acctComputedInt("Minimum password length."),
		"password_complexity": acctComputedInt("Required characters: `0` none, `1` numbers, `2` numbers and special " +
			"characters."),
		"password_in_mixed_case":  acctComputedBool("Whether passwords need upper and lower case letters."),
		"failed_attempts_allowed": acctComputedInt("Failed sign-ins allowed before the account is locked."),
		"max_sequence": acctComputedInt("Most consecutive letters or numbers allowed in a password. Null when " +
			"there's no limit."),
		"disallow_local_part_from_email": acctComputedBool("Whether passwords may not resemble the user's email address."),
		"password_duration": acctComputedInt("Days before a password expires. Null or `0` when passwords don't " +
			"expire."),
	}
}

func acctAuthAttrs(agent bool) map[string]schema.Attribute {
	attrs := map[string]schema.Attribute{
		"security_policy_id": acctComputedInt("The password security level: `100` low, `200` medium, `300` high, " +
			"`350` recommended, `400` custom."),
		"security_policy_name":  acctComputedString("The password security level's name, such as `recommended`."),
		"zendesk_login":         acctComputedBool("Whether users can sign in with an email address and a password."),
		"google_login":          acctComputedBool("Whether Google sign-in is turned on."),
		"office_365_login":      acctComputedBool("Whether Microsoft sign-in is turned on."),
		"remote_login":          acctComputedBool("Whether enterprise SSO (SAML, JWT or OIDC) is turned on."),
		"enforce_sso":           acctComputedBool("Whether password sign-in is turned off, leaving only SSO."),
		"sso_auto_redirect":     acctComputedBool("Whether users go straight to the primary SSO method."),
		"primary_external_auth": acctComputedString("The primary SSO method: `google`, `facebook`, `office_365` or `remote`."),
		"two_factor_enforce":    acctComputedBool("Whether two-factor authentication is required."),
	}
	if agent {
		attrs["office_365_enforce_tid"] = acctComputedBool("Whether Microsoft sign-in is limited to allowed tenants.")
		attrs["office_365_allowed_tids"] = acctComputedList("Microsoft Entra tenant IDs allowed to sign in.")
		attrs["remote_bypass"] = acctComputedInt("Who can request a one-time sign-in link when SSO is down: `1` " +
			"the account owner, `2` all admins.")
		attrs["remote_bypass_name"] = acctComputedString("`owner` or `admins`, as for `remote_bypass`.")
		attrs["password"] = schema.SingleNestedAttribute{
			Computed:            true,
			MarkdownDescription: "The team members' password policy. Null when Zendesk doesn't return one.",
			Attributes:          acctPasswordAttrs(),
		}
	} else {
		attrs["facebook_login"] = acctComputedBool("Whether Facebook sign-in is turned on.")
		attrs["twitter_login"] = acctComputedBool("Whether X (formerly Twitter) sign-in is turned on.")
	}
	return attrs
}

func acctPasswordObject(p *zendesk.PasswordPolicy) types.Object {
	t := acctAttrTypes(acctPasswordAttrs())
	if p == nil {
		return types.ObjectNull(t)
	}
	return types.ObjectValueMust(t, map[string]attr.Value{
		"password_history_length":        int64OrNull(p.PasswordHistoryLength),
		"password_length":                int64OrNull(p.PasswordLength),
		"password_complexity":            int64OrNull(p.PasswordComplexity),
		"password_in_mixed_case":         boolOrNull(p.PasswordInMixedCase),
		"failed_attempts_allowed":        int64OrNull(p.FailedAttemptsAllowed),
		"max_sequence":                   int64OrNull(p.MaxSequence),
		"disallow_local_part_from_email": boolOrNull(p.DisallowLocalPartFromEmail),
		"password_duration":              int64OrNull(p.PasswordDuration),
	})
}

func acctAuthObject(a *zendesk.RoleAuthentication, agent bool) types.Object {
	t := acctAttrTypes(acctAuthAttrs(agent))
	if a == nil {
		return types.ObjectNull(t)
	}
	vals := map[string]attr.Value{
		"security_policy_id":    int64OrNull(a.SecurityPolicyID),
		"security_policy_name":  stringOrNull(a.SecurityPolicyName),
		"zendesk_login":         boolOrNull(a.ZendeskLogin),
		"google_login":          boolOrNull(a.GoogleLogin),
		"office_365_login":      boolOrNull(a.Office365Login),
		"remote_login":          boolOrNull(a.RemoteLogin),
		"enforce_sso":           boolOrNull(a.EnforceSSO),
		"sso_auto_redirect":     boolOrNull(a.SSOAutoRedirect),
		"primary_external_auth": stringOrNull(a.PrimaryExternalAuth),
		"two_factor_enforce":    boolOrNull(a.TwoFactorEnforce),
	}
	if agent {
		vals["office_365_enforce_tid"] = boolOrNull(a.Office365EnforceTID)
		vals["office_365_allowed_tids"] = acctSpaceList(a.Office365AllowedTIDs)
		vals["remote_bypass"] = int64OrNull(a.RemoteBypass)
		vals["remote_bypass_name"] = stringOrNull(a.RemoteBypassName)
		vals["password"] = acctPasswordObject(a.Password)
	} else {
		vals["facebook_login"] = boolOrNull(a.FacebookLogin)
		vals["twitter_login"] = boolOrNull(a.TwitterLogin)
	}
	return types.ObjectValueMust(t, vals)
}

// NewSecuritySettingsDataSource returns the zendesk_security_settings data source.
func NewSecuritySettingsDataSource() datasource.DataSource { return &securitySettingsDataSource{} }

type securitySettingsDataSource struct {
	client *zendesk.Client
}

type securitySettingsDataModel struct {
	ID                                   types.String `tfsdk:"id"`
	AdminsCanSetUserPasswords            types.Bool   `tfsdk:"admins_can_set_user_passwords"`
	AgentSessionTimeout                  types.Int64  `tfsdk:"agent_session_timeout"`
	EndUserSessionTimeout                types.Int64  `tfsdk:"end_user_session_timeout"`
	MaximumSessionDuration               types.Int64  `tfsdk:"maximum_session_duration"`
	MaximumSessionDurationEnabled        types.Bool   `tfsdk:"maximum_session_duration_enabled"`
	MobileAppAccess                      types.Bool   `tfsdk:"mobile_app_access"`
	MobileAppSessionTimeout              types.Int64  `tfsdk:"mobile_app_session_timeout"`
	Assumable                            types.Bool   `tfsdk:"assumable"`
	AssumableAccountType                 types.Bool   `tfsdk:"assumable_account_type"`
	AssumptionDuration                   types.String `tfsdk:"assumption_duration"`
	AssumptionExpiration                 types.String `tfsdk:"assumption_expiration"`
	CSPBlockingEnabled                   types.Bool   `tfsdk:"csp_blocking_enabled"`
	EmailAgentWhenSensitiveFieldsChanged types.Bool   `tfsdk:"email_agent_when_sensitive_fields_changed"`
	TwoFactorLastUpdate                  types.String `tfsdk:"two_factor_last_update"`
	IPRestrictionEnabled                 types.Bool   `tfsdk:"ip_restriction_enabled"`
	EnableAgentIPRestrictions            types.Bool   `tfsdk:"enable_agent_ip_restrictions"`
	IPRanges                             types.List   `tfsdk:"ip_ranges"`
	AgentAuthentication                  types.Object `tfsdk:"agent_authentication"`
	EndUserAuthentication                types.Object `tfsdk:"end_user_authentication"`
}

func (d *securitySettingsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_security_settings"
}

func (d *securitySettingsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The account's security settings, for audits: sign-in methods, password policies, " +
			"session limits, IP restrictions and account assumption. Read-only. Needs an admin. Values Zendesk " +
			"doesn't return are null.",
		Attributes: map[string]schema.Attribute{
			"id": acctComputedString("The account's subdomain, as a fixed ID."),
			"admins_can_set_user_passwords": acctComputedBool("Whether admins can set users' passwords, rather " +
				"than only reset them."),
			"agent_session_timeout":    acctComputedInt("Minutes of inactivity before team members are signed out."),
			"end_user_session_timeout": acctComputedInt("Minutes of inactivity before end users are signed out."),
			"maximum_session_duration": acctComputedInt("The longest a team member's session lasts, in minutes, when " +
				"`maximum_session_duration_enabled` is true."),
			"maximum_session_duration_enabled": acctComputedBool("Whether team member sessions have a maximum duration."),
			"mobile_app_access":                acctComputedBool("Whether team members can use the Zendesk mobile app."),
			"mobile_app_session_timeout":       acctComputedInt("Minutes of inactivity before mobile app users are signed out."),
			"assumable":                        acctComputedBool("Whether Zendesk staff may assume (sign in as) the account."),
			"assumable_account_type": acctComputedBool("Whether the account type is always assumable, such as a " +
				"trial account."),
			"assumption_duration": acctComputedString("How long account assumption is allowed: `off`, `day`, `week`, " +
				"`month`, `year` or `always`."),
			"assumption_expiration": acctComputedString("When account assumption expires, in ISO 8601."),
			"csp_blocking_enabled":  acctComputedBool("Whether Content Security Policy blocking is on."),
			"email_agent_when_sensitive_fields_changed": acctComputedBool("Whether users are emailed when their " +
				"password or other sensitive fields change."),
			"two_factor_last_update": acctComputedString("When the two-factor authentication setting last changed, " +
				"in ISO 8601."),
			"ip_restriction_enabled": acctComputedBool("Whether sign-in is limited to `ip_ranges`."),
			"enable_agent_ip_restrictions": acctComputedBool("Whether IP restrictions apply to team members only, " +
				"letting end users in from anywhere."),
			"ip_ranges": acctComputedList("The allowed IP addresses and ranges."),
			"agent_authentication": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "How team members sign in.",
				Attributes:          acctAuthAttrs(true),
			},
			"end_user_authentication": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "How end users sign in.",
				Attributes:          acctAuthAttrs(false),
			},
		},
	}
}

func (d *securitySettingsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *securitySettingsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	s, err := d.client.GetSecuritySettings(ctx)
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, "Reading the security settings failed", err, acctSecurityHint)
		return
	}
	m := securitySettingsDataModel{
		ID:                                   types.StringValue(d.client.Subdomain),
		AdminsCanSetUserPasswords:            boolOrNull(s.AdminsCanSetUserPasswords),
		AgentSessionTimeout:                  int64OrNull(s.AgentSessionTimeout),
		EndUserSessionTimeout:                int64OrNull(s.EndUserSessionTimeout),
		MaximumSessionDuration:               int64OrNull(s.MaximumSessionDuration),
		MaximumSessionDurationEnabled:        boolOrNull(s.MaximumSessionDurationEnabled),
		MobileAppAccess:                      boolOrNull(s.MobileAppAccess),
		MobileAppSessionTimeout:              int64OrNull(s.MobileAppSessionTimeout),
		Assumable:                            boolOrNull(s.Assumable),
		AssumableAccountType:                 boolOrNull(s.AssumableAccountType),
		AssumptionDuration:                   stringOrNull(s.AssumptionDuration),
		AssumptionExpiration:                 stringOrNull(s.AssumptionExpiration),
		CSPBlockingEnabled:                   boolOrNull(s.CSPBlockingEnabled),
		EmailAgentWhenSensitiveFieldsChanged: boolOrNull(s.EmailAgentWhenSensitiveFieldsChanged),
		TwoFactorLastUpdate:                  stringOrNull(s.TwoFactorLastUpdate),
		IPRestrictionEnabled:                 types.BoolNull(),
		EnableAgentIPRestrictions:            types.BoolNull(),
		IPRanges:                             acctSpaceList(nil),
		AgentAuthentication:                  acctAuthObject(s.Authentication.Agent, true),
		EndUserAuthentication:                acctAuthObject(s.Authentication.EndUser, false),
	}
	if s.IP != nil {
		m.IPRestrictionEnabled = boolOrNull(s.IP.IPRestrictionEnabled)
		m.EnableAgentIPRestrictions = boolOrNull(s.IP.EnableAgentIPRestrictions)
		m.IPRanges = acctSpaceList(s.IP.IPRanges)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func acctSSOAttrs() map[string]schema.Attribute {
	oidc := " OIDC only."
	return map[string]schema.Attribute{
		"id":               acctComputedString("The configuration ID."),
		"name":             acctComputedString("The configuration's name."),
		"auth_mode":        acctComputedInt("The SSO type as a number: `2` SAML, `3` JWT, `4` OIDC."),
		"auth_mode_name":   acctComputedString("The SSO type: `saml`, `jwt` or `oidc`."),
		"is_active":        acctComputedBool("Whether the configuration is in use for team members or end users."),
		"agent":            acctComputedBool("Whether team members sign in with it."),
		"agent_primary":    acctComputedBool("Whether it's the default method shown to team members."),
		"end_user":         acctComputedBool("Whether end users sign in with it."),
		"end_user_primary": acctComputedBool("Whether it's the default method shown to end users."),
		"can_display_button_to_end_users": acctComputedBool("Whether end users who choose how to sign in see " +
			"a button for it."),
		"can_display_button_to_team_members": acctComputedBool("Whether team members who choose how to sign in see " +
			"a button for it."),
		"label":             acctComputedString("The sign-in button's label."),
		"priority":          acctComputedInt("The configuration's priority."),
		"remote_login_url":  acctComputedString("Where Zendesk sends users to sign in."),
		"remote_logout_url": acctComputedString("Where Zendesk sends users after they sign out. SAML and JWT only."),
		"ip_ranges": acctComputedList("IP addresses and ranges always routed through this SSO. Empty means every " +
			"request is."),
		"fingerprint":         acctComputedString("The SHA-256 fingerprint of the identity provider's certificate. SAML only."),
		"update_external_ids": acctComputedBool("Whether sign-in may set a user's external ID when found by email. JWT only."),
		"auth_flow":           acctComputedString("`PKCE` or `authorization_code`." + oidc),
		"auto_discovery":      acctComputedBool("Whether settings come from the issuer's discovery document." + oidc),
		"client_id":           acctComputedString("The OAuth client ID." + oidc),
		"issuer_url":          acctComputedString("The identity provider's issuer URL." + oidc),
		"auth_url":            acctComputedString("The authorization endpoint." + oidc),
		"token_url":           acctComputedString("The token endpoint." + oidc),
		"user_info_url":       acctComputedString("The user info endpoint." + oidc),
		"jwks_url":            acctComputedString("The JSON Web Key Set URL." + oidc),
		"scope":               acctComputedString("The requested scopes, space-separated." + oidc),
	}
}

func acctSSOObject(a zendesk.RemoteAuthentication) types.Object {
	return types.ObjectValueMust(acctAttrTypes(acctSSOAttrs()), map[string]attr.Value{
		"id":                                 types.StringValue(zendesk.ID(a.ID)),
		"name":                               types.StringValue(a.Name),
		"auth_mode":                          types.Int64Value(a.AuthMode),
		"auth_mode_name":                     types.StringValue(a.AuthModeName),
		"is_active":                          types.BoolValue(a.IsActive),
		"agent":                              types.BoolValue(a.Agent),
		"agent_primary":                      types.BoolValue(a.AgentPrimary),
		"end_user":                           types.BoolValue(a.EndUser),
		"end_user_primary":                   types.BoolValue(a.EndUserPrimary),
		"can_display_button_to_end_users":    types.BoolValue(a.CanDisplayButtonToEndUsers),
		"can_display_button_to_team_members": types.BoolValue(a.CanDisplayButtonToTeamMembers),
		"label":                              stringOrNull(a.Label),
		"priority":                           int64OrNull(a.Priority),
		"remote_login_url":                   stringOrNull(a.RemoteLoginURL),
		"remote_logout_url":                  stringOrNull(a.RemoteLogoutURL),
		"ip_ranges":                          acctSpaceList(a.IPRanges),
		"fingerprint":                        stringOrNull(a.Fingerprint),
		"update_external_ids":                boolOrNull(a.UpdateExternalIDs),
		"auth_flow":                          stringOrNull(a.AuthFlow),
		"auto_discovery":                     boolOrNull(a.AutoDiscovery),
		"client_id":                          stringOrNull(a.ClientID),
		"issuer_url":                         stringOrNull(a.IssuerURL),
		"auth_url":                           stringOrNull(a.AuthURL),
		"token_url":                          stringOrNull(a.TokenURL),
		"user_info_url":                      stringOrNull(a.UserInfoURL),
		"jwks_url":                           stringOrNull(a.JWKSURL),
		"scope":                              stringOrNull(a.Scope),
	})
}

// NewSSODataSource returns the zendesk_sso data source.
func NewSSODataSource() datasource.DataSource { return &ssoDataSource{} }

type ssoDataSource struct {
	client *zendesk.Client
}

type ssoDataModel struct {
	ID             types.String `tfsdk:"id"`
	Configurations types.List   `tfsdk:"configurations"`
}

func (d *ssoDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_sso"
}

func (d *ssoDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The account's enterprise SSO (remote authentication) configurations, for audits. " +
			"Secrets are never read, not even masked. Needs an admin. Whether SSO is turned on for team members " +
			"and end users is in `zendesk_security_settings`.",
		Attributes: map[string]schema.Attribute{
			"id": acctComputedString("The account's subdomain, as a fixed ID."),
			"configurations": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The SSO configurations, in Zendesk's order. Values that don't apply to a type are null.",
				NestedObject:        schema.NestedAttributeObject{Attributes: acctSSOAttrs()},
			},
		},
	}
}

func (d *ssoDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.client = clientFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *ssoDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	if !requireClient(d.client, &resp.Diagnostics) {
		return
	}
	items, err := zendesk.List[zendesk.RemoteAuthentication](ctx, d.client, zendesk.RemoteAuthentications)
	if err != nil {
		acctAddAPIError(&resp.Diagnostics, "Listing SSO configurations failed", err, acctSecurityHint)
		return
	}
	vals := make([]attr.Value, 0, len(items))
	for _, a := range items {
		vals = append(vals, acctSSOObject(a))
	}
	list, diags := types.ListValue(types.ObjectType{AttrTypes: acctAttrTypes(acctSSOAttrs())}, vals)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &ssoDataModel{ID: types.StringValue(d.client.Subdomain), Configurations: list})...)
}
