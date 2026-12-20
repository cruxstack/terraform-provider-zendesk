// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

var acctStatusCategories = []string{"new", "open", "pending", "hold", "solved"}

// acctStatusLabelKeys are the custom status properties with a raw_ twin
// holding the dynamic content placeholder.
var acctStatusLabelKeys = []string{"agent_label", "end_user_label", "description", "end_user_description"}

func (s *Server) acctRegisterStatuses() {
	s.Handle("GET /api/v2/custom_statuses", s.acctListStatuses)
	s.Handle("POST /api/v2/custom_statuses", s.acctCreateStatus)
	s.Handle("GET /api/v2/custom_statuses/{id}", s.acctGetStatus)
	s.Handle("PUT /api/v2/custom_statuses/{id}", s.acctUpdateStatus)
	s.Handle("DELETE /api/v2/custom_statuses/{id}", s.acctDeleteStatus)
}

func (s *Server) acctSeedStatuses(now string) {
	seeds := map[string][4]string{
		"new":     {"New", "Open", "Ticket is awaiting assignment to an agent", "We are working on a response for you"},
		"open":    {"Open", "Open", "Staff is working on the ticket", "We are working on a response for you"},
		"pending": {"Pending", "Awaiting your reply", "Staff is waiting for the requester to reply", "We are waiting for you to respond"},
		"hold":    {"On-hold", "Open", "Staff is waiting for a third party", "We are working on a response for you"},
		"solved":  {"Solved", "Solved", "The ticket has been solved", "We hope we were able to help"},
	}
	for _, cat := range acctStatusCategories {
		id := acctSystemStatusIDs[cat]
		o := Object{
			"id": id, "url": acctAPIBase + "/custom_statuses/" + IDString(id), "status_category": cat,
			"active": true, "default": true, "created_at": now, "updated_at": now,
		}
		for i, k := range acctStatusLabelKeys {
			SetStatusText(o, k, seeds[cat][i])
		}
		s.Store("custom_statuses").Put(IDString(id), o)
	}
}

// SetStatusText sets a custom status property and its raw_ twin, as
// Zendesk does: the raw value is what was sent, the plain value has dynamic
// content placeholders rendered.
func SetStatusText(o Object, key, value string) {
	o["raw_"+key] = value
	o[key] = acctRenderDC(value)
}

// acctRenderDC renders a {{dc.name}} placeholder as the name in words,
// standing in for the dynamic content item's text.
func acctRenderDC(v string) string {
	if !strings.HasPrefix(v, "{{dc.") || !strings.HasSuffix(v, "}}") || len(v) <= len("{{dc.}}") {
		return v
	}
	name := strings.ReplaceAll(v[len("{{dc."):len(v)-2], "_", " ")
	return strings.ToUpper(name[:1]) + name[1:]
}

func (s *Server) acctHoldEnabled() bool {
	t, _ := s.accounts.settings["tickets"].(map[string]any)
	return Bool(t["status_hold"], true)
}

// acctValidateStatus returns validation errors for o, a status as it would
// be saved.
func (s *Server) acctValidateStatus(o Object) map[string]string {
	errs := map[string]string{}
	for _, k := range []string{"agent_label", "end_user_label"} {
		name := map[string]string{"agent_label": "Agent label", "end_user_label": "End user label"}[k]
		v := Str(o[k])
		switch {
		case strings.TrimSpace(v) == "":
			errs[k] = name + ": cannot be blank"
		case utf8.RuneCountInString(v) > 48:
			errs[k] = name + ": is too long (maximum is 48 characters)"
		}
	}
	if Bool(o["default"], false) && !Bool(o["active"], true) {
		errs["active"] = "Active: a default custom status can't be deactivated"
	}
	if s.Quirks.Accounts.StatusUniqueAgentLabels {
		for _, other := range s.Store("custom_statuses").All() {
			if IDString(other["id"]) != IDString(o["id"]) && strings.EqualFold(Str(other["agent_label"]), Str(o["agent_label"])) {
				errs["agent_label"] = "Agent label: has already been taken"
			}
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

// acctListStatuses lists every custom status, without pagination, filtered
// by active, default and status_categories.
func (s *Server) acctListStatuses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cats := map[string]bool{}
	for _, c := range strings.Split(q.Get("status_categories"), ",") {
		if c = strings.TrimSpace(c); c != "" {
			cats[c] = true
		}
	}
	var items []Object
	for _, o := range s.Store("custom_statuses").All() {
		if v := q.Get("active"); v != "" && (v == "true") != Bool(o["active"], true) {
			continue
		}
		if v := q.Get("default"); v != "" && (v == "true") != Bool(o["default"], false) {
			continue
		}
		if len(cats) > 0 && !cats[Str(o["status_category"])] {
			continue
		}
		items = append(items, o)
	}
	writeJSON(w, http.StatusOK, map[string]any{"custom_statuses": nonNil(items)})
}

func (s *Server) acctCreateStatus(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "custom_status")
	if !ok {
		return
	}
	cat := Str(in["status_category"])
	valid := false
	for _, c := range acctStatusCategories {
		valid = valid || c == cat
	}
	switch {
	case !valid:
		WriteInvalid(w, map[string]string{"status_category": "Status category: is not included in the list"})
		return
	case cat == "hold" && !s.acctHoldEnabled():
		WriteInvalid(w, map[string]string{"status_category": "Status category: hold is not enabled for the account"})
		return
	}
	id := s.NewID()
	o := Object{
		"id": id, "url": acctAPIBase + "/custom_statuses/" + IDString(id), "status_category": cat,
		"active": Bool(in["active"], true), "default": false, "created_at": s.stamp(), "updated_at": s.stamp(),
	}
	for _, k := range acctStatusLabelKeys {
		SetStatusText(o, k, Str(in[k]))
	}
	if _, ok := in["end_user_label"]; !ok && s.Quirks.Accounts.StatusEndUserLabelOptional {
		SetStatusText(o, "end_user_label", Str(in["agent_label"]))
	}
	if errs := s.acctValidateStatus(o); errs != nil {
		WriteInvalid(w, errs)
		return
	}
	s.Store("custom_statuses").Put(IDString(id), o)
	WriteItem(w, http.StatusCreated, "custom_status", o)
}

func (s *Server) acctGetStatus(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store("custom_statuses").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "custom_status", o)
}

// acctUpdateStatus changes the writable properties; status_category can't
// change.
func (s *Server) acctUpdateStatus(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store("custom_statuses").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "custom_status")
	if !ok {
		return
	}
	next := Clone(o)
	for _, k := range acctStatusLabelKeys {
		if v, ok := in[k]; ok {
			SetStatusText(next, k, Str(v))
		}
	}
	if v, ok := in["active"].(bool); ok {
		next["active"] = v
	}
	if errs := s.acctValidateStatus(next); errs != nil {
		WriteInvalid(w, errs)
		return
	}
	next["updated_at"] = s.stamp()
	Merge(o, next)
	WriteItem(w, http.StatusOK, "custom_status", o)
}

func (s *Server) acctDeleteStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	o, ok := s.Store("custom_statuses").Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	if Bool(o["default"], false) {
		WriteInvalid(w, map[string]string{"base": "A default custom status can't be deleted"})
		return
	}
	s.Store("custom_statuses").Delete(id)
	w.WriteHeader(http.StatusNoContent)
}
