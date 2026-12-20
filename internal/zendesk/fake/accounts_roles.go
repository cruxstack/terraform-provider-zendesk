// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"slices"
	"strings"
)

// acctRoleEnums are the string permissions of a custom role and their
// allowed values.
var acctRoleEnums = map[string][]string{
	"actions_access":            {"none", "workflows_and_zendesk", "all"},
	"capacity_rules_access":     {"none", "all", "view-and-assign"},
	"change_management_access":  {"none", "view", "full"},
	"end_user_list_access":      {"full", "none"},
	"end_user_profile_access":   {"edit", "edit-within-org", "full", "readonly"},
	"explore_access":            {"edit", "full", "none", "readonly"},
	"groups_ticket_access":      {"all", "within-groups", "selected-groups"},
	"brands_ticket_access":      {"all", "within-brands", "selected-brands"},
	"forum_access":              {"edit-topics", "full", "readonly"},
	"macro_access":              {"full", "manage-group", "manage-personal", "readonly"},
	"manage_deletion_schedules": {"all", "readonly", "none"},
	"manage_brands":             {"all", "member", "none"},
	"manage_roles":              {"all-except-self", "none"},
	"manage_team_members":       {"all-with-self-restriction", "readonly", "none"},
	"report_access":             {"full", "none", "readonly"},
	"ticket_access": {
		"all", "assigned-only", "within-groups", "within-groups-and-public-groups", "within-organization",
	},
	"ticket_comment_access": {"public", "none"},
	"user_view_access":      {"full", "manage-group", "manage-personal", "none", "readonly"},
	"view_access":           {"full", "manage-group", "manage-personal", "playonly", "readonly"},
}

// acctRoleBools are the boolean permissions of a custom role.
var acctRoleBools = []string{
	"assign_agent_statuses", "assign_tickets_to_any_brand", "assign_tickets_to_any_group", "delete_brands",
	"export_views", "execute_it_asset_management_actions", "forum_access_restricted_content",
	"it_asset_management_access", "manage_api_credentials", "manage_approval_requests", "manage_automations",
	"manage_business_rules", "manage_change_management_configuration", "manage_contextual_workspaces",
	"manage_dynamic_content", "manage_end_user_settings", "manage_it_asset_configuration",
	"manage_extensions_and_channels", "manage_facebook", "manage_group_memberships", "manage_groups",
	"manage_ip_bans", "manage_malicious_attachments", "manage_organization_fields", "manage_support_apps",
	"manage_organizations", "manage_skills", "manage_slas", "manage_suspended_tickets", "manage_ticket_fields",
	"manage_ticket_forms", "manage_ticket_settings", "manage_triggers", "manage_user_fields",
	"manage_user_own_contacts", "manage_user_own_forwarding_numbers", "manage_user_own_photo",
	"manage_macro_content_suggestions", "organization_editing", "read_macro_content_suggestions",
	"side_conversation_create", "ticket_deletion", "ticket_editing", "ticket_merge", "ticket_redaction",
	"ticket_tag_editing", "twitter_search_access", "update_user_own_alias", "update_user_own_name",
	"update_user_own_signature", "view_reduced_count", "view_deleted_tickets", "view_filter_tickets",
	"voice_access", "voice_dashboard_access", "view_audit_logs", "view_access_logs", "mask_end_user_name",
	"mask_end_user_email", "mask_end_user_phone", "use_conversational_assistance",
}

// acctRoleReadOnly are permissions Zendesk derives; writes to them are
// ignored.
var acctRoleReadOnly = []string{"chat_access", "group_access", "light_agent", "moderate_forums", "organization_notes_editing"}

// acctRoleScopes are the scopes a role can have on a custom object.
var acctRoleScopes = []string{"read", "update", "delete", "create"}

// acctRoleDefaults is the configuration of a new custom role: a staff-like
// role.
func acctRoleDefaults() Object {
	conf := Object{"custom_objects": Object{}}
	for _, k := range acctRoleBools {
		conf[k] = false
	}
	for _, k := range acctRoleReadOnly {
		conf[k] = false
	}
	for _, k := range []string{
		"ticket_editing", "ticket_tag_editing", "side_conversation_create", "view_filter_tickets",
		"manage_user_own_contacts", "manage_user_own_photo", "update_user_own_name", "update_user_own_signature",
	} {
		conf[k] = true
	}
	for k, v := range map[string]string{
		"actions_access": "none", "capacity_rules_access": "none", "change_management_access": "none",
		"end_user_list_access": "full", "end_user_profile_access": "readonly", "explore_access": "readonly",
		"groups_ticket_access": "within-groups", "brands_ticket_access": "all", "forum_access": "readonly",
		"macro_access": "manage-personal", "manage_deletion_schedules": "none", "manage_brands": "none",
		"manage_roles": "none", "manage_team_members": "none", "report_access": "readonly",
		"ticket_access": "within-groups", "ticket_comment_access": "public", "user_view_access": "readonly",
		"view_access": "manage-personal",
	} {
		conf[k] = v
	}
	return conf
}

func (s *Server) acctRegisterRoles() {
	s.Handle("POST /api/v2/custom_roles", s.acctCreateRole)
	s.Handle("PUT /api/v2/custom_roles/{id}", s.acctUpdateRole)
	s.Handle("DELETE /api/v2/custom_roles/{id}", s.acctDeleteRole)
}

// acctValidateRoleConfig returns an error message for an invalid
// configuration, or "".
func acctValidateRoleConfig(conf map[string]any) string {
	for k, v := range conf {
		if allowed, ok := acctRoleEnums[k]; ok {
			if str, ok := v.(string); !ok || !slices.Contains(allowed, str) {
				return "Configuration: " + k + " must be one of " + strings.Join(allowed, ", ")
			}
			continue
		}
		if slices.Contains(acctRoleBools, k) {
			if _, ok := v.(bool); !ok {
				return "Configuration: " + k + " must be true or false"
			}
			continue
		}
		if k != "custom_objects" {
			continue
		}
		objs, ok := v.(map[string]any)
		if !ok {
			return "Configuration: custom_objects must be an object"
		}
		for key, o := range objs {
			perm, _ := o.(map[string]any)
			scopes, ok := perm["scopes"].([]any)
			if !ok {
				return "Configuration: custom_objects." + key + " needs scopes"
			}
			hasRead := false
			for _, sc := range scopes {
				str, _ := sc.(string)
				if !slices.Contains(acctRoleScopes, str) {
					return "Configuration: custom_objects." + key + " has an invalid scope"
				}
				hasRead = hasRead || str == "read"
			}
			if len(scopes) > 0 && !hasRead {
				return "Configuration: custom_objects." + key + " needs the read scope"
			}
		}
	}
	return ""
}

// acctApplyRoleConfig writes the configuration sent onto the role. By
// default the permissions sent are merged; with RoleConfigurationReplaced
// the writable permissions left out are reset to their defaults.
func (s *Server) acctApplyRoleConfig(role Object, in map[string]any) {
	current, _ := role["configuration"].(map[string]any)
	if current == nil {
		current = Object{}
	}
	next := current
	if s.Quirks.Accounts.RoleConfigurationReplaced {
		next = acctRoleDefaults()
		for _, k := range acctRoleReadOnly {
			if v, ok := current[k]; ok {
				next[k] = v
			}
		}
	}
	for k, v := range in {
		if slices.Contains(acctRoleReadOnly, k) {
			continue
		}
		next[k] = v
	}
	role["configuration"] = next
}

// acctRoleNameTaken reports whether another role has name, ignoring case.
func (s *Server) acctRoleNameTaken(name, self string) bool {
	if s.Quirks.Accounts.RoleDuplicateNames {
		return false
	}
	for _, r := range s.Store("custom_roles").All() {
		if IDString(r["id"]) != self && strings.EqualFold(Str(r["name"]), name) {
			return true
		}
	}
	return false
}

func (s *Server) acctCreateRole(w http.ResponseWriter, r *http.Request) {
	if s.Quirks.Accounts.NoCustomRoles || !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	in, ok := DecodeItem(w, r, "custom_role")
	if !ok {
		return
	}
	name := strings.TrimSpace(Str(in["name"]))
	switch {
	case name == "":
		WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
		return
	case s.acctRoleNameTaken(name, ""):
		WriteInvalid(w, map[string]string{"name": "Name: has already been taken"})
		return
	}
	conf, _ := in["configuration"].(map[string]any)
	if msg := acctValidateRoleConfig(conf); msg != "" {
		WriteInvalid(w, map[string]string{"configuration": msg})
		return
	}
	id := s.NewID()
	role := Object{
		"id": id, "name": name, "description": "", "role_type": 0, "configuration": acctRoleDefaults(),
		"created_at": s.stamp(), "updated_at": s.stamp(),
	}
	if d, ok := in["description"].(string); ok {
		role["description"] = d
	}
	for k, v := range conf {
		if !slices.Contains(acctRoleReadOnly, k) {
			role["configuration"].(map[string]any)[k] = v
		}
	}
	s.Store("custom_roles").Put(IDString(id), role)
	WriteItem(w, http.StatusOK, "custom_role", s.acctRoleView(role))
}

func (s *Server) acctUpdateRole(w http.ResponseWriter, r *http.Request) {
	if s.Quirks.Accounts.NoCustomRoles || !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	role, ok := s.Store("custom_roles").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	if n, _ := Int(role["role_type"]); n != 0 {
		WriteError(w, http.StatusForbidden, "Forbidden", "System roles can't be changed")
		return
	}
	in, ok := DecodeItem(w, r, "custom_role")
	if !ok {
		return
	}
	if v, ok := in["name"]; ok {
		name := strings.TrimSpace(Str(v))
		switch {
		case name == "":
			WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
			return
		case s.acctRoleNameTaken(name, IDString(role["id"])):
			WriteInvalid(w, map[string]string{"name": "Name: has already been taken"})
			return
		}
	}
	conf, hasConf := in["configuration"].(map[string]any)
	if msg := acctValidateRoleConfig(conf); msg != "" {
		WriteInvalid(w, map[string]string{"configuration": msg})
		return
	}
	if v, ok := in["name"]; ok {
		role["name"] = strings.TrimSpace(Str(v))
	}
	if d, ok := in["description"].(string); ok {
		role["description"] = d
	}
	if hasConf {
		s.acctApplyRoleConfig(role, conf)
	}
	role["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "custom_role", s.acctRoleView(role))
}

func (s *Server) acctDeleteRole(w http.ResponseWriter, r *http.Request) {
	if s.Quirks.Accounts.NoCustomRoles || !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	id := r.PathValue("id")
	role, ok := s.Store("custom_roles").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if n, _ := Int(role["role_type"]); n != 0 {
		WriteError(w, http.StatusForbidden, "Forbidden", "System roles can't be deleted")
		return
	}
	var members []Object
	for _, u := range s.Store("users").All() {
		if Bool(u["active"], true) && IDString(u["custom_role_id"]) == id {
			members = append(members, u)
		}
	}
	if len(members) > 0 && !s.Quirks.Accounts.RoleDeleteWithMembers {
		WriteInvalid(w, map[string]string{"base": "The role can't be deleted while agents are assigned to it"})
		return
	}
	for _, u := range members {
		u["custom_role_id"] = nil
	}
	s.Store("custom_roles").Delete(id)
	w.WriteHeader(http.StatusNoContent)
}
