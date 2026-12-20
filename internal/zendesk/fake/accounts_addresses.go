// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"regexp"
	"strings"
)

// DefaultSupportAddressID is the account's seeded default support address,
// support@example.zendesk.com.
const DefaultSupportAddressID int64 = 100031

var acctEmailRE = regexp.MustCompile(`^[^@\s]+@([A-Za-z0-9-]+\.)+[A-Za-z]{2,}$`)

func (s *Server) acctRegisterAddresses() {
	now := s.stamp()
	s.Store("recipient_addresses").Put(IDString(DefaultSupportAddressID), Object{
		"id": DefaultSupportAddressID, "email": "support@" + Subdomain + ".zendesk.com", "name": "Example",
		"brand_id": DefaultBrandID, "default": true, "forwarding_status": "unknown", "spf_status": "verified",
		"dns_results": "verified", "domain_verification_status": "verified", "domain_verification_code": nil,
		"cname_status": "unknown", "created_at": now, "updated_at": now,
	})
	s.Handle("GET /api/v2/recipient_addresses", s.acctListAddresses)
	s.Handle("POST /api/v2/recipient_addresses", s.acctCreateAddress)
	s.Handle("GET /api/v2/recipient_addresses/{id}", s.acctGetAddress)
	s.Handle("PUT /api/v2/recipient_addresses/{id}", s.acctUpdateAddress)
	s.Handle("DELETE /api/v2/recipient_addresses/{id}", s.acctDeleteAddress)
}

// acctZendeskAddress reports whether email is a Zendesk address of this
// account, which needs no forwarding.
func acctZendeskAddress(email string) bool {
	return strings.HasSuffix(strings.ToLower(email), "@"+Subdomain+".zendesk.com")
}

// acctAddressBrand validates a brand_id; ok is false after writing a 422.
func (s *Server) acctAddressBrand(w http.ResponseWriter, v any) bool {
	if v == nil {
		return true
	}
	b, ok := s.Store("brands").Get(IDString(v))
	if !ok || Bool(b["is_deleted"], false) {
		WriteInvalid(w, map[string]string{"brand_id": "Brand: is invalid"})
		return false
	}
	return true
}

// acctMakeDefault makes id the only default support address.
func (s *Server) acctMakeDefault(id string) {
	for _, a := range s.Store("recipient_addresses").All() {
		if IDString(a["id"]) != id && Bool(a["default"], false) {
			a["default"] = false
			a["updated_at"] = s.stamp()
		}
	}
}

func (s *Server) acctListAddresses(w http.ResponseWriter, r *http.Request) {
	s.WriteList(w, r, "recipient_addresses", s.Store("recipient_addresses").All())
}

func (s *Server) acctGetAddress(w http.ResponseWriter, r *http.Request) {
	a, ok := s.Store("recipient_addresses").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "recipient_address", a)
}

func (s *Server) acctCreateAddress(w http.ResponseWriter, r *http.Request) {
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	in, ok := DecodeItem(w, r, "recipient_address")
	if !ok {
		return
	}
	email := strings.TrimSpace(Str(in["email"]))
	if !s.Quirks.Accounts.AddressEmailCaseKept {
		email = strings.ToLower(email)
	}
	domain := strings.ToLower(email[strings.LastIndex(email, "@")+1:])
	switch {
	case email == "":
		WriteInvalid(w, map[string]string{"email": "Email: cannot be blank"})
		return
	case !acctEmailRE.MatchString(email),
		strings.HasSuffix(domain, ".zendesk.com") && domain != Subdomain+".zendesk.com":
		WriteInvalid(w, map[string]string{"email": "Email: is invalid"})
		return
	}
	for _, a := range s.Store("recipient_addresses").All() {
		if strings.EqualFold(Str(a["email"]), email) {
			WriteInvalid(w, map[string]string{"email": "Email: has already been taken"})
			return
		}
	}
	if !s.acctAddressBrand(w, in["brand_id"]) {
		return
	}
	id := s.NewID()
	a := Object{
		"id": id, "email": email, "name": "", "brand_id": nil, "default": false, "cname_status": "unknown",
		"created_at": s.stamp(), "updated_at": s.stamp(),
	}
	if acctZendeskAddress(email) {
		Merge(a, Object{
			"forwarding_status": "unknown", "spf_status": "verified", "dns_results": "verified",
			"domain_verification_status": "verified", "domain_verification_code": nil,
		})
	} else {
		Merge(a, Object{
			"forwarding_status": "waiting", "spf_status": "unknown", "dns_results": "failed",
			"domain_verification_status": "unknown", "domain_verification_code": "zendesk_verification_" + IDString(id),
		})
	}
	if v, ok := in["name"].(string); ok {
		a["name"] = v
	}
	if v, ok := in["brand_id"]; ok && v != nil {
		n, _ := Int(v)
		a["brand_id"] = n
	} else if !s.Quirks.Accounts.AddressNoBrandDefault {
		for _, b := range s.Store("brands").All() {
			if Bool(b["default"], false) {
				a["brand_id"] = b["id"]
			}
		}
	}
	if Bool(in["default"], false) {
		a["default"] = true
		s.acctMakeDefault(IDString(id))
	}
	s.Store("recipient_addresses").Put(IDString(id), a)
	WriteItem(w, http.StatusCreated, "recipient_address", a)
}

// acctUpdateAddress updates name, brand_id and default. The email can't
// change, so it is ignored, as are the statuses.
func (s *Server) acctUpdateAddress(w http.ResponseWriter, r *http.Request) {
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	a, ok := s.Store("recipient_addresses").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "recipient_address")
	if !ok {
		return
	}
	def, setDefault := in["default"].(bool)
	if setDefault && !def && Bool(a["default"], false) {
		WriteInvalid(w, map[string]string{"default": "Default: make another address the default instead"})
		return
	}
	if v, ok := in["brand_id"]; ok {
		if v == nil {
			WriteInvalid(w, map[string]string{"brand_id": "Brand: is invalid"})
			return
		}
		if !s.acctAddressBrand(w, v) {
			return
		}
		n, _ := Int(v)
		a["brand_id"] = n
	}
	if v, ok := in["name"].(string); ok {
		a["name"] = v
	}
	if setDefault && def {
		a["default"] = true
		s.acctMakeDefault(IDString(a["id"]))
	}
	a["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "recipient_address", a)
}

func (s *Server) acctDeleteAddress(w http.ResponseWriter, r *http.Request) {
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return
	}
	id := r.PathValue("id")
	a, ok := s.Store("recipient_addresses").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if Bool(a["default"], false) {
		WriteInvalid(w, map[string]string{"base": "The default support address can't be deleted"})
		return
	}
	s.Store("recipient_addresses").Delete(id)
	w.WriteHeader(http.StatusNoContent)
}
