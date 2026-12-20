// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	ruleCustomFieldRE = regexp.MustCompile(`^custom_fields_([0-9]+)$`)
	ruleNumberRE      = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	ruleDynamicRE     = regexp.MustCompile(`\{\{dc\.([A-Za-z0-9_]+)\}\}`)
)

// Trigger categories.

func (s *Server) ruleCategoriesOff(w http.ResponseWriter) bool {
	if !s.Quirks.Rules.CategoriesDisabled {
		return false
	}
	ruleWriteErrors(w, http.StatusForbidden, "TriggerCategoriesNotEnabled",
		"Ticket trigger categories are not enabled for your account", "")
	return true
}

func ruleCategoryNotFound(w http.ResponseWriter) {
	ruleWriteErrors(w, http.StatusNotFound, "TriggerCategoryNotFound",
		"Category can’t be found. Check the ID and try again.", "")
}

func (s *Server) ruleListCategories(w http.ResponseWriter, r *http.Request) {
	if s.ruleCategoriesOff(w) {
		return
	}
	s.WriteCursorList(w, r, "trigger_categories", s.ruleSortedCategories())
}

func (s *Server) ruleGetCategory(w http.ResponseWriter, r *http.Request) {
	if s.ruleCategoriesOff(w) {
		return
	}
	c, ok := s.Store(ruleCategories).Get(r.PathValue("id"))
	if !ok {
		ruleCategoryNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "trigger_category", c)
}

func (s *Server) ruleCreateCategory(w http.ResponseWriter, r *http.Request) {
	if s.ruleCategoriesOff(w) {
		return
	}
	in, ok := DecodeItem(w, r, "trigger_category")
	if !ok {
		return
	}
	name := Str(in["name"])
	if strings.TrimSpace(name) == "" {
		ruleWriteErrors(w, http.StatusBadRequest, "InvalidTriggerCategory", "Name cannot be blank", "")
		return
	}
	limit := s.Quirks.Rules.CategoryLimit
	if limit == 0 {
		limit = 500
	}
	if s.Store(ruleCategories).Len() >= limit {
		ruleWriteErrors(w, http.StatusForbidden, "ProductLimitExceeded",
			fmt.Sprintf("Your account has reached the limit of %d ticket trigger categories.", limit), "")
		return
	}
	var pos int64
	for _, c := range s.Store(ruleCategories).All() {
		if p, _ := Int(c["position"]); p+1 > pos {
			pos = p + 1
		}
	}
	if v, ok := in["position"]; ok && v != nil {
		p, ok := Int(v)
		if !ok {
			ruleWriteErrors(w, http.StatusBadRequest, "InvalidTriggerCategory", "Position must be an integer", "")
			return
		}
		pos = p
	}
	id := IDString(s.NewID())
	now := s.stamp()
	c := Object{"id": id, "name": name, "position": pos, "created_at": now, "updated_at": now}
	s.Store(ruleCategories).Put(id, c)
	// Zendesk documents 200, not 201, for this create.
	WriteItem(w, http.StatusOK, "trigger_category", c)
}

func (s *Server) rulePatchCategory(w http.ResponseWriter, r *http.Request) {
	if s.ruleCategoriesOff(w) {
		return
	}
	c, ok := s.Store(ruleCategories).Get(r.PathValue("id"))
	if !ok {
		ruleCategoryNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "trigger_category")
	if !ok {
		return
	}
	if v, ok := in["name"]; ok && strings.TrimSpace(Str(v)) == "" {
		ruleWriteErrors(w, http.StatusBadRequest, "InvalidTriggerCategory", "Name cannot be blank", "")
		return
	}
	var pos int64
	if v, ok := in["position"]; ok {
		p, ok := Int(v)
		if !ok {
			ruleWriteErrors(w, http.StatusBadRequest, "InvalidTriggerCategory", "Position must be an integer", "")
			return
		}
		pos = p
	}
	if v, ok := in["name"]; ok {
		c["name"] = Str(v)
	}
	if _, ok := in["position"]; ok {
		c["position"] = pos
	}
	c["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "trigger_category", c)
}

// ruleDeleteCategory refuses while active triggers are in the category.
// Its inactive triggers are deleted, or moved by a quirk.
func (s *Server) ruleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	if s.ruleCategoriesOff(w) {
		return
	}
	id := r.PathValue("id")
	if _, ok := s.Store(ruleCategories).Get(id); !ok {
		ruleCategoryNotFound(w)
		return
	}
	var inactive []Object
	for _, t := range s.Store(ruleTriggers).All() {
		if IDString(t["category_id"]) != id {
			continue
		}
		if Bool(t["active"], true) {
			ruleWriteErrors(w, http.StatusBadRequest, "TriggerCategoryNotEmpty",
				"A category with active ticket triggers cannot be deleted.", "")
			return
		}
		inactive = append(inactive, t)
	}
	s.Store(ruleCategories).Delete(id)
	target := ""
	if cats := s.ruleSortedCategories(); s.Quirks.Rules.CategoryDeleteMovesInactive && len(cats) > 0 {
		target = IDString(cats[0]["id"])
	}
	for _, t := range inactive {
		if target == "" {
			s.ruleRemoveTrigger(t)
			continue
		}
		t["category_id"] = target
		s.ruleMovedTrigger(t)
		t["updated_at"] = s.stamp()
	}
	w.WriteHeader(http.StatusNoContent)
}

// Triggers.

// ruleScope returns the triggers t is positioned among, other than t, by
// position: its category's, or all of them with global positions.
func (s *Server) ruleScope(t Object) []Object {
	id, cat := IDString(t["id"]), IDString(t["category_id"])
	var out []Object
	for _, o := range s.Store(ruleTriggers).All() {
		if IDString(o["id"]) == id {
			continue
		}
		if !s.Quirks.Rules.TriggerPositionsGlobal && IDString(o["category_id"]) != cat {
			continue
		}
		out = append(out, o)
	}
	SortBy(out, "position")
	return out
}

// ruleAppendTrigger puts t last in its scope.
func (s *Server) ruleAppendTrigger(t Object) {
	var last int64
	for _, o := range s.ruleScope(t) {
		if p, _ := Int(o["position"]); p > last {
			last = p
		}
	}
	t["position"] = last + 1
}

// rulePlaceTrigger sets a written position: literally, or by moving t
// there and renumbering its scope.
func (s *Server) rulePlaceTrigger(t Object, pos int64) {
	if !s.Quirks.Rules.TriggerPositionsInserted {
		t["position"] = pos
		return
	}
	others := s.ruleScope(t)
	i := min(max(int(pos)-1, 0), len(others))
	list := make([]Object, 0, len(others)+1)
	list = append(list, others[:i]...)
	list = append(list, t)
	list = append(list, others[i:]...)
	ruleRenumber(list)
}

// ruleMovedTrigger positions t after a category change: last in the new
// category, or where it was with global positions.
func (s *Server) ruleMovedTrigger(t Object) {
	if !s.Quirks.Rules.TriggerPositionsGlobal {
		s.ruleAppendTrigger(t)
	}
}

func (s *Server) ruleRemoveTrigger(t Object) {
	s.Store(ruleTriggers).Delete(IDString(t["id"]))
	if s.Quirks.Rules.TriggerPositionsInserted {
		ruleRenumber(s.ruleScope(t))
	}
}

func ruleRenumber(list []Object) {
	for i, o := range list {
		o["position"] = int64(i + 1)
	}
}

// ruleSortedTriggers returns triggers in firing order.
func (s *Server) ruleSortedTriggers() []Object {
	catPos := map[string]int64{}
	for _, c := range s.Store(ruleCategories).All() {
		catPos[IDString(c["id"])], _ = Int(c["position"])
	}
	rank := func(t Object) int64 {
		if s.Quirks.Rules.TriggerPositionsGlobal {
			return 0
		}
		if p, ok := catPos[IDString(t["category_id"])]; ok {
			return p
		}
		return math.MaxInt64
	}
	items := s.Store(ruleTriggers).All()
	SortBy(items, "position")
	sort.SliceStable(items, func(i, j int) bool { return rank(items[i]) < rank(items[j]) })
	return items
}

func (s *Server) ruleTriggerOut(t Object, inList bool) Object {
	out := Clone(t)
	out["url"] = s.URL + "/api/v2/triggers/" + IDString(t["id"]) + ".json"
	if inList && s.Quirks.Rules.TriggerListOmitsCategoryID {
		delete(out, "category_id")
	}
	return out
}

func (s *Server) ruleListTriggers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var items []Object
	for _, t := range s.ruleSortedTriggers() {
		if v := q.Get("active"); v != "" && strconv.FormatBool(Bool(t["active"], true)) != v {
			continue
		}
		if v := q.Get("category_id"); v != "" && IDString(t["category_id"]) != v {
			continue
		}
		items = append(items, s.ruleTriggerOut(t, true))
	}
	s.WriteList(w, r, "triggers", items)
}

func (s *Server) ruleGetTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.Store(ruleTriggers).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "trigger", s.ruleTriggerOut(t, false))
}

func (s *Server) ruleCreateTrigger(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "trigger")
	if !ok {
		return
	}
	t := Object{
		"title": "", "raw_title": "", "description": "", "active": true, "default": false,
		"category_id": nil, "conditions": Object{"all": []any{}, "any": []any{}}, "actions": []any{},
	}
	if !s.ruleApplyTrigger(w, t, in, true) {
		return
	}
	t["id"] = s.NewID()
	t["created_at"], t["updated_at"] = s.stamp(), s.stamp()
	s.Store(ruleTriggers).Put(IDString(t["id"]), t)
	WriteItem(w, http.StatusCreated, "trigger", s.ruleTriggerOut(t, false))
}

// ruleUpdateTrigger applies an update. Sending conditions or actions
// replaces both: the one left out is cleared.
func (s *Server) ruleUpdateTrigger(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, ok := s.Store(ruleTriggers).Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "trigger")
	if !ok {
		return
	}
	t := Clone(cur)
	if !s.ruleApplyTrigger(w, t, in, false) {
		return
	}
	t["updated_at"] = s.stamp()
	s.Store(ruleTriggers).Put(id, t)
	WriteItem(w, http.StatusOK, "trigger", s.ruleTriggerOut(t, false))
}

func (s *Server) ruleDeleteTrigger(w http.ResponseWriter, r *http.Request) {
	t, ok := s.Store(ruleTriggers).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	s.ruleRemoveTrigger(t)
	w.WriteHeader(http.StatusNoContent)
}

// ruleApplyTrigger validates in and applies it to t. On failure it writes
// a 422 and leaves the store as it was.
func (s *Server) ruleApplyTrigger(w http.ResponseWriter, t, in Object, creating bool) bool {
	invalid := func(field, msg string) bool {
		WriteInvalid(w, map[string]string{field: msg})
		return false
	}
	if v, ok := in["title"]; ok || creating {
		raw := Str(v)
		if rt := Str(in["raw_title"]); rt != "" {
			raw = rt
		}
		if strings.TrimSpace(raw) == "" {
			return invalid("title", "Title: cannot be blank")
		}
		t["raw_title"] = raw
		t["title"] = ruleDynamicRE.ReplaceAllString(raw, "$1")
	}
	if v, ok := in["description"]; ok {
		t["description"] = Str(v)
	}
	if v, ok := in["active"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return invalid("active", "Active: must be true or false")
		}
		t["active"] = b
	}
	_, hasConditions := in["conditions"]
	_, hasActions := in["actions"]
	if hasConditions || hasActions {
		conditions, msg := s.ruleConditionsIn(in["conditions"])
		if msg != "" {
			return invalid("conditions", msg)
		}
		actions, msg := s.ruleActionsIn(in["actions"])
		if msg != "" {
			return invalid("actions", msg)
		}
		t["conditions"], t["actions"] = conditions, actions
	}
	if len(ruleList(t["actions"])) == 0 {
		return invalid("actions", "Actions: cannot be blank")
	}

	oldCategory := IDString(t["category_id"])
	if v, ok := in["category_id"]; ok && IDString(v) != "" {
		cid := IDString(v)
		if s.Quirks.Rules.CategoriesDisabled {
			return invalid("category_id", "Trigger categories are not enabled")
		}
		if _, ok := s.Store(ruleCategories).Get(cid); !ok {
			return invalid("category_id", "Category "+cid+" doesn't exist")
		}
		t["category_id"] = cid
	} else if creating && !s.Quirks.Rules.CategoriesDisabled {
		if cats := s.ruleSortedCategories(); len(cats) > 0 {
			t["category_id"] = IDString(cats[0]["id"])
		}
	}
	var pos int64
	v, hasPosition := in["position"]
	if hasPosition && v != nil {
		p, ok := Int(v)
		if !ok {
			return invalid("position", "Position: must be an integer")
		}
		pos = p
	}

	switch {
	case hasPosition && v != nil:
		s.rulePlaceTrigger(t, pos)
	case creating:
		s.ruleAppendTrigger(t)
	case IDString(t["category_id"]) != oldCategory:
		s.ruleMovedTrigger(t)
	}
	return true
}

func (s *Server) ruleConditionsIn(v any) (Object, string) {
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
		list, ok := m[key].([]any)
		if !ok {
			return nil, "Conditions: " + key + " must be an array"
		}
		items := make([]any, 0, len(list))
		for _, it := range list {
			c, ok := it.(map[string]any)
			if !ok {
				return nil, "Conditions: each condition must be an object"
			}
			if msg := s.ruleCheckItem(c); msg != "" {
				return nil, msg
			}
			s.ruleNormalize(c)
			items = append(items, c)
		}
		out[key] = items
	}
	return out, ""
}

func (s *Server) ruleActionsIn(v any) ([]any, string) {
	if v == nil {
		return []any{}, ""
	}
	list, ok := v.([]any)
	if !ok {
		return nil, "Actions: must be an array"
	}
	out := make([]any, 0, len(list))
	for _, it := range list {
		a, ok := it.(map[string]any)
		if !ok {
			return nil, "Actions: each action must be an object"
		}
		if msg := s.ruleCheckItem(a); msg != "" {
			return nil, msg
		}
		s.ruleNormalize(a)
		out = append(out, a)
	}
	return out, ""
}

// ruleCheckItem validates a condition's or action's field and the objects
// it references.
func (s *Server) ruleCheckItem(c map[string]any) string {
	field := Str(c["field"])
	if field == "" {
		return "Field: cannot be blank"
	}
	if m := ruleCustomFieldRE.FindStringSubmatch(field); m != nil {
		if _, ok := s.Store("ticket_fields").Get(m[1]); !ok {
			return "Ticket field " + m[1] + " doesn't exist"
		}
	}
	switch field {
	case "group_id":
		if g := IDString(c["value"]); ruleNumberRE.MatchString(g) {
			if grp, ok := s.Store("groups").Get(g); !ok || Bool(grp["deleted"], false) {
				return "Group " + g + " doesn't exist"
			}
		}
	case "notification_webhook":
		v := ruleList(c["value"])
		if len(v) != 2 {
			return "notification_webhook takes [webhook_id, body]"
		}
		id := Str(v[0])
		hook, ok := s.Store(ruleWebhooks).Get(id)
		if !ok {
			return "Webhook " + id + " doesn't exist"
		}
		subscribed := false
		for _, sub := range ruleList(hook["subscriptions"]) {
			subscribed = subscribed || Str(sub) == ruleTriggerSubscription
		}
		if !subscribed {
			return "Webhook " + id + " isn't subscribed to conditional_ticket_events"
		}
	}
	return ""
}

// ruleNormalize stores a value the way the quirks say Zendesk does.
func (s *Server) ruleNormalize(c map[string]any) {
	v, ok := c["value"]
	if !ok {
		return
	}
	q := s.Quirks.Rules
	if Str(c["field"]) == "notification_webhook" {
		if l := ruleList(v); q.TriggerWebhookBodyRewritten && len(l) == 2 {
			l[1] = ruleRewriteJSON(Str(l[1]))
		}
		return
	}
	if l, ok := v.([]any); ok && q.TriggerArraysUnwrapped && len(l) == 1 {
		v = l[0]
	}
	if str, ok := v.(string); ok && q.TriggerNumericValues && ruleNumberRE.MatchString(str) {
		v = json.Number(str)
	}
	c["value"] = v
}

// ruleRewriteJSON re-encodes a JSON object or array compactly, with sorted
// keys; anything else is returned as is.
func ruleRewriteJSON(s string) string {
	var v any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if dec.Decode(&v) != nil || dec.More() {
		return s
	}
	switch v.(type) {
	case map[string]any, []any:
	default:
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return s
	}
	return string(b)
}

// ruleUpdateManyTriggers sets position, active and category_id of up to
// 100 triggers, in the order given. Other properties are ignored.
func (s *Server) ruleUpdateManyTriggers(w http.ResponseWriter, r *http.Request) {
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	list, ok := body["triggers"].([]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter triggers is required")
		return
	}
	if len(list) > 100 {
		WriteInvalid(w, map[string]string{"triggers": "Triggers: at most 100 triggers can be updated at once"})
		return
	}
	type change struct {
		t  Object
		in map[string]any
	}
	changes := make([]change, 0, len(list))
	for _, it := range list {
		in, ok := it.(map[string]any)
		if !ok {
			WriteInvalid(w, map[string]string{"triggers": "Triggers: each item must be an object"})
			return
		}
		id := IDString(in["id"])
		t, ok := s.Store(ruleTriggers).Get(id)
		if !ok {
			WriteInvalid(w, map[string]string{"id": "Trigger " + id + " doesn't exist"})
			return
		}
		if v, ok := in["position"]; ok {
			if _, ok := Int(v); !ok {
				WriteInvalid(w, map[string]string{"position": "Position: must be an integer"})
				return
			}
		}
		if v, ok := in["active"]; ok {
			if _, ok := v.(bool); !ok {
				WriteInvalid(w, map[string]string{"active": "Active: must be true or false"})
				return
			}
		}
		if v, ok := in["category_id"]; ok && IDString(v) != "" {
			if _, ok := s.Store(ruleCategories).Get(IDString(v)); !ok || s.Quirks.Rules.CategoriesDisabled {
				WriteInvalid(w, map[string]string{"category_id": "Category " + IDString(v) + " doesn't exist"})
				return
			}
		}
		changes = append(changes, change{t, in})
	}
	out := make([]Object, 0, len(changes))
	for _, c := range changes {
		moved := false
		if v, ok := c.in["category_id"]; ok && IDString(v) != "" && IDString(v) != IDString(c.t["category_id"]) {
			c.t["category_id"] = IDString(v)
			moved = true
		}
		if v, ok := c.in["active"].(bool); ok {
			c.t["active"] = v
		}
		if v, ok := c.in["position"]; ok {
			p, _ := Int(v)
			s.rulePlaceTrigger(c.t, p)
		} else if moved {
			s.ruleMovedTrigger(c.t)
		}
		c.t["updated_at"] = s.stamp()
	}
	for _, c := range changes {
		out = append(out, s.ruleTriggerOut(c.t, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"triggers": out})
}
