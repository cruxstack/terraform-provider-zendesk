// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"strings"
)

var (
	fieldTicketCustomTypes = []string{
		"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
		"partialcreditcard", "multiselect", "tagger", "lookup", "multi_lookup",
	}
	fieldTicketOptionTypes = []string{"tagger", "multiselect"}
	fieldTicketLookupTypes = []string{"lookup", "multi_lookup"}
)

// fieldSeedTicketFields adds the system ticket fields every account has.
func (s *Server) fieldSeedTicketFields() {
	seeds := []struct {
		typ, title string
		portal     bool
	}{
		{"subject", "Subject", true},
		{"description", "Description", true},
		{"status", "Status", false},
		{"custom_status", "Ticket status", false},
		{"tickettype", "Type", false},
		{"priority", "Priority", false},
		{"group", "Group", false},
		{"assignee", "Assignee", false},
	}
	for i, sd := range seeds {
		o := s.fieldBaseTicketField(sd.typ)
		fieldSetRaw(o, "title", sd.title)
		fieldSetRaw(o, "title_in_portal", sd.title)
		o["removable"] = false
		o["position"] = i + 1
		o["required"] = sd.portal
		o["visible_in_portal"] = sd.portal
		o["editable_in_portal"] = sd.portal
		o["required_in_portal"] = sd.portal
		s.Store("ticket_fields").Put(IDString(o["id"]), o)
	}
}

func (s *Server) fieldBaseTicketField(typ string) Object {
	now := s.stamp()
	o := Object{
		"id": s.NewID(), "type": typ, "key": nil, "title": "", "raw_title": "", "description": "",
		"raw_description": "", "title_in_portal": "", "raw_title_in_portal": "", "agent_description": nil,
		"position": 9999, "active": true, "required": false, "required_in_portal": false, "visible_in_portal": false,
		"editable_in_portal": false, "collapsed_for_agents": false, "regexp_for_validation": nil, "tag": nil,
		"removable": true, "agent_can_edit": true, "created_at": now, "updated_at": now,
	}
	switch {
	case fieldContains(fieldTicketOptionTypes, typ):
		o["custom_field_options"] = []any{}
	case fieldContains(fieldTicketLookupTypes, typ):
		o["relationship_target_type"] = nil
		o["relationship_filter"] = nil
		if typ == "multi_lookup" {
			o["max_selections"] = 20
		}
	}
	return o
}

// fieldApplyTicketField applies a create or update body to o. portalSet
// says whether title_in_portal was set on its own before.
func (s *Server) fieldApplyTicketField(o, in Object, create, portalSet bool) map[string]string {
	errs := map[string]string{}
	typ := Str(o["type"])
	if v, ok := in["title"]; ok || create {
		if strings.TrimSpace(Str(v)) == "" {
			errs["title"] = "Title: cannot be blank"
		} else {
			fieldSetRaw(o, "title", v)
		}
	}
	if v, ok := in["description"]; ok {
		fieldSetRaw(o, "description", v)
	}
	if v, ok := in["title_in_portal"]; ok {
		fieldSetRaw(o, "title_in_portal", v)
	} else if _, titled := in["title"]; titled && (create || (!portalSet && !s.Quirks.Fields.TitleInPortalIndependent)) {
		// Zendesk shows title to end users until title_in_portal is set.
		o["title_in_portal"], o["raw_title_in_portal"] = o["title"], o["raw_title"]
	}
	if v, ok := in["agent_description"]; ok {
		o["agent_description"] = v
	}
	for _, k := range []string{"active", "required", "required_in_portal", "visible_in_portal", "editable_in_portal", "collapsed_for_agents"} {
		if b, ok := in[k].(bool); ok {
			o[k] = b
		}
	}
	if n, ok := Int(in["position"]); ok {
		o["position"] = n
	}
	switch {
	case typ == "regexp":
		if v, ok := in["regexp_for_validation"]; ok {
			o["regexp_for_validation"] = v
		}
		if create && Str(o["regexp_for_validation"]) == "" {
			errs["regexp_for_validation"] = "Regexp for validation: cannot be blank"
		}
	case typ == "checkbox":
		if v, ok := in["tag"]; ok {
			if tag := s.fieldTag(Str(v)); tag != "" {
				o["tag"] = tag
			} else {
				o["tag"] = nil
			}
		}
	case fieldContains(fieldTicketOptionTypes, typ):
		if v, ok := in["custom_field_options"]; ok {
			if msg := s.fieldApplyOptions(o, v, true); msg != "" {
				errs["custom_field_options"] = msg
			}
		} else if create {
			errs["custom_field_options"] = "Custom field options: at least one option is required"
		}
	case fieldContains(fieldTicketLookupTypes, typ):
		if create {
			target := Str(in["relationship_target_type"])
			if target == "" {
				errs["relationship_target_type"] = "Relationship target type: cannot be blank"
			}
			o["relationship_target_type"] = target
		}
		if v, ok := in["relationship_filter"]; ok {
			if msg := s.fieldApplyFilter(o, v); msg != "" {
				errs["relationship_filter"] = msg
			}
		}
	}
	return errs
}

// fieldListTicketFields lists by ID with cursor pagination, and every
// field by position without it, as Zendesk documents.
func (s *Server) fieldListTicketFields(w http.ResponseWriter, r *http.Request) {
	items := s.Store("ticket_fields").All()
	q := r.URL.Query()
	if q.Has("page[size]") || q.Has("page[after]") {
		SortBy(items, "id")
		s.WriteCursorList(w, r, "ticket_fields", items)
		return
	}
	SortBy(items, "position")
	WriteJSON(w, http.StatusOK, map[string]any{
		"ticket_fields": nonNil(items), "next_page": nil, "previous_page": nil, "count": len(items),
	})
}

func (s *Server) fieldCreateTicketField(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "ticket_field")
	if !ok {
		return
	}
	typ := Str(in["type"])
	if typ == "" {
		typ = "text"
	}
	if !fieldContains(fieldTicketCustomTypes, typ) {
		WriteInvalid(w, map[string]string{"type": fmt.Sprintf("Type: %q is not a custom field type", typ)})
		return
	}
	o := s.fieldBaseTicketField(typ)
	if errs := s.fieldApplyTicketField(o, in, true, false); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	id := IDString(o["id"])
	if _, ok := in["title_in_portal"]; ok {
		s.fields.portalTitleSet[id] = true
	}
	s.Store("ticket_fields").Put(id, o)
	WriteItem(w, http.StatusCreated, "ticket_field", o)
}

func (s *Server) fieldGetTicketField(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store("ticket_fields").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "ticket_field", o)
}

func (s *Server) fieldUpdateTicketField(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	o, ok := s.Store("ticket_fields").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "ticket_field")
	if !ok {
		return
	}
	c := Clone(o)
	if errs := s.fieldApplyTicketField(c, in, false, s.fields.portalTitleSet[id]); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	if _, ok := in["title_in_portal"]; ok {
		s.fields.portalTitleSet[id] = true
	}
	c["updated_at"] = s.stamp()
	s.Store("ticket_fields").Put(id, c)
	WriteItem(w, http.StatusOK, "ticket_field", c)
}

// fieldDeleteTicketField deletes a custom field and takes it off every
// form.
func (s *Server) fieldDeleteTicketField(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	o, ok := s.Store("ticket_fields").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if !Bool(o["removable"], true) {
		WriteInvalid(w, map[string]string{"base": "System ticket fields can't be deleted"})
		return
	}
	s.Store("ticket_fields").Delete(id)
	delete(s.fields.portalTitleSet, id)
	for _, f := range s.Store("ticket_forms").All() {
		ids, _ := f["ticket_field_ids"].([]any)
		kept := []any{}
		for _, v := range ids {
			if IDString(v) != id {
				kept = append(kept, v)
			}
		}
		f["ticket_field_ids"] = kept
	}
	w.WriteHeader(http.StatusNoContent)
}
