// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"
)

func (s *Server) contentRegisterDynamicContent() {
	s.Handle("GET /api/v2/dynamic_content/items", s.contentListItems)
	s.Handle("POST /api/v2/dynamic_content/items", s.contentCreateItem)
	s.Handle("GET /api/v2/dynamic_content/items/{id}", s.contentGetItem)
	s.Handle("PUT /api/v2/dynamic_content/items/{id}", s.contentUpdateItem)
	s.Handle("DELETE /api/v2/dynamic_content/items/{id}", s.contentDeleteItem)
	s.Handle("POST /api/v2/dynamic_content/items/{id}/variants", s.contentCreateVariant)
	s.Handle("PUT /api/v2/dynamic_content/items/{id}/variants/{variant}", s.contentUpdateVariant)
	s.Handle("DELETE /api/v2/dynamic_content/items/{id}/variants/{variant}", s.contentDeleteVariant)
}

// contentDCAllowed applies the plan and scope quirks. It writes a 403 when
// the request isn't allowed.
func (s *Server) contentDCAllowed(w http.ResponseWriter, r *http.Request) bool {
	if s.Quirks.Content.NoDynamicContent {
		WriteError(w, http.StatusForbidden, "Forbidden", "Dynamic content is not available on your plan.")
		return false
	}
	if s.Quirks.Content.DynamicContentScope {
		need := "dynamic_content:write"
		if r.Method == http.MethodGet {
			need = "dynamic_content:read"
		}
		if !s.acctToken(r).scopes[need] {
			acctForbidden(w)
			return false
		}
	}
	return true
}

// contentPlaceholder derives a placeholder from a name, as Zendesk does:
// "Snowboard Problem" becomes "{{dc.snowboard_problem}}".
func contentPlaceholder(name string) string {
	var b strings.Builder
	pending := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pending && b.Len() > 0 {
				b.WriteByte('_')
			}
			pending = false
			b.WriteRune(r)
			continue
		}
		pending = true
	}
	return "{{dc." + b.String() + "}}"
}

// contentActiveLocales returns the IDs of the account's active locales.
func (s *Server) contentActiveLocales() map[string]bool {
	out := map[string]bool{}
	for _, l := range s.acctAccountLocales() {
		out[IDString(l["id"])] = true
	}
	return out
}

func contentVariants(item Object) []Object {
	vs, _ := fieldObjects(item["variants"])
	return vs
}

func contentSetVariants(item Object, vs []Object) {
	list := make([]any, len(vs))
	outdated := false
	for i, v := range vs {
		list[i] = v
		outdated = outdated || Bool(v["outdated"], false)
	}
	item["variants"] = list
	item["outdated"] = outdated
}

func (s *Server) contentListItems(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	s.WriteList(w, r, "items", s.Store("dynamic_content_items").All())
}

// contentNameTaken reports another item with the name or placeholder.
func (s *Server) contentNameTaken(id, name, placeholder string) string {
	for _, o := range s.Store("dynamic_content_items").All() {
		if IDString(o["id"]) == id {
			continue
		}
		switch {
		case Str(o["name"]) == name:
			return "Name: has already been taken"
		case placeholder != "" && Str(o["placeholder"]) == placeholder:
			return "Placeholder: has already been taken"
		}
	}
	return ""
}

func (s *Server) contentNewVariant(itemID string, in Object, active bool) Object {
	id := s.NewID()
	now := s.stamp()
	return Object{
		"id": id, "locale_id": in["locale_id"], "content": Str(in["content"]), "active": active, "default": false,
		"outdated": false, "created_at": now, "updated_at": now,
		"url": s.URL + "/api/v2/dynamic_content/items/" + itemID + "/variants/" + IDString(id),
	}
}

func (s *Server) contentCreateItem(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	in, ok := DecodeItem(w, r, "item")
	if !ok {
		return
	}
	name := strings.TrimSpace(Str(in["name"]))
	if name == "" {
		WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
		return
	}
	placeholder := contentPlaceholder(name)
	if msg := s.contentNameTaken("", name, placeholder); msg != "" {
		WriteInvalid(w, map[string]string{"name": msg})
		return
	}
	locales := s.contentActiveLocales()
	def := IDString(in["default_locale_id"])
	if !locales[def] {
		WriteInvalid(w, map[string]string{"default_locale_id": fmt.Sprintf("Default locale: %q is not an active locale", def)})
		return
	}
	list, _ := fieldObjects(in["variants"])
	if in["variants"] == nil && in["content"] != nil {
		list = []Object{{"locale_id": in["default_locale_id"], "content": in["content"], "default": true}}
	}
	if len(list) == 0 {
		WriteInvalid(w, map[string]string{"variants": "Variants: at least one variant is required"})
		return
	}
	id := s.NewID()
	itemID := IDString(id)
	seen := map[string]bool{}
	var vs []Object
	for _, v := range list {
		loc := IDString(v["locale_id"])
		switch {
		case !locales[loc]:
			WriteInvalid(w, map[string]string{"variants": fmt.Sprintf("Variants: locale %q is not an active locale", loc)})
			return
		case seen[loc]:
			WriteInvalid(w, map[string]string{"variants": fmt.Sprintf("Variants: locale %s is used more than once", loc)})
			return
		case strings.TrimSpace(Str(v["content"])) == "":
			WriteInvalid(w, map[string]string{"variants": "Variants: content cannot be blank"})
			return
		case Bool(v["default"], false) && loc != def:
			WriteInvalid(w, map[string]string{"variants": "Variants: the default variant must use the default locale"})
			return
		}
		seen[loc] = true
		active := Bool(v["active"], true) || s.Quirks.Content.DynamicContentCreateIgnoresActive
		nv := s.contentNewVariant(itemID, v, active)
		if loc == def {
			if !active {
				WriteInvalid(w, map[string]string{"variants": "Variants: the default variant must be active"})
				return
			}
			nv["default"] = true
		}
		vs = append(vs, nv)
	}
	if !seen[def] {
		WriteInvalid(w, map[string]string{"variants": "Variants: a variant must use the default locale"})
		return
	}
	now := s.stamp()
	item := Object{
		"id": id, "name": name, "default_locale_id": in["default_locale_id"], "placeholder": placeholder,
		"url": s.URL + "/api/v2/dynamic_content/items/" + itemID, "created_at": now, "updated_at": now,
	}
	contentSetVariants(item, vs)
	s.Store("dynamic_content_items").Put(itemID, item)
	WriteItem(w, http.StatusCreated, "item", item)
}

func (s *Server) contentGetItem(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	item, ok := s.Store("dynamic_content_items").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "item", item)
}

// contentUpdateItem changes the name only, as Zendesk documents.
func (s *Server) contentUpdateItem(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	id := r.PathValue("id")
	item, ok := s.Store("dynamic_content_items").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "item")
	if !ok {
		return
	}
	if v, ok := in["name"]; ok {
		name := strings.TrimSpace(Str(v))
		if name == "" {
			WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
			return
		}
		placeholder := ""
		if s.Quirks.Content.DynamicContentPlaceholderFollowsName {
			placeholder = contentPlaceholder(name)
		}
		if msg := s.contentNameTaken(id, name, placeholder); msg != "" {
			WriteInvalid(w, map[string]string{"name": msg})
			return
		}
		item["name"] = name
		if placeholder != "" {
			item["placeholder"] = placeholder
		}
	}
	item["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "item", item)
}

func (s *Server) contentDeleteItem(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	if !s.Store("dynamic_content_items").Delete(r.PathValue("id")) {
		WriteNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// contentMakeDefault makes vs[i] the item's default variant.
func contentMakeDefault(item Object, vs []Object, i int) {
	for j := range vs {
		vs[j]["default"] = j == i
	}
	item["default_locale_id"] = vs[i]["locale_id"]
}

func (s *Server) contentCreateVariant(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	itemID := r.PathValue("id")
	item, ok := s.Store("dynamic_content_items").Get(itemID)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "variant")
	if !ok {
		return
	}
	loc := IDString(in["locale_id"])
	vs := contentVariants(item)
	switch {
	case !s.contentActiveLocales()[loc]:
		WriteInvalid(w, map[string]string{"locale_id": fmt.Sprintf("Locale: %q is not an active locale", loc)})
		return
	case strings.TrimSpace(Str(in["content"])) == "":
		WriteInvalid(w, map[string]string{"content": "Content: cannot be blank"})
		return
	}
	for _, v := range vs {
		if IDString(v["locale_id"]) == loc {
			WriteInvalid(w, map[string]string{"locale_id": "Locale: has already been taken"})
			return
		}
	}
	nv := s.contentNewVariant(itemID, in, Bool(in["active"], true))
	vs = append(vs, nv)
	if Bool(in["default"], false) {
		if !Bool(nv["active"], true) {
			WriteInvalid(w, map[string]string{"active": "Active: the default variant must be active"})
			return
		}
		contentMakeDefault(item, vs, len(vs)-1)
	}
	contentSetVariants(item, vs)
	item["updated_at"] = s.stamp()
	WriteItem(w, http.StatusCreated, "variant", nv)
}

// contentFindVariant returns the item in the path and the index of its
// variant, or -1.
func (s *Server) contentFindVariant(r *http.Request) (Object, []Object, int) {
	item, ok := s.Store("dynamic_content_items").Get(r.PathValue("id"))
	if !ok {
		return nil, nil, -1
	}
	vs := contentVariants(item)
	for i, v := range vs {
		if IDString(v["id"]) == r.PathValue("variant") {
			return item, vs, i
		}
	}
	return item, vs, -1
}

func (s *Server) contentUpdateVariant(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	item, vs, i := s.contentFindVariant(r)
	if i < 0 {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "variant")
	if !ok {
		return
	}
	v := vs[i]
	isDefault := Bool(v["default"], false)
	active, hasActive := in["active"].(bool)
	makeDefault, hasDefault := in["default"].(bool)
	switch {
	case isDefault && hasActive && !active:
		WriteInvalid(w, map[string]string{"active": "Active: you can't deactivate the default variant"})
		return
	case isDefault && hasDefault && !makeDefault:
		WriteInvalid(w, map[string]string{"default": "Default: make another variant the default instead"})
		return
	case hasDefault && makeDefault && !isDefault && !Bool(v["active"], true) && (!hasActive || !active):
		WriteInvalid(w, map[string]string{"default": "Default: an inactive variant can't be the default"})
		return
	}
	if c, ok := in["content"]; ok {
		if strings.TrimSpace(Str(c)) == "" {
			WriteInvalid(w, map[string]string{"content": "Content: cannot be blank"})
			return
		}
		if Str(c) != Str(v["content"]) {
			v["content"] = Str(c)
			if isDefault {
				for j := range vs {
					vs[j]["outdated"] = j != i
				}
			} else {
				v["outdated"] = false
			}
		}
	}
	if hasActive {
		v["active"] = active
	}
	if hasDefault && makeDefault && !isDefault {
		contentMakeDefault(item, vs, i)
	}
	v["updated_at"] = s.stamp()
	contentSetVariants(item, vs)
	item["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "variant", v)
}

func (s *Server) contentDeleteVariant(w http.ResponseWriter, r *http.Request) {
	if !s.contentDCAllowed(w, r) {
		return
	}
	item, vs, i := s.contentFindVariant(r)
	if i < 0 {
		WriteNotFound(w)
		return
	}
	if Bool(vs[i]["default"], false) {
		WriteInvalid(w, map[string]string{"base": "The default variant can't be deleted"})
		return
	}
	contentSetVariants(item, append(vs[:i], vs[i+1:]...))
	item["updated_at"] = s.stamp()
	w.WriteHeader(http.StatusNoContent)
}
