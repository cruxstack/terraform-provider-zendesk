// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
)

const ruleTriggerSubscription = "conditional_ticket_events"

// ruleAuthFields are the data keys each authentication type needs.
var ruleAuthFields = map[string][]string{
	"basic_auth":   {"username", "password"},
	"bearer_token": {"token"},
	"api_key":      {"name", "value"},
}

// ruleWebhookID returns a new ULID-like webhook ID.
func (s *Server) ruleWebhookID() string {
	s.rules.webhookSeq++
	return fmt.Sprintf("01JFAKE%019d", s.rules.webhookSeq)
}

// ruleWebhookOut is a webhook as Zendesk returns it: credentials are never
// shown, except a basic auth user name.
func (s *Server) ruleWebhookOut(o Object) Object {
	out := Clone(o)
	if Str(out["description"]) == "" {
		delete(out, "description")
	}
	if h, ok := out["custom_headers"].(map[string]any); !ok || len(h) == 0 {
		delete(out, "custom_headers")
	}
	if c, ok := s.rules.creds[IDString(o["id"])]; ok {
		if auth, ok := out["authentication"].(map[string]any); ok && c["type"] == "basic_auth" {
			if data, ok := c["data"].(map[string]any); ok {
				auth["data"] = map[string]any{"username": data["username"]}
			}
		}
	}
	return out
}

func (s *Server) ruleListWebhooks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var items []Object
	for _, o := range s.Store(ruleWebhooks).All() {
		if v := q.Get("filter[name_contains]"); v != "" && !strings.Contains(Str(o["name"]), v) {
			continue
		}
		if v := q.Get("filter[status]"); v != "" && Str(o["status"]) != v {
			continue
		}
		items = append(items, s.ruleWebhookOut(o))
	}
	if key := q.Get("sort"); key == "name" || key == "status" {
		sort.SliceStable(items, func(i, j int) bool { return Str(items[i][key]) < Str(items[j][key]) })
	}
	s.WriteCursorList(w, r, "webhooks", items)
}

func (s *Server) ruleGetWebhook(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store(ruleWebhooks).Get(r.PathValue("id"))
	if !ok {
		ruleWebhookNotFound(w, r.PathValue("id"))
		return
	}
	WriteItem(w, http.StatusOK, "webhook", s.ruleWebhookOut(o))
}

func ruleWebhookNotFound(w http.ResponseWriter, id string) {
	ruleWriteErrors(w, http.StatusNotFound, "WebhookNotFound", "Webhook Not Found",
		"Webhook "+id+" could not be found")
}

func (s *Server) ruleCreateWebhook(w http.ResponseWriter, r *http.Request) {
	in, ok := DecodeItem(w, r, "webhook")
	if !ok {
		return
	}
	if lim := s.Quirks.Rules.WebhookLimit; lim > 0 && s.Store(ruleWebhooks).Len() >= lim {
		ruleWriteErrors(w, http.StatusForbidden, "WebhookLimitExceeded", "Webhook Limit Exceeded",
			"Account limit on number of webhooks has been reached")
		return
	}
	o, creds, ok := s.ruleBuildWebhook(w, in, nil)
	if !ok {
		return
	}
	id := s.ruleWebhookID()
	o["id"] = id
	o["created_at"], o["updated_at"] = s.stamp(), s.stamp()
	o["created_by"], o["updated_by"] = IDString(AdminUserID), IDString(AdminUserID)
	s.Store(ruleWebhooks).Put(id, o)
	if creds != nil {
		s.rules.creds[id] = creds
	}
	WriteItem(w, http.StatusCreated, "webhook", s.ruleWebhookOut(o))
}

// ruleUpdateWebhook replaces the webhook: attributes left out are cleared,
// and leaving out authentication removes it. It returns 204.
func (s *Server) ruleUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	old, ok := s.Store(ruleWebhooks).Get(id)
	if !ok {
		ruleWebhookNotFound(w, id)
		return
	}
	in, ok := DecodeItem(w, r, "webhook")
	if !ok {
		return
	}
	o, creds, ok := s.ruleBuildWebhook(w, in, old)
	if !ok {
		return
	}
	if s.Quirks.Rules.WebhookSubscriptionsFixed && !reflect.DeepEqual(ruleSortedStrings(o["subscriptions"]),
		ruleSortedStrings(old["subscriptions"])) {
		ruleWriteErrors(w, http.StatusBadRequest, "InvalidWebhookSubscriptions", "Invalid Webhook Subscriptions",
			"Webhook subscriptions can't be changed after the webhook is created")
		return
	}
	for _, k := range []string{"id", "created_at", "created_by"} {
		o[k] = old[k]
	}
	o["updated_at"], o["updated_by"] = s.stamp(), IDString(AdminUserID)
	s.Store(ruleWebhooks).Put(id, o)
	if creds == nil {
		delete(s.rules.creds, id)
	} else {
		s.rules.creds[id] = creds
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ruleDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.Store(ruleWebhooks).Get(id); !ok {
		ruleWebhookNotFound(w, id)
		return
	}
	if !s.Quirks.Rules.WebhookDeleteInUseAllowed {
		if users := s.ruleTriggersCalling(id); len(users) > 0 {
			ruleWriteErrors(w, http.StatusBadRequest, "WebhookInUse", "Webhook In Use",
				fmt.Sprintf("Webhook %s is used by triggers %s", id, strings.Join(users, ", ")))
			return
		}
	}
	s.Store(ruleWebhooks).Delete(id)
	delete(s.rules.creds, id)
	w.WriteHeader(http.StatusNoContent)
}

// ruleTriggersCalling lists the triggers with an action that calls the
// webhook.
func (s *Server) ruleTriggersCalling(webhookID string) []string {
	var ids []string
	for _, t := range s.Store(ruleTriggers).All() {
		for _, a := range ruleList(t["actions"]) {
			act, _ := a.(map[string]any)
			if Str(act["field"]) != "notification_webhook" {
				continue
			}
			if v := ruleList(act["value"]); len(v) > 0 && Str(v[0]) == webhookID {
				ids = append(ids, IDString(t["id"]))
				break
			}
		}
	}
	return ids
}

// ruleBuildWebhook validates a create or replace body and returns the new
// webhook and its credentials. old is the webhook being replaced, or nil.
// On failure it writes the error.
func (s *Server) ruleBuildWebhook(w http.ResponseWriter, in, old Object) (Object, Object, bool) {
	invalid := func(code, title, detail string) (Object, Object, bool) {
		ruleWriteErrors(w, http.StatusBadRequest, code, title, detail)
		return nil, nil, false
	}
	o := Object{}
	name := strings.TrimSpace(Str(in["name"]))
	if name == "" {
		return invalid("InvalidWebhookName", "Invalid Webhook Name", "Webhook name is required")
	}
	o["name"] = name
	endpoint := Str(in["endpoint"])
	if !strings.HasPrefix(endpoint, "https://") && !strings.HasPrefix(endpoint, "http://") {
		return invalid("InvalidWebhookEndpoint", "Invalid Webhook Endpoint", "Webhook endpoint must be a valid URL")
	}
	o["endpoint"] = endpoint
	checks := []struct {
		key, code, title string
		allowed          []string
	}{
		{"http_method", "InvalidWebhookHttpMethod", "Invalid Webhook HTTP Method", []string{"GET", "POST", "PUT", "PATCH", "DELETE"}},
		{"request_format", "InvalidWebhookRequestFormat", "Invalid Webhook Request Format", []string{"json", "xml", "form_encoded"}},
		{"status", "InvalidWebhookStatus", "Invalid Webhook Status", []string{"active", "inactive"}},
	}
	for _, c := range checks {
		v := Str(in[c.key])
		if !ruleOneOf(v, c.allowed) {
			return invalid(c.code, c.title, fmt.Sprintf("Webhook %s must be one of %s", c.key, strings.Join(c.allowed, ", ")))
		}
		o[c.key] = v
	}
	if d, ok := in["description"]; ok && d != nil {
		o["description"] = Str(d)
	} else {
		o["description"] = ""
	}

	subs := []any{}
	if raw, ok := in["subscriptions"]; ok && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return invalid("InvalidWebhookSubscriptions", "Invalid Webhook Subscriptions", "subscriptions must be an array")
		}
		trigger, events := false, false
		for _, v := range list {
			if Str(v) == ruleTriggerSubscription {
				trigger = true
			} else {
				events = true
			}
		}
		if trigger && events {
			return invalid("InvalidWebhookSubscriptions", "Invalid Webhook Subscriptions",
				"conditional_ticket_events can't be combined with event subscriptions")
		}
		if events && (o["http_method"] != "POST" || o["request_format"] != "json") {
			return invalid("InvalidWebhookSubscriptions", "Invalid Webhook Subscriptions",
				"Webhooks subscribed to events must use POST and json")
		}
		subs = list
	}
	o["subscriptions"] = subs

	switch h := in["custom_headers"].(type) {
	case map[string]any:
		for k, v := range h {
			if _, ok := v.(string); !ok {
				return invalid("InvalidWebhookCustomHeaders", "Invalid Webhook Custom Headers", "Header "+k+" must be a string")
			}
		}
		o["custom_headers"] = h
	case nil:
		_, sent := in["custom_headers"]
		if sent && old != nil && s.Quirks.Rules.WebhookNullHeadersIgnored {
			o["custom_headers"] = old["custom_headers"]
		}
	default:
		return invalid("InvalidWebhookCustomHeaders", "Invalid Webhook Custom Headers", "custom_headers must be an object")
	}

	auth, ok := in["authentication"].(map[string]any)
	if !ok {
		return o, nil, true
	}
	typ := Str(auth["type"])
	need, known := ruleAuthFields[typ]
	if !known {
		return invalid("InvalidWebhookAuthentication", "Invalid Webhook Authentication",
			"Authentication type must be basic_auth, bearer_token or api_key")
	}
	if Str(auth["add_position"]) != "header" {
		return invalid("InvalidWebhookAuthentication", "Invalid Webhook Authentication", "add_position must be header")
	}
	o["authentication"] = map[string]any{"type": typ, "add_position": "header"}
	data, sent := auth["data"].(map[string]any)
	if !sent {
		var prev Object
		if old != nil {
			prev = s.rules.creds[IDString(old["id"])]
		}
		if prev == nil || prev["type"] != typ {
			return invalid("InvalidWebhookAuthentication", "Invalid Webhook Authentication",
				"Authentication data is required for "+typ)
		}
		return o, prev, true
	}
	for _, k := range need {
		if Str(data[k]) == "" {
			return invalid("InvalidWebhookAuthentication", "Invalid Webhook Authentication",
				fmt.Sprintf("Authentication data %s is required for %s", k, typ))
		}
	}
	return o, Object{"type": typ, "data": data}, true
}

func ruleOneOf(v string, allowed []string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

func ruleSortedStrings(v any) []string {
	out := []string{}
	for _, it := range ruleList(v) {
		out = append(out, Str(it))
	}
	sort.Strings(out)
	return out
}

// ruleList returns v as a list, or nil.
func ruleList(v any) []any {
	l, _ := v.([]any)
	return l
}
