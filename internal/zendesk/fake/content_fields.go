// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
)

// contentFieldOrder describes a field type's reorder endpoint. The field
// endpoints themselves belong to the fields area.
type contentFieldOrder struct {
	kind, idsKey, path string
	profile            bool
}

func (s *Server) contentRegisterFieldOrder() {
	for _, o := range []contentFieldOrder{
		{kind: "ticket_fields", idsKey: "ticket_field_ids", path: "/api/v2/ticket_fields/reorder"},
		{kind: "user_fields", idsKey: "user_field_ids", path: "/api/v2/user_fields/reorder", profile: true},
		{kind: "organization_fields", idsKey: "organization_field_ids", path: "/api/v2/organization_fields/reorder", profile: true},
	} {
		s.Handle("PUT "+o.path, func(w http.ResponseWriter, r *http.Request) { s.contentReorderFields(w, r, o) })
	}
}

// contentReorderFields gives the listed fields the first positions, in
// order; the others follow in their current order, as Zendesk documents
// for ticket fields. The response body is null.
func (s *Server) contentReorderFields(w http.ResponseWriter, r *http.Request, o contentFieldOrder) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	list, ok := body[o.idsKey].([]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter "+o.idsKey+" is required")
		return
	}
	st := s.Store(o.kind)
	listed := map[string]bool{}
	var order []Object
	for _, v := range list {
		id := IDString(v)
		f, ok := st.Get(id)
		if !ok {
			WriteInvalid(w, map[string]string{o.idsKey: fmt.Sprintf("Field %s doesn't exist", id)})
			return
		}
		if !listed[id] {
			listed[id] = true
			order = append(order, f)
		}
	}
	now := s.stamp()
	for i, f := range order {
		f["position"] = int64(i + 1)
		f["updated_at"] = now
	}
	if o.profile && s.Quirks.Content.ProfileReorderPartial {
		WriteJSON(w, http.StatusOK, nil)
		return
	}
	rest := st.All()
	SortBy(rest, "position")
	n := int64(len(order))
	for _, f := range rest {
		if listed[IDString(f["id"])] {
			continue
		}
		n++
		f["position"] = n
		f["updated_at"] = now
	}
	WriteJSON(w, http.StatusOK, nil)
}
