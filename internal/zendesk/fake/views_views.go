// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"strconv"
	"strings"
)

// viewColumnTitles are the system columns a view can show, by the value
// written in output.columns.
var viewColumnTitles = map[string]string{
	"assigned": "Assigned", "assignee": "Assignee", "due_date": "Due Date", "group": "Group", "nice_id": "ID",
	"updated": "Updated", "updated_assignee": "Assignee updated", "updated_requester": "Requester updated",
	"updated_by_type": "Updater", "organization": "Organization", "priority": "Priority", "created": "Requested",
	"requester": "Requester", "locale_id": "Requester language", "satisfaction_score": "Satisfaction",
	"solved": "Solved", "status": "Status category", "description": "Subject", "subject": "Subject",
	"submitter": "Submitter", "ticket_form": "Ticket form", "type": "Type", "brand": "Brand",
	"custom_status_id": "Ticket status",
}

// viewUngroupable columns can't group or sort a view.
var viewUngroupable = map[string]bool{"description": true, "subject": true, "submitter": true, "custom_status_id": true}

// viewRequiredFields are the fields one all condition must test.
var viewRequiredFields = map[string]bool{
	"status": true, "type": true, "group_id": true, "assignee_id": true, "requester_id": true, "custom_status_id": true,
}

// viewTimeFields are time-based conditions, allowed only in all.
var viewTimeFields = map[string]bool{
	"NEW": true, "OPEN": true, "PENDING": true, "HOLD": true, "SOLVED": true, "CLOSED": true, "assigned_at": true,
	"updated_at": true, "requester_updated_at": true, "assignee_updated_at": true, "due_date": true,
	"until_due_date": true, "description_includes_word": true,
}

// viewDefaultExecution is what a view shows when it's created without
// output.
func viewDefaultExecution() Object {
	return Object{
		"columns":  []any{"status", "description", "requester", "created", "type", "priority"},
		"group_by": "status", "group_order": "asc", "sort_by": "created", "sort_order": "desc",
	}
}

// viewSeed adds some of Zendesk's standard views.
func (s *Server) viewSeed() {
	now := s.stamp()
	cond := func(field, op, value string) Object { return Object{"field": field, "operator": op, "value": value} }
	standard := []struct {
		title string
		all   []any
	}{
		{"Your unsolved tickets", []any{cond("status", "less_than", "solved"), cond("assignee_id", "is", "current_user")}},
		{"Unassigned tickets", []any{cond("status", "less_than", "solved"), cond("assignee_id", "is", "")}},
		{"All unsolved tickets", []any{cond("status", "less_than", "solved")}},
		{"Recently solved tickets", []any{cond("status", "is", "solved"), cond("SOLVED", "less_than", "168")}},
	}
	for i, st := range standard {
		id := s.NewID()
		s.Store(viewViews).Put(IDString(id), Object{
			"id": id, "title": st.title, "raw_title": st.title, "description": "", "active": true,
			"position": int64(i + 1), "default": true, "restriction": nil,
			"conditions": Object{"all": st.all, "any": []any{}}, "execution": viewDefaultExecution(),
			"created_at": now, "updated_at": now,
		})
	}
}

// viewOut renders a stored view as Zendesk returns it.
func (s *Server) viewOut(v Object, inList bool) Object {
	out := Clone(v)
	out["url"] = s.URL + "/api/v2/views/" + IDString(v["id"]) + ".json"
	if inList && s.Quirks.Views.ViewListOmitsDetails {
		delete(out, "conditions")
		delete(out, "execution")
		delete(out, "restriction")
		return out
	}
	exec, _ := v["execution"].(map[string]any)
	out["execution"] = s.viewExecutionOut(exec)
	return out
}

func (s *Server) viewExecutionOut(exec map[string]any) Object {
	q := s.Quirks.Views
	cols := []any{}
	for _, c := range viewAnyList(exec["columns"]) {
		cols = append(cols, s.viewColumnOut(c))
	}
	out := Object{"columns": cols}
	for _, kind := range []string{"group", "sort"} {
		by, order := exec[kind+"_by"], exec[kind+"_order"]
		if !q.ViewExecutionObjectsOnly {
			out[kind+"_by"], out[kind+"_order"] = by, order
		}
		if by != nil {
			ref := s.viewColumnOut(by)
			ref["order"] = order
			out[kind] = ref
		}
	}
	return out
}

func (s *Server) viewColumnOut(c any) Object {
	name := IDString(c)
	if viewDigitsRE.MatchString(name) {
		n, _ := Int(name)
		f, _ := s.Store("ticket_fields").Get(name)
		return Object{"id": n, "title": Str(f["title"]), "type": Str(f["type"]),
			"url": s.URL + "/api/v2/ticket_fields/" + name + ".json"}
	}
	if name == "description" && s.Quirks.Views.ViewColumnAliases {
		name = "subject"
	}
	return Object{"id": name, "title": viewColumnTitles[name]}
}

// viewColumnIn validates a column, group or sort value and returns it as
// stored: custom field IDs as numbers, system columns as names.
func (s *Server) viewColumnIn(v any, sortable bool) (any, string) {
	str := IDString(v)
	if viewDigitsRE.MatchString(str) {
		if _, ok := s.Store("ticket_fields").Get(str); !ok {
			return nil, "Ticket field " + str + " doesn't exist"
		}
		n, _ := Int(str)
		return n, ""
	}
	if _, ok := viewColumnTitles[str]; !ok {
		return nil, "Output: " + strconv.Quote(str) + " isn't a view column"
	}
	if sortable && viewUngroupable[str] {
		return nil, "Output: tickets can't be grouped or sorted by " + str
	}
	return str, ""
}

// viewApplyOutput merges output into a stored execution.
func (s *Server) viewApplyOutput(exec Object, in any) string {
	m, ok := in.(map[string]any)
	if !ok {
		return "Output: must be an object"
	}
	if v, ok := m["columns"]; ok {
		list, ok := v.([]any)
		if !ok {
			return "Output: columns must be an array"
		}
		if len(list) > 10 {
			return "Output: a view shows at most 10 columns"
		}
		cols := make([]any, 0, len(list))
		for _, c := range list {
			col, msg := s.viewColumnIn(c, false)
			if msg != "" {
				return msg
			}
			cols = append(cols, col)
		}
		exec["columns"] = cols
	}
	for _, kind := range []string{"group", "sort"} {
		if v, ok := m[kind+"_by"]; ok {
			if v == nil || IDString(v) == "" {
				exec[kind+"_by"], exec[kind+"_order"] = nil, nil
			} else {
				col, msg := s.viewColumnIn(v, true)
				if msg != "" {
					return msg
				}
				exec[kind+"_by"] = col
				if exec[kind+"_order"] == nil {
					exec[kind+"_order"] = "asc"
				}
			}
		}
		if v, ok := m[kind+"_order"]; ok && exec[kind+"_by"] != nil {
			o := Str(v)
			if o != "asc" && o != "desc" {
				return "Output: " + kind + "_order must be asc or desc"
			}
			exec[kind+"_order"] = o
		}
	}
	return ""
}

// viewRestrictionIn validates a restriction and returns it as stored.
func (s *Server) viewRestrictionIn(in any) (any, string) {
	if in == nil {
		return nil, ""
	}
	m, ok := in.(map[string]any)
	if !ok {
		return nil, "Restriction: must be an object"
	}
	ids := viewAnyList(m["ids"])
	if len(ids) == 0 && m["id"] != nil {
		ids = []any{m["id"]}
	}
	if len(ids) == 0 {
		return nil, "Restriction: id cannot be blank"
	}
	nums := make([]any, len(ids))
	for i, id := range ids {
		n, ok := Int(id)
		if !ok {
			return nil, "Restriction: " + IDString(id) + " isn't a numeric ID"
		}
		nums[i] = n
	}
	switch Str(m["type"]) {
	case "Group":
		for _, n := range nums {
			if g, ok := s.Store("groups").Get(IDString(n)); !ok || Bool(g["deleted"], false) {
				return nil, "Restriction: group " + IDString(n) + " doesn't exist"
			}
		}
		return Object{"type": "Group", "id": nums[0], "ids": nums}, ""
	case "User":
		if len(nums) != 1 {
			return nil, "Restriction: a view is restricted to one user"
		}
		if _, ok := s.Store("users").Get(IDString(nums[0])); !ok {
			return nil, "Restriction: user " + IDString(nums[0]) + " doesn't exist"
		}
		return Object{"type": "User", "id": nums[0]}, ""
	}
	return nil, "Restriction: type must be Group or User"
}

// viewApply validates in, in the write shape, and applies it to v. On
// failure it writes a 422 and returns false.
func (s *Server) viewApply(w http.ResponseWriter, v, in Object, creating bool) bool {
	invalid := func(field, msg string) bool {
		WriteInvalid(w, map[string]string{field: msg})
		return false
	}
	q := s.Quirks.Views
	if t, ok := in["title"]; ok || creating {
		raw := Str(t)
		if rt := Str(in["raw_title"]); rt != "" {
			raw = rt
		}
		if strings.TrimSpace(raw) == "" {
			return invalid("title", "Title: cannot be blank")
		}
		v["raw_title"] = raw
		v["title"] = viewDynamicRE.ReplaceAllString(raw, "$1")
	}
	if d, ok := in["description"]; ok {
		v["description"] = Str(d)
	}
	if a, ok := in["active"]; ok {
		b, isBool := a.(bool)
		if !isBool {
			return invalid("active", "Active: must be true or false")
		}
		v["active"] = b
	}

	cond, _ := v["conditions"].(map[string]any)
	cond = Clone(cond)
	allIn, hasAll := in["all"]
	anyIn, hasAny := in["any"]
	if hasAny && !hasAll && !creating {
		return invalid("any", "Any: at least one all condition must be sent with the any conditions")
	}
	if hasAll || creating {
		all, msg := s.viewConditionsIn(allIn, "All")
		if msg != "" {
			return invalid("all", msg)
		}
		tests := false
		for _, c := range all {
			tests = tests || viewRequiredFields[Str(c.(Object)["field"])]
		}
		if !tests {
			return invalid("all", "All: a view must test status, type, group_id, assignee_id or requester_id")
		}
		cond["all"] = all
		if !hasAny && (creating || q.ViewAllClearsAny) {
			cond["any"] = []any{}
		}
	}
	if hasAny {
		anyList, msg := s.viewConditionsIn(anyIn, "Any")
		if msg != "" {
			return invalid("any", msg)
		}
		for _, c := range anyList {
			if f := Str(c.(Object)["field"]); viewTimeFields[f] {
				return invalid("any", "Any: time-based conditions such as "+f+" can only be used in all")
			}
		}
		cond["any"] = anyList
	}
	v["conditions"] = cond

	exec, _ := v["execution"].(map[string]any)
	if creating || exec == nil {
		exec = viewDefaultExecution()
	} else {
		exec = Clone(exec)
	}
	if out, ok := in["output"]; ok && out != nil {
		if q.ViewOutputReplaced && !creating {
			exec = viewDefaultExecution()
		}
		if msg := s.viewApplyOutput(exec, out); msg != "" {
			return invalid("output", msg)
		}
	}
	v["execution"] = exec

	if r, ok := in["restriction"]; ok {
		restriction, msg := s.viewRestrictionIn(r)
		if msg != "" {
			return invalid("restriction", msg)
		}
		v["restriction"] = restriction
	} else if creating || q.ViewRestrictionOmittedClears {
		v["restriction"] = nil
	}
	if p, ok := in["position"]; ok && p != nil {
		n, ok := Int(p)
		if !ok {
			return invalid("position", "Position: must be an integer")
		}
		s.viewPlace(v, n)
	} else if creating {
		var last int64
		for _, o := range s.Store(viewViews).All() {
			if n, _ := Int(o["position"]); n > last {
				last = n
			}
		}
		v["position"] = last + 1
	}
	return true
}

// viewPlace sets a written position: literally, or by moving v there and
// renumbering.
func (s *Server) viewPlace(v Object, pos int64) {
	if !s.Quirks.Views.ViewPositionsInserted {
		v["position"] = pos
		return
	}
	id := IDString(v["id"])
	var others []Object
	for _, o := range s.viewSorted() {
		if IDString(o["id"]) != id {
			others = append(others, o)
		}
	}
	i := min(max(int(pos)-1, 0), len(others))
	list := make([]Object, 0, len(others)+1)
	list = append(list, others[:i]...)
	list = append(list, v)
	list = append(list, others[i:]...)
	viewRenumber(list)
}

// viewSorted returns views by position, then ID.
func (s *Server) viewSorted() []Object {
	items := s.Store(viewViews).All()
	SortBy(items, "position")
	return items
}

// viewWriteOut is the body of a create or update response.
func (s *Server) viewWriteOut(v Object) Object {
	if s.Quirks.Views.ViewWriteResponseMinimal {
		return Object{"id": v["id"], "title": v["title"], "active": v["active"], "conditions": v["conditions"]}
	}
	return s.viewOut(v, false)
}

// viewList lists the views the caller can use: shared views and the
// caller's personal views, by position with offset pagination and by
// creation with cursor pagination.
func (s *Server) viewList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	caller := s.viewCaller(r)
	all := s.Store(viewViews).All()
	if !q.Has("page[size]") && !q.Has("page[after]") {
		all = s.viewSorted()
	}
	var items []Object
	for _, v := range all {
		if a := q.Get("active"); a != "" && strconv.FormatBool(Bool(v["active"], true)) != a {
			continue
		}
		if rs, ok := v["restriction"].(map[string]any); ok && Str(rs["type"]) == "User" {
			if n, _ := Int(rs["id"]); n != caller {
				continue
			}
		}
		items = append(items, s.viewOut(v, true))
	}
	s.WriteList(w, r, "views", items)
}

func (s *Server) viewGet(w http.ResponseWriter, r *http.Request) {
	v, ok := s.Store(viewViews).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "view", s.viewOut(v, false))
}

func (s *Server) viewCreate(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "view")
	if !ok {
		return
	}
	v := Object{"description": "", "active": true, "default": false, "conditions": Object{"all": []any{}, "any": []any{}}}
	v["id"] = s.NewID()
	if !s.viewApply(w, v, in, true) {
		return
	}
	v["created_at"], v["updated_at"] = s.stamp(), s.stamp()
	s.Store(viewViews).Put(IDString(v["id"]), v)
	// Zendesk documents 200, not 201, for this create.
	WriteItem(w, http.StatusOK, "view", s.viewWriteOut(v))
}

func (s *Server) viewUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cur, ok := s.Store(viewViews).Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "view")
	if !ok {
		return
	}
	v := Clone(cur)
	if !s.viewApply(w, v, in, false) {
		return
	}
	v["updated_at"] = s.stamp()
	s.Store(viewViews).Put(id, v)
	WriteItem(w, http.StatusOK, "view", s.viewWriteOut(v))
}

func (s *Server) viewDelete(w http.ResponseWriter, r *http.Request) {
	if !s.Store(viewViews).Delete(r.PathValue("id")) {
		WriteNotFound(w)
		return
	}
	if s.Quirks.Views.ViewPositionsInserted {
		viewRenumber(s.viewSorted())
	}
	w.WriteHeader(http.StatusNoContent)
}

// viewUpdateMany sets the position and active status of up to 100 views,
// in the order given.
func (s *Server) viewUpdateMany(w http.ResponseWriter, r *http.Request) {
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	list, ok := body["views"].([]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter views is required")
		return
	}
	if len(list) > 100 {
		WriteInvalid(w, map[string]string{"views": "Views: at most 100 views can be updated at once"})
		return
	}
	type change struct {
		v  Object
		in map[string]any
	}
	changes := make([]change, 0, len(list))
	for _, it := range list {
		in, ok := it.(map[string]any)
		if !ok {
			WriteInvalid(w, map[string]string{"views": "Views: each item must be an object"})
			return
		}
		id := IDString(in["id"])
		v, ok := s.Store(viewViews).Get(id)
		if !ok {
			WriteInvalid(w, map[string]string{"id": "View " + id + " doesn't exist"})
			return
		}
		if p, ok := in["position"]; ok {
			if _, ok := Int(p); !ok {
				WriteInvalid(w, map[string]string{"position": "Position: must be an integer"})
				return
			}
		}
		if a, ok := in["active"]; ok {
			if _, ok := a.(bool); !ok {
				WriteInvalid(w, map[string]string{"active": "Active: must be true or false"})
				return
			}
		}
		changes = append(changes, change{v, in})
	}
	for _, c := range changes {
		if a, ok := c.in["active"].(bool); ok {
			c.v["active"] = a
		}
		if p, ok := c.in["position"]; ok {
			n, _ := Int(p)
			s.viewPlace(c.v, n)
		}
		c.v["updated_at"] = s.stamp()
	}
	out := make([]Object, 0, len(changes))
	for _, c := range changes {
		out = append(out, s.viewOut(c.v, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"views": out})
}
