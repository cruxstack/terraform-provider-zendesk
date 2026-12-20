// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ruleTimeFields are the time-based condition fields of automations. They
// may only be used in all.
var ruleTimeFields = map[string]bool{
	"NEW": true, "OPEN": true, "PENDING": true, "HOLD": true, "SOLVED": true,
	"assigned_at": true, "updated_at": true, "requester_updated_at": true, "assignee_updated_at": true,
	"due_date": true, "until_due_date": true,
}

// rulePropertyFields are the fields one condition in an automation's all
// must test.
var rulePropertyFields = map[string]bool{
	"status": true, "type": true, "group_id": true, "assignee_id": true, "requester_id": true, "custom_status_id": true,
}

// Messages of Zendesk's automation validation errors.
const (
	RuleAutomationNoTimeCondition     = "Automations must have at least one time-based condition in all conditions"
	RuleAutomationNoPropertyCondition = "Automations must have a condition in all conditions that checks status, type, group, assignee or requester"
	RuleAutomationNotNullified        = "Automations must have a condition that is true only once or an action that nullifies at least one of the conditions"
	RuleAutomationIdentical           = "An active automation with the same conditions and actions already exists"
)

// CloseTicketAutomationTitle is the default automation Zendesk doesn't let
// admins delete.
const CloseTicketAutomationTitle = "Close ticket 4 days after status is set to solved"

// ruleSeedAutomations adds Zendesk's default automations.
func (s *Server) ruleSeedAutomations() {
	s.rules.locked = map[string]bool{}
	now := s.stamp()
	notify := func() []any {
		return []any{Object{"field": "notification_user", "value": []any{
			"requester_id", "[{{ticket.account}}] Pending request: {{ticket.title}}",
			"This is a friendly reminder that we are waiting for your reply.\n\n{{ticket.comments_formatted}}",
		}}}
	}
	seeds := []struct {
		title   string
		active  bool
		locked  bool
		all     []any
		actions []any
	}{
		{CloseTicketAutomationTitle, true, true, []any{
			Object{"field": "status", "operator": "is", "value": "solved"},
			Object{"field": "SOLVED", "operator": "greater_than", "value": "96"},
		}, []any{Object{"field": "status", "value": "closed"}}},
		{"Pending notification 24 hours", false, false, []any{
			Object{"field": "PENDING", "operator": "is", "value": "24"},
			Object{"field": "status", "operator": "is", "value": "pending"},
		}, notify()},
		{"Pending notification 5 days", false, false, []any{
			Object{"field": "PENDING", "operator": "is", "value": "120"},
			Object{"field": "status", "operator": "is", "value": "pending"},
		}, notify()},
	}
	for i, sd := range seeds {
		id := s.NewID()
		s.Store(ruleAutomations).Put(IDString(id), Object{
			"id": id, "title": sd.title, "raw_title": sd.title, "active": sd.active, "default": true,
			"position": int64(i + 1), "conditions": Object{"all": sd.all, "any": []any{}}, "actions": sd.actions,
			"created_at": now, "updated_at": now,
		})
		if sd.locked {
			s.rules.locked[IDString(id)] = true
		}
	}
}

func (s *Server) ruleAutomationOut(a Object) Object {
	out := Clone(a)
	out["url"] = s.URL + "/api/v2/automations/" + IDString(a["id"]) + ".json"
	return out
}

func (s *Server) ruleListAutomations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	all := s.Store(ruleAutomations).All()
	SortBy(all, "position")
	var items []Object
	for _, a := range all {
		if v := q.Get("active"); v != "" && strconv.FormatBool(Bool(a["active"], true)) != v {
			continue
		}
		items = append(items, s.ruleAutomationOut(a))
	}
	s.WriteList(w, r, "automations", items)
}

func (s *Server) ruleGetAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.Store(ruleAutomations).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "automation", s.ruleAutomationOut(a))
}

func (s *Server) ruleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "automation")
	if !ok {
		return
	}
	a := Object{
		"title": "", "raw_title": "", "active": true, "default": false,
		"conditions": Object{"all": []any{}, "any": []any{}}, "actions": []any{},
	}
	id := s.NewID()
	if !s.ruleApplyAutomation(w, IDString(id), a, in, true) {
		return
	}
	a["id"] = id
	a["created_at"], a["updated_at"] = s.stamp(), s.stamp()
	s.Store(ruleAutomations).Put(IDString(id), a)
	WriteItem(w, http.StatusCreated, "automation", s.ruleAutomationOut(a))
}

// ruleUpdateAutomation applies an update. Sending conditions or actions
// replaces both: the one left out is cleared.
func (s *Server) ruleUpdateAutomation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, ok := s.Store(ruleAutomations).Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if s.rules.locked[id] && s.Quirks.Rules.AutomationDefaultsLocked {
		WriteError(w, http.StatusForbidden, "Forbidden", "This default automation can't be changed.")
		return
	}
	in, ok := DecodeItem(w, r, "automation")
	if !ok {
		return
	}
	a := Clone(cur)
	if !s.ruleApplyAutomation(w, id, a, in, false) {
		return
	}
	a["updated_at"] = s.stamp()
	s.Store(ruleAutomations).Put(id, a)
	WriteItem(w, http.StatusOK, "automation", s.ruleAutomationOut(a))
}

func (s *Server) ruleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Store(ruleAutomations).Get(id); !ok {
		WriteNotFound(w)
		return
	}
	if s.rules.locked[id] {
		WriteError(w, http.StatusForbidden, "Forbidden", "This default automation can't be deleted.")
		return
	}
	s.Store(ruleAutomations).Delete(id)
	w.WriteHeader(http.StatusNoContent)
}

// ruleApplyAutomation validates in and applies it to a, the automation with
// id. On failure it writes a 422 and leaves the store as it was.
func (s *Server) ruleApplyAutomation(w http.ResponseWriter, id string, a, in Object, creating bool) bool {
	invalid := func(field, msg string) bool {
		WriteInvalid(w, map[string]string{field: msg})
		return false
	}
	if v, ok := in["title"]; ok || creating {
		raw := Str(v)
		if strings.TrimSpace(raw) == "" {
			return invalid("title", "Title: cannot be blank")
		}
		a["raw_title"] = raw
		a["title"] = ruleDynamicRE.ReplaceAllString(raw, "$1")
	}
	if v, ok := in["active"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return invalid("active", "Active: must be true or false")
		}
		a["active"] = b
	}
	if v, ok := in["position"]; ok && v != nil {
		p, ok := Int(v)
		if !ok {
			return invalid("position", "Position: must be an integer")
		}
		a["position"] = p
	} else if creating {
		var last int64
		for _, o := range s.Store(ruleAutomations).All() {
			if p, _ := Int(o["position"]); p > last {
				last = p
			}
		}
		a["position"] = last + 1
	}

	// Conditions come as a conditions object or, as the docs' examples send
	// them, as top-level all and any.
	conditionsIn, hasConditions := in["conditions"]
	_, hasAll := in["all"]
	_, hasAny := in["any"]
	if !hasConditions && (hasAll || hasAny) {
		conditionsIn, hasConditions = Object{"all": in["all"], "any": in["any"]}, true
	}
	_, hasActions := in["actions"]
	if hasConditions || hasActions {
		norm := func(c map[string]any) { ruleNormalizeValue(c, s.Quirks.Rules.AutomationNumericValues, false) }
		conditions, msg := s.ruleParseConditions(conditionsIn, norm)
		if msg != "" {
			return invalid("conditions", msg)
		}
		actions, msg := s.ruleParseActions(in["actions"], norm)
		if msg != "" {
			return invalid("actions", msg)
		}
		a["conditions"], a["actions"] = conditions, actions
	}

	conditions, _ := a["conditions"].(map[string]any)
	all, anyOf := ruleList(conditions["all"]), ruleList(conditions["any"])
	for _, c := range anyOf {
		if f := Str(c.(map[string]any)["field"]); ruleTimeFields[f] {
			return invalid("conditions", fmt.Sprintf("Conditions: the time-based condition %s can only be used in all conditions", f))
		}
	}
	hasTime, hasProperty := false, false
	for _, c := range all {
		f := Str(c.(map[string]any)["field"])
		hasTime = hasTime || ruleTimeFields[f]
		hasProperty = hasProperty || rulePropertyFields[f]
	}
	actions := ruleList(a["actions"])
	switch {
	case len(actions) == 0:
		return invalid("actions", "Actions: cannot be blank")
	case !hasTime:
		return invalid("base", RuleAutomationNoTimeCondition)
	case !hasProperty:
		return invalid("base", RuleAutomationNoPropertyCondition)
	case !ruleNullifies(all, actions):
		return invalid("base", RuleAutomationNotNullified)
	}
	if Bool(a["active"], true) {
		key := ruleJSONKey(a["conditions"], a["actions"])
		for _, o := range s.Store(ruleAutomations).All() {
			if IDString(o["id"]) != id && Bool(o["active"], true) && ruleJSONKey(o["conditions"], o["actions"]) == key {
				return invalid("base", RuleAutomationIdentical)
			}
		}
	}
	return true
}

func ruleJSONKey(v ...any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ruleNullifies approximates Zendesk's check that an automation runs once
// per ticket: a time-based condition with is, or an action that makes a
// condition in all false.
func ruleNullifies(all, actions []any) bool {
	for _, c := range all {
		cm := c.(map[string]any)
		if op := Str(cm["operator"]); ruleTimeFields[Str(cm["field"])] && (op == "is" || op == "is_business_hours") {
			return true
		}
	}
	for _, c := range all {
		for _, a := range actions {
			if ruleActionNullifies(c.(map[string]any), a.(map[string]any)) {
				return true
			}
		}
	}
	return false
}

func ruleActionNullifies(c, a map[string]any) bool {
	cf, af, op := Str(c["field"]), Str(a["field"]), Str(c["operator"])
	cv, av := ruleScalar(c["value"]), ruleScalar(a["value"])
	if cf == "current_tags" {
		overlap := false
		for _, t := range strings.Fields(cv) {
			for _, u := range strings.Fields(av) {
				overlap = overlap || t == u
			}
		}
		switch {
		case op == "not_includes" && (af == "current_tags" || af == "set_tags"):
			return overlap
		case op == "includes" && af == "remove_tags":
			return overlap
		case op == "includes" && af == "set_tags":
			return !overlap
		}
		return false
	}
	if cf != af {
		return false
	}
	switch op {
	case "is":
		return av != cv
	case "is_not":
		return av == cv
	}
	return true
}

// ruleScalar returns a stored value as text.
func ruleScalar(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// ruleParseConditions validates and normalizes {all, any}.
func (s *Server) ruleParseConditions(v any, norm func(map[string]any)) (Object, string) {
	out := Object{"all": []any{}, "any": []any{}}
	if v == nil {
		return out, ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, "Conditions: must be an object with all and any"
	}
	for _, key := range []string{"all", "any"} {
		if m[key] == nil {
			continue
		}
		items, msg := s.ruleParseItems(m[key], "Conditions", norm)
		if msg != "" {
			return nil, msg
		}
		out[key] = items
	}
	return out, ""
}

// ruleParseActions validates and normalizes an actions array.
func (s *Server) ruleParseActions(v any, norm func(map[string]any)) ([]any, string) {
	if v == nil {
		return []any{}, ""
	}
	return s.ruleParseItems(v, "Actions", norm)
}

func (s *Server) ruleParseItems(v any, what string, norm func(map[string]any)) ([]any, string) {
	list, ok := v.([]any)
	if !ok {
		return nil, what + ": must be an array"
	}
	out := make([]any, 0, len(list))
	for _, it := range list {
		c, ok := it.(map[string]any)
		if !ok {
			return nil, what + ": each item must be an object"
		}
		if msg := s.ruleCheckItem(c); msg != "" {
			return nil, msg
		}
		norm(c)
		out = append(out, c)
	}
	return out, ""
}

// ruleNormalizeValue stores a string value as a number or a boolean when
// the quirks say Zendesk does. Webhook actions are left as sent.
func ruleNormalizeValue(c map[string]any, numeric, booleans bool) {
	str, ok := c["value"].(string)
	if !ok || Str(c["field"]) == "notification_webhook" {
		return
	}
	switch {
	case numeric && ruleNumberRE.MatchString(str):
		c["value"] = json.Number(str)
	case booleans && (str == "true" || str == "false"):
		c["value"] = str == "true"
	}
}
