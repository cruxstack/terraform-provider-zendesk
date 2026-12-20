// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
)

var fieldStatusTypes = []string{"ALL_STATUSES", "SOME_STATUSES", "NO_STATUSES"}

// fieldSeedDefaultForm adds the account's default ticket form, which holds
// every system field.
func (s *Server) fieldSeedDefaultForm() {
	o := s.fieldBaseForm()
	fieldSetRaw(o, "name", "Default Ticket Form")
	fieldSetRaw(o, "display_name", "Default Ticket Form")
	o["default"] = true
	o["position"] = 1
	var ids []any
	for _, f := range s.Store("ticket_fields").All() {
		ids = append(ids, f["id"])
	}
	o["ticket_field_ids"] = ids
	s.Store("ticket_forms").Put(IDString(o["id"]), o)
}

func (s *Server) fieldBaseForm() Object {
	now := s.stamp()
	pos := int64(0)
	for _, f := range s.Store("ticket_forms").All() {
		if n, _ := Int(f["position"]); n > pos {
			pos = n
		}
	}
	return Object{
		"id": s.NewID(), "name": "", "raw_name": "", "display_name": nil, "raw_display_name": nil,
		"end_user_visible": true, "position": pos + 1, "active": true, "default": false, "in_all_brands": true,
		"restricted_brand_ids": []any{}, "ticket_field_ids": []any{}, "agent_conditions": []any{},
		"end_user_conditions": []any{}, "form_type": "standard", "deleted_at": nil, "created_at": now, "updated_at": now,
	}
}

// fieldBrandIDs returns the IDs of the account's brands.
func (s *Server) fieldBrandIDs() []any {
	var ids []any
	for _, b := range s.Store("brands").All() {
		if !Bool(b["is_deleted"], false) {
			n, _ := Int(b["id"])
			ids = append(ids, n)
		}
	}
	return ids
}

// fieldSystemFieldIDs returns the system fields Zendesk adds to every form.
func (s *Server) fieldSystemFieldIDs() []int64 {
	var ids []int64
	for _, f := range s.Store("ticket_fields").All() {
		if Bool(f["removable"], true) {
			continue
		}
		t := Str(f["type"])
		if s.Quirks.Fields.InjectAllSystemFields || t == "subject" || t == "description" {
			n, _ := Int(f["id"])
			ids = append(ids, n)
		}
	}
	return ids
}

// fieldApplyForm applies a create or update body to o.
func (s *Server) fieldApplyForm(o, in Object, create bool) map[string]string {
	errs := map[string]string{}
	if v, ok := in["name"]; ok || create {
		if strings.TrimSpace(Str(v)) == "" {
			errs["name"] = "Name: cannot be blank"
		} else {
			fieldSetRaw(o, "name", v)
		}
	}
	if v, ok := in["display_name"]; ok {
		fieldSetRaw(o, "display_name", v)
	}
	for _, k := range []string{"end_user_visible", "active"} {
		if b, ok := in[k].(bool); ok {
			o[k] = b
		}
	}
	if n, ok := Int(in["position"]); ok {
		o["position"] = n
	}

	brandsSent := false
	if v, ok := in["restricted_brand_ids"]; ok {
		list, _ := v.([]any)
		known := map[string]bool{}
		for _, id := range s.fieldBrandIDs() {
			known[IDString(id)] = true
		}
		ids := []any{}
		for _, id := range list {
			if !known[IDString(id)] {
				errs["restricted_brand_ids"] = fmt.Sprintf("Restricted brand ids: brand %s doesn't exist", IDString(id))
				break
			}
			n, _ := Int(id)
			ids = append(ids, n)
		}
		o["restricted_brand_ids"] = ids
		brandsSent = len(ids) > 0
	}
	if b, ok := in["in_all_brands"].(bool); ok {
		o["in_all_brands"] = b
	} else if create {
		o["in_all_brands"] = !brandsSent
	}
	if Bool(o["in_all_brands"], true) {
		o["restricted_brand_ids"] = []any{}
		if s.Quirks.Fields.AllBrandsListsBrands {
			o["restricted_brand_ids"] = nonNilAny(s.fieldBrandIDs())
		}
	}

	if v, ok := in["ticket_field_ids"]; ok || create {
		list, _ := v.([]any)
		ids, msg := s.fieldFormFieldIDs(list)
		if msg != "" {
			errs["ticket_field_ids"] = msg
		} else {
			o["ticket_field_ids"] = ids
		}
	}
	onForm := map[string]bool{}
	current, _ := o["ticket_field_ids"].([]any)
	for _, id := range current {
		onForm[IDString(id)] = true
	}
	for _, k := range []string{"agent_conditions", "end_user_conditions"} {
		v, ok := in[k]
		if !ok {
			continue
		}
		conds, msg := s.fieldConditions(v, onForm, k == "agent_conditions")
		if msg != "" {
			errs[k] = msg
			continue
		}
		o[k] = conds
	}
	return errs
}

func nonNilAny(v []any) []any {
	if v == nil {
		return []any{}
	}
	return v
}

// fieldFormFieldIDs checks a form's field IDs and adds the system fields
// it lacks.
func (s *Server) fieldFormFieldIDs(list []any) ([]any, string) {
	have := map[int64]bool{}
	ids := []any{}
	for _, v := range list {
		n, ok := Int(v)
		if _, exists := s.Store("ticket_fields").Get(IDString(v)); !ok || !exists {
			return nil, fmt.Sprintf("Ticket field ids: ticket field %s doesn't exist", IDString(v))
		}
		if have[n] {
			continue
		}
		have[n] = true
		ids = append(ids, n)
	}
	var missing []any
	for _, n := range s.fieldSystemFieldIDs() {
		if !have[n] {
			missing = append(missing, n)
		}
	}
	if s.Quirks.Fields.AppendSystemFields {
		return nonNilAny(append(ids, missing...)), ""
	}
	return nonNilAny(append(missing, ids...)), ""
}

// fieldConditions checks and normalizes a form's conditions: parent and
// child fields must be on the form, a checkbox parent's value is a
// boolean and a drop-down parent's value is one of its options.
func (s *Server) fieldConditions(v any, onForm map[string]bool, agent bool) ([]any, string) {
	list, ok := fieldObjects(v)
	if !ok {
		return nil, "must be an array of conditions"
	}
	out := make([]Object, 0, len(list))
	for _, c := range list {
		parent := IDString(c["parent_field_id"])
		pf, exists := s.Store("ticket_fields").Get(parent)
		if !exists || !onForm[parent] {
			return nil, fmt.Sprintf("parent field %s isn't on the form", parent)
		}
		value := c["value"]
		switch t := Str(pf["type"]); {
		case t == "checkbox":
			if _, ok := value.(bool); !ok {
				return nil, fmt.Sprintf("the value for checkbox field %s must be true or false", parent)
			}
		case fieldContains(fieldTicketOptionTypes, t):
			found := false
			opts, _ := fieldObjects(pf["custom_field_options"])
			for _, o := range opts {
				if Str(o["value"]) == Str(value) {
					found = true
				}
			}
			if !found {
				return nil, fmt.Sprintf("%q isn't an option of field %s", Str(value), parent)
			}
		}
		kids, _ := fieldObjects(c["child_fields"])
		if len(kids) == 0 {
			return nil, "child_fields can't be empty"
		}
		children := make([]Object, 0, len(kids))
		for _, k := range kids {
			id := IDString(k["id"])
			if !onForm[id] || id == parent {
				return nil, fmt.Sprintf("child field %s isn't on the form", id)
			}
			n, _ := Int(k["id"])
			child := Object{"id": n, "is_required": Bool(k["is_required"], false)}
			if agent {
				ros, msg := fieldRequiredOn(k["required_on_statuses"], Bool(k["is_required"], false))
				if msg != "" {
					return nil, msg
				}
				child["required_on_statuses"] = ros
			}
			children = append(children, child)
		}
		if s.Quirks.Fields.SortFormConditions {
			SortBy(children, "id")
		}
		n, _ := Int(c["parent_field_id"])
		out = append(out, Object{"parent_field_id": n, "value": value, "child_fields": fieldAnyList(children)})
	}
	if s.Quirks.Fields.SortFormConditions {
		sort.SliceStable(out, func(i, j int) bool {
			a, _ := Int(out[i]["parent_field_id"])
			b, _ := Int(out[j]["parent_field_id"])
			if a != b {
				return a < b
			}
			return fmt.Sprint(out[i]["value"]) < fmt.Sprint(out[j]["value"])
		})
	}
	return fieldAnyList(out), ""
}

// fieldRequiredOn normalizes required_on_statuses. When it is left out,
// is_required decides.
func fieldRequiredOn(v any, required bool) (Object, string) {
	if v == nil {
		if required {
			return Object{"type": "ALL_STATUSES"}, ""
		}
		return Object{"type": "NO_STATUSES"}, ""
	}
	m, ok := v.(map[string]any)
	if !ok || !fieldContains(fieldStatusTypes, Str(m["type"])) {
		return nil, "required_on_statuses: type must be ALL_STATUSES, SOME_STATUSES or NO_STATUSES"
	}
	out := Object{"type": m["type"]}
	if m["type"] == "SOME_STATUSES" {
		statuses, _ := m["statuses"].([]any)
		if len(statuses) == 0 {
			return nil, "required_on_statuses: statuses can't be empty for SOME_STATUSES"
		}
		out["statuses"] = statuses
	}
	return out, ""
}

func (s *Server) fieldListForms(w http.ResponseWriter, r *http.Request) {
	items := s.Store("ticket_forms").All()
	SortBy(items, "position")
	s.WriteList(w, r, "ticket_forms", items)
}

func (s *Server) fieldCreateForm(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "ticket_form")
	if !ok {
		return
	}
	o := s.fieldBaseForm()
	if errs := s.fieldApplyForm(o, in, true); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	s.Store("ticket_forms").Put(IDString(o["id"]), o)
	WriteItem(w, http.StatusCreated, "ticket_form", o)
}

func (s *Server) fieldGetForm(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store("ticket_forms").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "ticket_form", o)
}

func (s *Server) fieldUpdateForm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	o, ok := s.Store("ticket_forms").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "ticket_form")
	if !ok {
		return
	}
	c := Clone(o)
	if errs := s.fieldApplyForm(c, in, false); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	c["updated_at"] = s.stamp()
	s.Store("ticket_forms").Put(id, c)
	WriteItem(w, http.StatusOK, "ticket_form", c)
}

func (s *Server) fieldDeleteForm(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	o, ok := s.Store("ticket_forms").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if Bool(o["default"], false) {
		WriteInvalid(w, map[string]string{"base": "The default ticket form can't be deleted"})
		return
	}
	s.Store("ticket_forms").Delete(id)
	w.WriteHeader(http.StatusNoContent)
}

// fieldReorderForms gives the listed forms positions in order; forms left
// out follow in their current order.
func (s *Server) fieldReorderForms(w http.ResponseWriter, r *http.Request) {
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	list, ok := body["ticket_form_ids"].([]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter ticket_form_ids is required")
		return
	}
	st := s.Store("ticket_forms")
	listed := map[string]bool{}
	var order []Object
	for _, v := range list {
		f, ok := st.Get(IDString(v))
		if !ok {
			WriteInvalid(w, map[string]string{"ticket_form_ids": fmt.Sprintf("Ticket form %s doesn't exist", IDString(v))})
			return
		}
		if !listed[IDString(v)] {
			listed[IDString(v)] = true
			order = append(order, f)
		}
	}
	rest := st.All()
	SortBy(rest, "position")
	for _, f := range rest {
		if !listed[IDString(f["id"])] {
			order = append(order, f)
		}
	}
	for i, f := range order {
		f["position"] = i + 1
		f["updated_at"] = s.stamp()
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ticket_forms": order})
}
