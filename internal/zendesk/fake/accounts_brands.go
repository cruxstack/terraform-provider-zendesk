// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

var (
	acctSubdomainRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	acctHostRE      = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)
)

func (s *Server) acctRegisterBrands() {
	s.Handle("GET /api/v2/brands", s.acctListBrands)
	s.Handle("POST /api/v2/brands", s.acctCreateBrand)
	s.Handle("GET /api/v2/brands/{id}", s.acctGetBrand)
	s.Handle("PUT /api/v2/brands/{id}", s.acctUpdateBrand)
	s.Handle("DELETE /api/v2/brands/{id}", s.acctDeleteBrand)
}

func (s *Server) acctSeedBrands(now string) {
	s.Store("brands").Put(IDString(DefaultBrandID), Object{
		"id": DefaultBrandID, "url": acctAPIBase + "/brands/" + IDString(DefaultBrandID), "name": "Example",
		"subdomain": Subdomain, "host_mapping": nil, "active": true, "default": true, "has_help_center": true,
		"help_center_state": "enabled", "signature_template": "{{agent.signature}}", "ticket_form_ids": []any{},
		"is_deleted": false, "logo": nil, "created_at": now, "updated_at": now,
	})
}

// acctBrandView is a brand as Zendesk returns it: brand_url follows the
// host mapping or subdomain, and only admins see host_mapping.
func (s *Server) acctBrandView(r *http.Request, b Object) Object {
	out := Clone(b)
	host := Str(b["host_mapping"])
	if host != "" {
		out["brand_url"] = "https://" + host
	} else {
		out["brand_url"] = "https://" + Str(b["subdomain"]) + ".zendesk.com"
		out["host_mapping"] = nil
		if s.Quirks.Accounts.BrandHostMappingEmpty {
			out["host_mapping"] = ""
		}
	}
	if !s.acctIsAdmin(r) {
		delete(out, "host_mapping")
	}
	return out
}

// acctMergeBrand copies the writable brand properties of in onto b.
func acctMergeBrand(b, in Object) {
	for _, k := range []string{"name", "signature_template"} {
		if v, ok := in[k]; ok {
			b[k] = v
		}
	}
	if v, ok := in["subdomain"]; ok {
		b["subdomain"] = strings.ToLower(strings.TrimSpace(Str(v)))
	}
	if v, ok := in["host_mapping"]; ok {
		if h := strings.ToLower(strings.TrimSpace(Str(v))); h != "" {
			b["host_mapping"] = h
		} else {
			b["host_mapping"] = nil
		}
	}
	if v, ok := in["active"].(bool); ok {
		b["active"] = v
	}
}

// acctValidateBrand returns validation errors for b.
func (s *Server) acctValidateBrand(b Object) map[string]string {
	errs := map[string]string{}
	if strings.TrimSpace(Str(b["name"])) == "" {
		errs["name"] = "Name: cannot be blank"
	}
	sub := Str(b["subdomain"])
	switch {
	case sub == "":
		errs["subdomain"] = "Subdomain: cannot be blank"
	case !acctSubdomainRE.MatchString(sub):
		errs["subdomain"] = "Subdomain: is invalid"
	}
	host := Str(b["host_mapping"])
	if host != "" && (!acctHostRE.MatchString(host) || strings.HasSuffix(host, ".zendesk.com")) {
		errs["host_mapping"] = "Host mapping: is invalid"
	}
	for _, o := range s.Store("brands").All() {
		if IDString(o["id"]) == IDString(b["id"]) || Bool(o["is_deleted"], false) {
			continue
		}
		if sub != "" && Str(o["subdomain"]) == sub {
			errs["subdomain"] = "Subdomain: has already been taken"
		}
		if host != "" && Str(o["host_mapping"]) == host {
			errs["host_mapping"] = "Host mapping: has already been taken"
		}
	}
	if Bool(b["default"], false) && !Bool(b["active"], true) {
		errs["active"] = "Active: the default brand can't be deactivated"
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

// acctListBrands lists brands sorted by name, or by ID with the
// BrandCursorByID quirk and cursor pagination.
func (s *Server) acctListBrands(w http.ResponseWriter, r *http.Request) {
	var items []Object
	for _, b := range s.Store("brands").All() {
		if Bool(b["is_deleted"], false) && !s.Quirks.Accounts.BrandSoftDelete {
			continue
		}
		items = append(items, s.acctBrandView(r, b))
	}
	q := r.URL.Query()
	if s.Quirks.Accounts.BrandCursorByID && (q.Has("page[size]") || q.Has("page[after]")) {
		SortBy(items, "id")
	} else {
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(Str(items[i]["name"])) < strings.ToLower(Str(items[j]["name"]))
		})
	}
	s.WriteList(w, r, "brands", items)
}

func (s *Server) acctCreateBrand(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "brand")
	if !ok {
		return
	}
	id := s.NewID()
	b := Object{
		"id": id, "url": acctAPIBase + "/brands/" + IDString(id), "name": "", "subdomain": "", "host_mapping": nil,
		"active": true, "default": false, "has_help_center": false, "help_center_state": "disabled",
		"signature_template": "{{agent.signature}}", "ticket_form_ids": []any{}, "is_deleted": false, "logo": nil,
		"created_at": s.stamp(), "updated_at": s.stamp(),
	}
	acctMergeBrand(b, in)
	if errs := s.acctValidateBrand(b); errs != nil {
		WriteInvalid(w, errs)
		return
	}
	s.Store("brands").Put(IDString(id), b)
	WriteItem(w, http.StatusCreated, "brand", s.acctBrandView(r, b))
}

func (s *Server) acctGetBrand(w http.ResponseWriter, r *http.Request) {
	b, ok := s.Store("brands").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "brand", s.acctBrandView(r, b))
}

func (s *Server) acctUpdateBrand(w http.ResponseWriter, r *http.Request) {
	b, ok := s.Store("brands").Get(r.PathValue("id"))
	if !ok || Bool(b["is_deleted"], false) {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "brand")
	if !ok {
		return
	}
	next := Clone(b)
	acctMergeBrand(next, in)
	if errs := s.acctValidateBrand(next); errs != nil {
		WriteInvalid(w, errs)
		return
	}
	next["updated_at"] = s.stamp()
	for k := range b {
		delete(b, k)
	}
	Merge(b, next)
	WriteItem(w, http.StatusOK, "brand", s.acctBrandView(r, b))
}

func (s *Server) acctDeleteBrand(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	b, ok := s.Store("brands").Get(id)
	if !ok || Bool(b["is_deleted"], false) {
		WriteNotFound(w)
		return
	}
	if Bool(b["default"], false) {
		WriteInvalid(w, map[string]string{"base": "The default brand can't be deleted"})
		return
	}
	if s.Quirks.Accounts.BrandSoftDelete {
		b["is_deleted"] = true
		b["active"] = false
		b["updated_at"] = s.stamp()
	} else {
		s.Store("brands").Delete(id)
	}
	w.WriteHeader(http.StatusNoContent)
}
