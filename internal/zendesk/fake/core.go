// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultGroupID is the account's default group.
const DefaultGroupID int64 = 360000000001

func (s *Server) registerCore() {
	s.nextID = DefaultGroupID
	s.seedUsers()
	s.Store("groups").Put(IDString(DefaultGroupID), Object{
		"id": DefaultGroupID, "name": "Support", "description": "", "is_public": true, "default": true, "deleted": false,
		"created_at": s.stamp(), "updated_at": s.stamp(),
	})

	s.Handle("GET /api/v2/users/me", s.usersMe)
	s.Handle("GET /api/v2/groups", s.listGroups)
	s.Handle("POST /api/v2/groups", s.createGroup)
	s.Handle("GET /api/v2/groups/{id}", s.getGroup)
	s.Handle("PUT /api/v2/groups/{id}", s.updateGroup)
	s.Handle("DELETE /api/v2/groups/{id}", s.deleteGroup)
}

func (s *Server) seedUsers() {
	users := s.Store("users")
	users.Put(IDString(AdminUserID), Object{
		"id": AdminUserID, "name": "Fake Admin", "email": "admin@example.com", "role": "admin", "role_type": nil,
		"custom_role_id": nil, "active": true, "suspended": false,
	})
	users.Put(IDString(AgentUserID), Object{
		"id": AgentUserID, "name": "Fake Agent", "email": "agent@example.com", "role": "agent", "role_type": 0,
		"custom_role_id": nil, "active": true, "suspended": false,
	})
}

// mintToken implements the client credentials grant at /oauth/tokens.
func (s *Server) mintToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		GrantType    string          `json:"grant_type"`
		ClientID     string          `json:"client_id"`
		ClientSecret string          `json:"client_secret"`
		Scope        string          `json:"scope"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "The request body is not valid JSON.")
		return
	}
	if in.GrantType != "client_credentials" {
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "The authorization grant type is not supported.")
		return
	}
	if in.ClientID != ClientID || in.ClientSecret != ClientSecret {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "Client authentication failed due to unknown client, "+
			"no client authentication included, or unsupported authentication method.")
		return
	}
	scopes := map[string]bool{}
	for _, sc := range strings.Fields(in.Scope) {
		scopes[sc] = true
	}
	if len(scopes) == 0 {
		oauthError(w, http.StatusBadRequest, "invalid_scope", "The requested scope is invalid, unknown, or malformed.")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	t := token{userID: AdminUserID, scopes: scopes, minted: true}
	resp := map[string]any{"token_type": "bearer", "scope": in.Scope}
	if len(in.ExpiresIn) == 0 || string(in.ExpiresIn) == "null" {
		// OAuth clients created before 2026-04-30 mint tokens that never
		// expire when expires_in is left out.
		s.noExpiry++
	} else {
		n, err := strconv.Atoi(string(in.ExpiresIn))
		if err != nil || n < 300 || n > 172800 {
			oauthError(w, http.StatusBadRequest, "invalid_request", "expires_in must be between 300 and 172800 seconds.")
			return
		}
		t.expiry = s.Now().Add(time.Duration(n) * time.Second)
		resp["expires_in"] = n
	}
	s.minted++
	value := "fake-minted-" + strconv.Itoa(s.minted)
	s.tokens[value] = t
	resp["access_token"] = value
	writeJSON(w, http.StatusOK, resp)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]any{"error": code, "error_description": desc})
}

func (s *Server) usersMe(w http.ResponseWriter, r *http.Request) {
	tok := s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	u, ok := s.Store("users").Get(IDString(tok.userID))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "user", u)
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	var items []Object
	excludeDeleted := r.URL.Query().Get("exclude_deleted") == "true"
	for _, g := range s.Store("groups").All() {
		if excludeDeleted && Bool(g["deleted"], false) {
			continue
		}
		items = append(items, g)
	}
	s.WriteList(w, r, "groups", items)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "group")
	if !ok {
		return
	}
	name := strings.TrimSpace(Str(in["name"]))
	if name == "" {
		WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
		return
	}
	g := Object{
		"id": s.NewID(), "name": name, "description": "", "is_public": true, "default": false, "deleted": false,
		"created_at": s.stamp(), "updated_at": s.stamp(),
	}
	Merge(g, in, "id", "default", "deleted", "created_at", "updated_at")
	s.Store("groups").Put(IDString(g["id"]), g)
	WriteItem(w, http.StatusCreated, "group", g)
}

func (s *Server) getGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.Store("groups").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "group", g)
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.Store("groups").Get(r.PathValue("id"))
	if !ok || Bool(g["deleted"], false) {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "group")
	if !ok {
		return
	}
	if v, ok := in["name"]; ok && strings.TrimSpace(Str(v)) == "" {
		WriteInvalid(w, map[string]string{"name": "Name: cannot be blank"})
		return
	}
	if pub, ok := in["is_public"].(bool); ok && pub && !Bool(g["is_public"], true) {
		WriteInvalid(w, map[string]string{"is_public": "A private group can't be made public"})
		return
	}
	Merge(g, in, "id", "default", "deleted", "created_at", "updated_at")
	g["updated_at"] = s.stamp()
	WriteItem(w, http.StatusOK, "group", g)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := s.Store("groups").Get(r.PathValue("id"))
	if !ok || Bool(g["deleted"], false) {
		WriteNotFound(w)
		return
	}
	if Bool(g["default"], false) {
		WriteInvalid(w, map[string]string{"base": "The default group can't be deleted"})
		return
	}
	// Zendesk keeps deleted groups, marked deleted, for reporting.
	g["deleted"] = true
	g["updated_at"] = s.stamp()
	w.WriteHeader(http.StatusNoContent)
}
