// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// acctSettingKind is how the fake validates and stores a writable setting.
type acctSettingKind int

const (
	acctSetBool acctSettingKind = iota
	// acctSetStringBool is a boolean Zendesk stores and sends as a string.
	acctSetStringBool
	acctSetString
	acctSetColor
	acctSetTimeZone
	acctSetBrandID
	acctSetMacroOrder
	// acctSetInstructions also sets the raw_ sibling.
	acctSetInstructions
)

// acctWritableSettings are the settings Zendesk documents as writable, by
// group. Others in a PUT, read-only or unknown, are ignored.
var acctWritableSettings = map[string]map[string]acctSettingKind{
	"active_features": {
		"user_tagging": acctSetBool, "ticket_tagging": acctSetBool, "business_hours": acctSetBool,
		"customer_satisfaction": acctSetBool, "satisfaction_prediction": acctSetBool,
		"custom_objects_activated": acctSetBool, "organization_access_enabled": acctSetBool,
	},
	"agents": {"agent_workspace": acctSetBool},
	"api": {
		"accepted_api_agreement": acctSetBool, "api_password_access_end_users": acctSetBool,
		"api_token_access": acctSetStringBool,
	},
	"branding": {
		"header_color": acctSetColor, "page_background_color": acctSetColor, "tab_background_color": acctSetColor,
		"text_color": acctSetColor,
	},
	"brands": {
		"default_brand_id": acctSetBrandID, "require_brand_on_new_tickets": acctSetBool,
		"end_user_across_brand_requests": acctSetBool,
	},
	"device_metadata": {"enabled": acctSetBool, "hide_ip": acctSetBool, "hide_location": acctSetBool},
	"localization":    {"time_zone": acctSetTimeZone, "uses_12_hour_clock": acctSetBool},
	"rule": {
		"macro_most_used": acctSetBool, "macro_order": acctSetMacroOrder, "enable_macro_suggestions": acctSetBool,
	},
	"ticket_form": {"ticket_forms_instructions": acctSetInstructions},
	"tickets": {
		"comments_public_by_default": acctSetBool, "is_first_comment_private_enabled": acctSetBool,
		"list_newest_comments_first": acctSetBool, "private_attachments": acctSetBool,
		"email_attachments": acctSetBool, "list_empty_views": acctSetBool, "tagging": acctSetBool,
		"markdown_ticket_comments": acctSetBool, "emoji_autocompletion": acctSetBool,
		"agent_ticket_deletion": acctSetBool, "agent_invitation_enabled": acctSetBool,
		"chat_sla_enablement": acctSetBool, "modern_ticket_reassignment": acctSetBool,
		"show_modern_ticket_reassignment":             acctSetBool,
		"default_solved_ticket_reassignment_strategy": acctSetString,
	},
	"user": {
		"tagging": acctSetBool, "agent_created_welcome_emails": acctSetBool,
		"end_user_phone_number_validation": acctSetBool, "have_gravatars_enabled": acctSetBool,
	},
}

// acctTimeZones maps the Zendesk time zone names the fake knows to IANA
// names.
var acctTimeZones = map[string]string{
	"Eastern Time (US & Canada)":  "America/New_York",
	"Central Time (US & Canada)":  "America/Chicago",
	"Mountain Time (US & Canada)": "America/Denver",
	"Pacific Time (US & Canada)":  "America/Los_Angeles",
	"London":                      "Europe/London",
	"Berlin":                      "Europe/Berlin",
	"Tokyo":                       "Asia/Tokyo",
	"Sydney":                      "Australia/Sydney",
	"UTC":                         "Etc/UTC",
}

var acctColorRE = regexp.MustCompile(`^([0-9A-Fa-f]{3}){1,2}$`)

func (s *Server) acctRegisterSettings() {
	acctAddMissing(s.accounts.settings, Object{
		"active_features": Object{
			"business_hours": false, "customer_satisfaction": false, "satisfaction_prediction": false,
			"organization_access_enabled": true, "user_tagging": true, "ticket_tagging": true,
			"custom_objects_activated": false,
		},
		"agents": Object{"aw_self_serve_migration_enabled": true},
		"branding": Object{
			"header_color": "78A300", "page_background_color": "333333", "tab_background_color": "7FA239",
			"text_color": "FFFFFF", "header_logo_url": nil, "favicon_url": nil,
		},
		"device_metadata": Object{"enabled": true, "hide_ip": false, "hide_location": false},
		"localization":    Object{"uses_12_hour_clock": true},
		"rule": Object{
			"macro_most_used": true, "macro_order": "alphabetical", "enable_macro_suggestions": false,
			"skill_based_filtered_views": []any{}, "using_skill_based_routing": false,
		},
		"ticket_form": Object{
			"ticket_forms_instructions":     "Please choose your issue below",
			"raw_ticket_forms_instructions": "Please choose your issue below",
		},
		"tickets": Object{
			"comments_public_by_default": true, "is_first_comment_private_enabled": true,
			"list_newest_comments_first": true, "collaboration": true, "private_attachments": false,
			"email_attachments": false, "agent_collision": true, "list_empty_views": true,
			"maximum_personal_views_to_list": 8, "tagging": true, "markdown_ticket_comments": false,
			"emoji_autocompletion": true, "agent_ticket_deletion": false, "assign_default_organization": true,
			"agent_invitation_enabled": true, "chat_sla_enablement": false, "modern_ticket_reassignment": false,
			"show_modern_ticket_reassignment": false, "default_solved_ticket_reassignment_strategy": "legacy",
		},
		"user": Object{
			"tagging": true, "agent_created_welcome_emails": true, "end_user_phone_number_validation": false,
			"have_gravatars_enabled": true, "language_selection": true, "time_zone_selection": true,
		},
	})
	s.Handle("PUT /api/v2/account/settings", s.acctUpdateSettings)
}

// acctAddMissing copies the settings of add that dst lacks.
func acctAddMissing(dst, add Object) {
	for group, v := range add {
		vals, _ := v.(map[string]any)
		g, ok := dst[group].(map[string]any)
		if !ok {
			dst[group] = vals
			continue
		}
		for k, val := range vals {
			if _, ok := g[k]; !ok {
				g[k] = val
			}
		}
	}
}

// acctSettingsView is the settings as Zendesk returns them:
// brands.default_brand_id follows the brand marked default, and with the
// SettingsStringBooleans quirk booleans are strings.
func (s *Server) acctSettingsView() Object {
	out := Clone(s.accounts.settings)
	brands, _ := out["brands"].(map[string]any)
	if brands == nil {
		brands = Object{}
		out["brands"] = brands
	}
	brands["default_brand_id"] = nil
	for _, b := range s.Store("brands").All() {
		if Bool(b["default"], false) && !Bool(b["is_deleted"], false) {
			brands["default_brand_id"] = b["id"]
		}
	}
	if s.Quirks.Accounts.SettingsStringBooleans {
		for _, v := range out {
			g, ok := v.(map[string]any)
			if !ok {
				continue
			}
			for k, val := range g {
				if b, ok := val.(bool); ok {
					g[k] = acctBoolString(b)
				}
			}
		}
	}
	return out
}

func acctBoolString(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// acctSettingBool accepts a boolean, or the strings "true" and "false".
func acctSettingBool(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true":
			return true, true
		case "false":
			return false, true
		}
	}
	return false, false
}

// acctUpdateSettings merges the settings sent into the account's. A
// writable setting the account doesn't report is ignored, as Zendesk does
// for features outside the account's plan.
func (s *Server) acctUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	in, ok := body["settings"].(map[string]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter settings is required")
		return
	}
	type change struct {
		group, key string
		val        any
	}
	var changes []change
	errs := map[string]string{}
	defaultBrand := ""
	groups := make([]string, 0, len(in))
	for g := range in {
		groups = append(groups, g)
	}
	sort.Strings(groups)
	for _, group := range groups {
		vals, ok := in[group].(map[string]any)
		if !ok {
			errs[group] = group + ": must be an object"
			continue
		}
		current, _ := s.accounts.settings[group].(map[string]any)
		for key, v := range vals {
			kind, writable := acctWritableSettings[group][key]
			if !writable {
				continue
			}
			if _, reported := current[key]; !reported && kind != acctSetBrandID {
				continue
			}
			name := group + "." + key
			switch kind {
			case acctSetBool, acctSetStringBool:
				b, ok := acctSettingBool(v)
				if !ok {
					errs[name] = name + ": must be true or false"
					continue
				}
				var val any = b
				if kind == acctSetStringBool {
					val = acctBoolString(b)
				}
				changes = append(changes, change{group, key, val})
			case acctSetString, acctSetInstructions:
				str, ok := v.(string)
				if !ok {
					errs[name] = name + ": must be a string"
					continue
				}
				changes = append(changes, change{group, key, str})
				if kind == acctSetInstructions {
					changes = append(changes, change{group, "raw_" + key, str})
				}
			case acctSetColor:
				str, _ := v.(string)
				if !acctColorRE.MatchString(str) {
					errs[name] = name + ": must be a hex color such as 1F73B7"
					continue
				}
				if s.Quirks.Accounts.SettingsColorsUppercased {
					str = strings.ToUpper(str)
				}
				changes = append(changes, change{group, key, str})
			case acctSetMacroOrder:
				str, _ := v.(string)
				if str != "alphabetical" && str != "position" {
					errs[name] = name + ": must be alphabetical or position"
					continue
				}
				changes = append(changes, change{group, key, str})
			case acctSetTimeZone:
				str, _ := v.(string)
				zone, iana := s.acctTimeZone(str)
				if zone == "" {
					errs[name] = name + ": is not a valid time zone"
					continue
				}
				changes = append(changes, change{group, key, zone}, change{group, "iana_time_zone", iana})
			case acctSetBrandID:
				b, ok := s.Store("brands").Get(IDString(v))
				if !ok || Bool(b["is_deleted"], false) || !Bool(b["active"], true) {
					errs[name] = name + ": must be an active brand"
					continue
				}
				defaultBrand = IDString(v)
			}
		}
	}
	if len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	for _, c := range changes {
		g, ok := s.accounts.settings[c.group].(map[string]any)
		if !ok {
			g = Object{}
			s.accounts.settings[c.group] = g
		}
		g[c.key] = c.val
	}
	if defaultBrand != "" {
		for _, b := range s.Store("brands").All() {
			b["default"] = IDString(b["id"]) == defaultBrand
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": s.acctSettingsView()})
}

// acctTimeZone returns the Zendesk name and IANA name of a time zone, or ""
// when the fake doesn't know it. IANA names are accepted with the
// SettingsTimeZoneIANA quirk.
func (s *Server) acctTimeZone(name string) (string, string) {
	if iana, ok := acctTimeZones[name]; ok {
		return name, iana
	}
	if s.Quirks.Accounts.SettingsTimeZoneIANA {
		for zone, iana := range acctTimeZones {
			if iana == name {
				return zone, iana
			}
		}
	}
	return "", ""
}
