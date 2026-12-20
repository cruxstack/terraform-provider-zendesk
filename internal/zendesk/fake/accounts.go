// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"strings"
)

// IDs of the account's seeded objects. They sit outside the range NewID
// hands out.
const (
	DefaultBrandID int64 = 100001
	// StaffRoleID and LightAgentRoleID are seeded custom roles.
	StaffRoleID      int64 = 100021
	LightAgentRoleID int64 = 100024
)

// acctSystemStatusIDs are the seeded default custom status of each category.
var acctSystemStatusIDs = map[string]int64{
	"new": 100011, "open": 100012, "pending": 100013, "hold": 100014, "solved": 100015,
}

// SystemStatusID returns the ID of a status category's seeded default
// status.
func SystemStatusID(category string) int64 { return acctSystemStatusIDs[category] }

// acctAPIBase is the account's API URL, for url fields.
const acctAPIBase = "https://" + Subdomain + ".zendesk.com/api/v2"

// AccountQuirks switches on accounts behaviours the provider must cope with.
type AccountQuirks struct {
	// BrandSoftDelete keeps deleted brands readable and listed with
	// is_deleted true, instead of returning 404.
	BrandSoftDelete bool
	// BrandHostMappingEmpty reports a brand without a host mapping as ""
	// instead of null.
	BrandHostMappingEmpty bool
	// BrandCursorByID orders cursor-paginated brand lists by ID instead of
	// by name.
	BrandCursorByID bool
	// StatusEndUserLabelOptional accepts a custom status without
	// end_user_label, defaulting it to agent_label; the docs say it's
	// required.
	StatusEndUserLabelOptional bool
	// StatusUniqueAgentLabels refuses an agent label another custom status,
	// active or not, already has.
	StatusUniqueAgentLabels bool
	// SecurityScope makes security settings and SSO need the security:read
	// scope, which read doesn't include.
	SecurityScope bool
	// NoCustomRoles is a plan below Enterprise: custom role endpoints
	// return 403.
	NoCustomRoles bool
	// UsersIgnorePermissionSet makes the user list ignore permission_set.
	UsersIgnorePermissionSet bool
	// RoleConfigurationReplaced makes a custom role update replace the
	// whole configuration: writable permissions left out are reset to
	// their defaults, instead of keeping their value.
	RoleConfigurationReplaced bool
	// RoleDuplicateNames lets custom roles share a name.
	RoleDuplicateNames bool
	// RoleDeleteWithMembers deletes a custom role that agents have,
	// instead of refusing.
	RoleDeleteWithMembers bool
	// AddressEmailCaseKept keeps a support address's email as sent instead
	// of lowercasing it.
	AddressEmailCaseKept bool
	// AddressNoBrandDefault leaves brand_id null when a support address is
	// created without one, instead of using the default brand.
	AddressNoBrandDefault bool
	// SettingsStringBooleans sends every boolean account setting as the
	// string "true" or "false".
	SettingsStringBooleans bool
	// SettingsTimeZoneIANA accepts IANA time zone names for the account's
	// time zone and stores the matching Zendesk name.
	SettingsTimeZoneIANA bool
	// SettingsColorsUppercased stores branding colors uppercased.
	SettingsColorsUppercased bool
}

// accountsState holds accounts data that doesn't fit a Store.
type accountsState struct {
	settings Object
	security Object
}

func (s *Server) registerAccounts() {
	s.acctSeed()

	s.Handle("GET /api/v2/account/settings", s.acctGetSettings)
	s.Handle("GET /api/v2/security_settings", s.acctGetSecurity)
	s.Handle("GET /api/v2/remote_authentications", s.acctListSSO)
	s.Handle("GET /api/v2/remote_authentications/{id}", s.acctGetSSO)
	s.Handle("GET /api/v2/locales", s.acctListLocales)
	s.Handle("GET /api/v2/locales/{id}", s.acctGetLocale)
	s.Handle("GET /api/v2/custom_roles", s.acctListRoles)
	s.Handle("GET /api/v2/custom_roles/{id}", s.acctGetRole)
	s.Handle("GET /api/v2/users", s.acctListUsers)

	s.acctRegisterBrands()
	s.acctRegisterStatuses()
	s.acctRegisterRoles()
	s.acctRegisterAddresses()
	s.acctRegisterSettings()
}

// MutateAccountSettings changes the account settings out of band. The
// brands.default_brand_id setting follows the brand marked default.
func (s *Server) MutateAccountSettings(fn func(settings Object)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.accounts.settings)
}

// MutateSecuritySettings changes the security settings out of band.
func (s *Server) MutateSecuritySettings(fn func(settings Object)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.accounts.security)
}

func (s *Server) acctSeed() {
	now := s.stamp()
	s.accounts.settings = Object{
		"active_features": Object{"on_hold_status": true, "ticket_forms": true},
		"agents":          Object{"agent_workspace": true},
		// Zendesk sends api_token_access as a string.
		"api":    Object{"accepted_api_agreement": true, "api_password_access_end_users": false, "api_token_access": "true"},
		"brands": Object{"end_user_across_brand_requests": false, "require_brand_on_new_tickets": false},
		"localization": Object{
			"locale_ids": []any{int64(1), int64(8)}, "time_zone": "Eastern Time (US & Canada)",
			"iana_time_zone": "America/New_York", "default_locale_identifier": "en-US",
		},
		"tickets": Object{"status_hold": true},
		"user":    Object{"multiple_organizations": false},
	}
	s.accounts.security = Object{
		"admins_can_set_user_passwords": false,
		"agent_session_timeout":         480,
		"assumable":                     true,
		"assumable_account_type":        false,
		"assumption_duration":           "day",
		"assumption_expiration":         "2026-10-10T12:12:12Z",
		"authentication": Object{
			"agent": Object{
				"enforce_sso": false, "google_login": false, "office_365_allowed_tids": "", "office_365_enforce_tid": false,
				"office_365_login": false, "primary_external_auth": nil, "remote_bypass": 2, "remote_bypass_name": "admins",
				"remote_login": false, "security_policy_id": 350, "security_policy_name": "recommended",
				"sso_auto_redirect": false, "zendesk_login": true, "two_factor_enforce": true,
				"password": Object{
					"disallow_local_part_from_email": false, "failed_attempts_allowed": 10, "is_available": true,
					"max_sequence": nil, "password_complexity": 0, "password_duration": nil,
					"password_history_length": nil, "password_in_mixed_case": false, "password_length": 5,
				},
			},
			"end_user": Object{
				"enforce_sso": false, "facebook_login": false, "google_login": false, "office_365_login": false,
				"primary_external_auth": nil, "remote_login": false, "security_policy_id": 350,
				"security_policy_name": "recommended", "sso_auto_redirect": false, "twitter_login": false,
				"zendesk_login": true,
			},
		},
		"csp_blocking_enabled":                      true,
		"email_agent_when_sensitive_fields_changed": true,
		"end_user_session_timeout":                  480,
		"ip": Object{
			"enable_agent_ip_restrictions": false, "ip_ranges": nil, "ip_restriction_enabled": false,
		},
		"maximum_session_duration":         720,
		"maximum_session_duration_enabled": true,
		"mobile_app_access":                true,
		"mobile_app_session_timeout":       300,
		"two_factor_last_update":           "2026-09-08T18:12:19Z",
	}

	locales := s.Store("locales")
	for _, l := range []struct {
		id         int64
		code, name string
	}{
		{1, "en-US", "English"}, {2, "es", "Español"}, {8, "de", "Deutsch"}, {16, "fr", "Français"},
		{19, "pt-br", "Português (Brasil)"}, {67, "ja", "日本語"},
	} {
		locales.Put(IDString(l.id), Object{
			"id": l.id, "locale": l.code, "name": l.name, "url": acctAPIBase + "/locales/" + l.code,
			"created_at": "2009-07-20T22:55:29Z", "updated_at": "2011-05-05T10:38:52Z",
		})
	}

	roles := s.Store("custom_roles")
	for _, r := range []struct {
		id         int64
		name, desc string
		roleType   int
		conf       Object
	}{
		{StaffRoleID, "Staff", "Can edit tickets within their groups", 0, Object{
			"ticket_access": "within-groups", "ticket_editing": true, "manage_brands": "none", "light_agent": false,
			"custom_objects": Object{"shipment": Object{"scopes": []any{"read"}}},
		}},
		{100022, "Team lead", "Can manage tickets and business rules", 0, Object{
			"ticket_access": "all", "ticket_editing": true, "manage_business_rules": true, "light_agent": false,
		}},
		{100023, "Advisor", "Can manage workflow but not answer tickets", 0, Object{
			"ticket_access": "all", "ticket_comment_access": "none", "manage_triggers": true, "light_agent": false,
		}},
		{LightAgentRoleID, "Light agent", "Can view and add private comments", 1, Object{
			"ticket_access": "within-groups", "ticket_comment_access": "none", "light_agent": true,
		}},
	} {
		roles.Put(IDString(r.id), Object{
			"id": r.id, "name": r.name, "description": r.desc, "role_type": r.roleType, "configuration": r.conf,
			"created_at": now, "updated_at": now,
		})
	}

	s.acctSeedBrands(now)
	s.acctSeedStatuses(now)
}

// acctToken returns the token of the request.
func (s *Server) acctToken(r *http.Request) token {
	return s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
}

// acctIsAdmin reports whether the request acts as an admin.
func (s *Server) acctIsAdmin(r *http.Request) bool {
	u, ok := s.Store("users").Get(IDString(s.acctToken(r).userID))
	return ok && Str(u["role"]) == "admin"
}

func acctForbidden(w http.ResponseWriter) {
	WriteError(w, http.StatusForbidden, "Forbidden", "You do not have access to this page. Please contact the account "+
		"owner of this help desk for further help.")
}

// acctAdminSecurity admits admins, and with the SecurityScope quirk only
// tokens with the security:read scope. It writes a 403 otherwise.
func (s *Server) acctAdminSecurity(w http.ResponseWriter, r *http.Request) bool {
	if s.Quirks.Accounts.SecurityScope && !s.acctToken(r).scopes["security:read"] {
		acctForbidden(w)
		return false
	}
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return false
	}
	return true
}

func (s *Server) acctGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.acctSettingsView()})
}

func (s *Server) acctGetSecurity(w http.ResponseWriter, r *http.Request) {
	if !s.acctAdminSecurity(w, r) {
		return
	}
	WriteItem(w, http.StatusOK, "security_settings", s.accounts.security)
}

func (s *Server) acctListSSO(w http.ResponseWriter, r *http.Request) {
	if !s.acctAdminSecurity(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"remote_authentications": nonNil(s.Store("remote_authentications").All())})
}

func (s *Server) acctGetSSO(w http.ResponseWriter, r *http.Request) {
	if !s.acctAdminSecurity(w, r) {
		return
	}
	a, ok := s.Store("remote_authentications").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "remote_authentication", a)
}

// acctAccountLocales returns the account's locales: the default locale,
// then those in localization.locale_ids, in the catalog's order.
func (s *Server) acctAccountLocales() []Object {
	loc, _ := s.accounts.settings["localization"].(map[string]any)
	enabled := map[string]bool{}
	if ids, ok := loc["locale_ids"].([]any); ok {
		for _, id := range ids {
			enabled[IDString(id)] = true
		}
	}
	def := strings.ToLower(Str(loc["default_locale_identifier"]))
	var first, rest []Object
	for _, l := range s.Store("locales").All() {
		switch {
		case strings.ToLower(Str(l["locale"])) == def:
			first = append(first, l)
		case enabled[IDString(l["id"])]:
			rest = append(rest, l)
		}
	}
	return append(first, rest...)
}

func (s *Server) acctListLocales(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"locales": nonNil(s.acctAccountLocales())})
}

// acctGetLocale shows a locale by ID or BCP-47 code.
func (s *Server) acctGetLocale(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("id")
	for _, l := range s.Store("locales").All() {
		if IDString(l["id"]) == key || strings.EqualFold(Str(l["locale"]), key) {
			WriteItem(w, http.StatusOK, "locale", l)
			return
		}
	}
	WriteNotFound(w)
}

// acctRoleView adds the team member count, from the users store.
func (s *Server) acctRoleView(role Object) Object {
	out := Clone(role)
	n := 0
	for _, u := range s.Store("users").All() {
		if Bool(u["active"], true) && IDString(u["custom_role_id"]) == IDString(role["id"]) {
			n++
		}
	}
	out["team_member_count"] = n
	return out
}

func (s *Server) acctListRoles(w http.ResponseWriter, _ *http.Request) {
	if s.Quirks.Accounts.NoCustomRoles {
		acctForbidden(w)
		return
	}
	var items []Object
	for _, role := range s.Store("custom_roles").All() {
		items = append(items, s.acctRoleView(role))
	}
	writeJSON(w, http.StatusOK, map[string]any{"custom_roles": nonNil(items)})
}

func (s *Server) acctGetRole(w http.ResponseWriter, r *http.Request) {
	if s.Quirks.Accounts.NoCustomRoles {
		acctForbidden(w)
		return
	}
	role, ok := s.Store("custom_roles").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "custom_role", s.acctRoleView(role))
}

// acctListUsers lists users, filtered by role (role or role[]) and custom
// role (permission_set). Deleted users aren't listed.
func (s *Server) acctListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	roles := map[string]bool{}
	for _, v := range append(q["role[]"], q["role"]...) {
		roles[v] = true
	}
	permSet := q.Get("permission_set")
	if s.Quirks.Accounts.UsersIgnorePermissionSet {
		permSet = ""
	}
	var items []Object
	for _, u := range s.Store("users").All() {
		if !Bool(u["active"], true) {
			continue
		}
		if len(roles) > 0 && !roles[Str(u["role"])] {
			continue
		}
		if permSet != "" && IDString(u["custom_role_id"]) != permSet {
			continue
		}
		items = append(items, u)
	}
	s.WriteList(w, r, "users", items)
}
