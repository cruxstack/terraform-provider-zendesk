// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// fieldProfile describes user fields or organization fields, which behave
// the same.
type fieldProfile struct {
	kind, item, path string
	types            []string
	optionTypes      []string
}

var (
	fieldUserKind = fieldProfile{
		kind: "user_fields", item: "user_field", path: "/api/v2/user_fields",
		types: []string{
			"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
			"dropdown", "tagger", "lookup", "multiselect",
		},
		optionTypes: []string{"dropdown", "tagger", "multiselect"},
	}
	fieldOrganizationKind = fieldProfile{
		kind: "organization_fields", item: "organization_field", path: "/api/v2/organization_fields",
		types: []string{
			"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
			"dropdown", "lookup", "multiselect",
		},
		optionTypes: []string{"dropdown", "multiselect"},
	}

	fieldKeyRE = regexp.MustCompile(`^[A-Za-z0-9_]*[A-Za-z_][A-Za-z0-9_]*$`)
)

func (s *Server) fieldRegisterProfile(k fieldProfile) {
	s.Handle("GET "+k.path, func(w http.ResponseWriter, r *http.Request) {
		items := s.Store(k.kind).All()
		SortBy(items, "position")
		s.WriteList(w, r, k.kind, items)
	})
	s.Handle("POST "+k.path, func(w http.ResponseWriter, r *http.Request) { s.fieldCreateProfile(w, r, k) })
	s.Handle("GET "+k.path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		o, ok := s.fieldFindProfile(k, r.PathValue("id"))
		if !ok {
			WriteNotFound(w)
			return
		}
		WriteItem(w, http.StatusOK, k.item, o)
	})
	s.Handle("PUT "+k.path+"/{id}", func(w http.ResponseWriter, r *http.Request) { s.fieldUpdateProfile(w, r, k) })
	s.Handle("DELETE "+k.path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		o, ok := s.fieldFindProfile(k, r.PathValue("id"))
		if !ok {
			WriteNotFound(w)
			return
		}
		if Bool(o["system"], false) {
			WriteInvalid(w, map[string]string{"base": "System fields can't be deleted"})
			return
		}
		s.Store(k.kind).Delete(IDString(o["id"]))
		w.WriteHeader(http.StatusNoContent)
	})
}

// fieldFindProfile finds a field by ID or key, as Zendesk accepts both.
func (s *Server) fieldFindProfile(k fieldProfile, idOrKey string) (Object, bool) {
	st := s.Store(k.kind)
	if o, ok := st.Get(idOrKey); ok {
		return o, true
	}
	for _, o := range st.All() {
		if Str(o["key"]) == idOrKey {
			return o, true
		}
	}
	return nil, false
}

func (s *Server) fieldCreateProfile(w http.ResponseWriter, r *http.Request, k fieldProfile) {
	in, ok := DecodeItem(w, r, k.item)
	if !ok {
		return
	}
	key := Str(in["key"])
	switch {
	case key == "":
		WriteInvalid(w, map[string]string{"key": "Key: cannot be blank"})
		return
	case !fieldKeyRE.MatchString(key):
		WriteInvalid(w, map[string]string{"key": "Key: can only contain letters, numbers and underscores, and not only numbers"})
		return
	}
	if _, taken := s.fieldFindProfile(k, key); taken {
		WriteInvalid(w, map[string]string{"key": "Key: has already been taken"})
		return
	}
	typ := Str(in["type"])
	if typ == "" {
		typ = "text"
	}
	if !fieldContains(k.types, typ) {
		WriteInvalid(w, map[string]string{"type": fmt.Sprintf("Type: %q is not a valid field type", typ)})
		return
	}
	if typ == "tagger" && !s.Quirks.Fields.KeepTaggerType {
		typ = "dropdown"
	}
	now := s.stamp()
	o := Object{
		"id": s.NewID(), "key": key, "type": typ, "title": "", "raw_title": "", "description": "",
		"raw_description": "", "position": 9999, "active": true, "system": false, "regexp_for_validation": nil,
		"created_at": now, "updated_at": now,
	}
	switch {
	case typ == "checkbox":
		o["tag"] = nil
	case fieldContains(k.optionTypes, typ):
		o["custom_field_options"] = []any{}
	case typ == "lookup":
		o["relationship_target_type"] = nil
		o["relationship_filter"] = nil
	}
	if errs := s.fieldApplyProfile(o, in, k, true); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	s.Store(k.kind).Put(IDString(o["id"]), o)
	WriteItem(w, http.StatusCreated, k.item, o)
}

func (s *Server) fieldUpdateProfile(w http.ResponseWriter, r *http.Request, k fieldProfile) {
	o, ok := s.fieldFindProfile(k, r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, k.item)
	if !ok {
		return
	}
	if Bool(o["system"], false) {
		for key := range in {
			if key != "active" && key != "position" {
				WriteInvalid(w, map[string]string{key: "System fields only allow changes to active and position"})
				return
			}
		}
	}
	c := Clone(o)
	if errs := s.fieldApplyProfile(c, in, k, false); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	c["updated_at"] = s.stamp()
	s.Store(k.kind).Put(IDString(c["id"]), c)
	WriteItem(w, http.StatusOK, k.item, c)
}

// fieldApplyProfile applies a create or update body. key and type are
// set on creation only.
func (s *Server) fieldApplyProfile(o, in Object, k fieldProfile, create bool) map[string]string {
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
	if b, ok := in["active"].(bool); ok {
		o["active"] = b
	}
	if n, ok := Int(in["position"]); ok {
		o["position"] = n
	}
	switch {
	case typ == "regexp":
		if v, ok := in["regexp_for_validation"]; ok {
			o["regexp_for_validation"] = v
		}
	case typ == "checkbox":
		if v, ok := in["tag"]; ok {
			if tag := s.fieldTag(Str(v)); tag != "" {
				o["tag"] = tag
			} else {
				o["tag"] = nil
			}
		}
	case fieldContains(k.optionTypes, typ):
		if v, ok := in["custom_field_options"]; ok {
			if msg := s.fieldApplyOptions(o, v, false); msg != "" {
				errs["custom_field_options"] = msg
			}
		} else if create {
			errs["custom_field_options"] = "Custom field options: at least one option is required"
		}
	case typ == "lookup":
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
