// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// ruleNotMacroActions are trigger and automation actions macros can't use.
var ruleNotMacroActions = map[string]bool{
	"notification_user": true, "notification_group": true, "notification_target": true,
	"notification_webhook": true, "tweet_requester": true, "satisfaction_score": true,
}

// ruleSeedMacros adds two of Zendesk's standard macros.
func (s *Server) ruleSeedMacros() {
	now := s.stamp()
	seeds := []struct {
		title   string
		actions []any
	}{
		{"Customer not responding", []any{
			Object{"field": "status", "value": "pending"},
			Object{"field": "comment_value", "value": "Hello {{ticket.requester.first_name}}. We haven't heard back " +
				"from you about this request yet. Please respond as soon as possible."},
		}},
		{"Take it!", []any{Object{"field": "assignee_id", "value": "current_user"}}},
	}
	for i, sd := range seeds {
		id := s.NewID()
		s.Store(ruleMacros).Put(IDString(id), Object{
			"id": id, "title": sd.title, "raw_title": sd.title, "description": nil, "active": true, "default": false,
			"position": int64(i + 1), "restriction": nil, "actions": sd.actions, "created_at": now, "updated_at": now,
		})
	}
}

func (s *Server) ruleMacroOut(m Object, inList bool) Object {
	out := Clone(m)
	out["url"] = s.URL + "/api/v2/macros/" + IDString(m["id"]) + ".json"
	q := s.Quirks.Rules
	switch r, _ := out["restriction"].(map[string]any); {
	case r == nil && q.MacroRestrictionEmptyObject:
		out["restriction"] = Object{}
	case r != nil && q.MacroRestrictionSingleID && len(ruleList(r["ids"])) == 1:
		delete(r, "ids")
	}
	if inList && q.MacroListOmitsActions {
		out["actions"] = []any{}
	}
	return out
}

// ruleListMacros lists every macro, active and inactive, alphabetically.
func (s *Server) ruleListMacros(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	all := s.Store(ruleMacros).All()
	sort.SliceStable(all, func(i, j int) bool {
		a, b := strings.ToLower(Str(all[i]["title"])), strings.ToLower(Str(all[j]["title"]))
		if a != b {
			return a < b
		}
		x, _ := Int(all[i]["id"])
		y, _ := Int(all[j]["id"])
		return x < y
	})
	var items []Object
	for _, m := range all {
		if v := q.Get("active"); v != "" && strconv.FormatBool(Bool(m["active"], true)) != v {
			continue
		}
		items = append(items, s.ruleMacroOut(m, true))
	}
	s.WriteList(w, r, "macros", items)
}

func (s *Server) ruleGetMacro(w http.ResponseWriter, r *http.Request) {
	m, ok := s.Store(ruleMacros).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "macro", s.ruleMacroOut(m, false))
}

func (s *Server) ruleCreateMacro(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "macro")
	if !ok {
		return
	}
	m := Object{
		"title": "", "raw_title": "", "description": nil, "active": true, "default": false,
		"restriction": nil, "actions": []any{},
	}
	if !s.ruleApplyMacro(w, m, in, true) {
		return
	}
	m["id"] = s.NewID()
	m["created_at"], m["updated_at"] = s.stamp(), s.stamp()
	s.Store(ruleMacros).Put(IDString(m["id"]), m)
	WriteItem(w, http.StatusCreated, "macro", s.ruleMacroOut(m, false))
}

func (s *Server) ruleUpdateMacro(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, ok := s.Store(ruleMacros).Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "macro")
	if !ok {
		return
	}
	m := Clone(cur)
	if !s.ruleApplyMacro(w, m, in, false) {
		return
	}
	m["updated_at"] = s.stamp()
	s.Store(ruleMacros).Put(id, m)
	WriteItem(w, http.StatusOK, "macro", s.ruleMacroOut(m, false))
}

func (s *Server) ruleDeleteMacro(w http.ResponseWriter, r *http.Request) {
	if !s.Store(ruleMacros).Delete(r.PathValue("id")) {
		WriteNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ruleApplyMacro validates in and applies it to m. On failure it writes a
// 422 and leaves the store as it was. Actions sent replace all actions.
func (s *Server) ruleApplyMacro(w http.ResponseWriter, m, in Object, creating bool) bool {
	invalid := func(field, msg string) bool {
		WriteInvalid(w, map[string]string{field: msg})
		return false
	}
	q := s.Quirks.Rules
	if v, ok := in["title"]; ok || creating {
		raw := Str(v)
		if rt := Str(in["raw_title"]); rt != "" {
			raw = rt
		}
		if strings.TrimSpace(raw) == "" {
			return invalid("title", "Title: cannot be blank")
		}
		m["raw_title"] = raw
		m["title"] = ruleDynamicRE.ReplaceAllString(raw, "$1")
	}
	if v, ok := in["description"]; ok {
		switch d := v.(type) {
		case nil:
			m["description"] = nil
		case string:
			if d == "" && q.MacroEmptyDescriptionNull {
				m["description"] = nil
			} else {
				m["description"] = d
			}
		default:
			return invalid("description", "Description: must be a string")
		}
	}
	if v, ok := in["active"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return invalid("active", "Active: must be true or false")
		}
		m["active"] = b
	}
	if v, ok := in["position"]; ok && v != nil {
		p, ok := Int(v)
		if !ok {
			return invalid("position", "Position: must be an integer")
		}
		m["position"] = p
	} else if creating {
		m["position"] = int64(s.Store(ruleMacros).Len() + 1)
	}
	if v, ok := in["actions"]; ok {
		actions, msg := s.ruleParseActions(v, func(c map[string]any) { ruleNormalizeValue(c, false, q.MacroBooleanValues) })
		if msg != "" {
			return invalid("actions", msg)
		}
		for _, a := range actions {
			if f := Str(a.(map[string]any)["field"]); ruleNotMacroActions[f] {
				return invalid("actions", "Actions: "+f+" is not available in macros")
			}
		}
		m["actions"] = actions
	}
	if len(ruleList(m["actions"])) == 0 {
		return invalid("actions", "Actions: cannot be blank")
	}
	if v, ok := in["restriction"]; ok {
		r, msg := s.ruleMacroRestriction(v)
		if msg != "" {
			return invalid("restriction", msg)
		}
		m["restriction"] = r
	}
	return true
}

// ruleMacroRestriction validates a restriction and returns it as stored:
// nil, {type: Group, id: first, ids} or {type: User, id}.
func (s *Server) ruleMacroRestriction(v any) (any, string) {
	if v == nil {
		return nil, ""
	}
	r, ok := v.(map[string]any)
	if !ok {
		return nil, "Restriction: must be an object"
	}
	switch Str(r["type"]) {
	case "Group":
		raw := ruleList(r["ids"])
		if len(raw) == 0 && r["id"] != nil {
			raw = []any{r["id"]}
		}
		if len(raw) == 0 {
			return nil, "Restriction: a group restriction needs ids"
		}
		ids := make([]any, 0, len(raw))
		for _, it := range raw {
			n, ok := Int(it)
			g, found := s.Store("groups").Get(IDString(n))
			if !ok || !found || Bool(g["deleted"], false) {
				return nil, "Restriction: group " + ruleScalar(it) + " doesn't exist"
			}
			ids = append(ids, n)
		}
		return Object{"type": "Group", "id": ids[0], "ids": ids}, ""
	case "User":
		n, ok := Int(r["id"])
		if _, found := s.Store("users").Get(IDString(n)); !ok || !found {
			return nil, "Restriction: user " + ruleScalar(r["id"]) + " doesn't exist"
		}
		return Object{"type": "User", "id": n}, ""
	}
	return nil, "Restriction: type must be Group or User"
}
