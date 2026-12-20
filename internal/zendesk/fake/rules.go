// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"sort"
)

// RuleQuirks switches on rules behaviours the provider must cope with.
type RuleQuirks struct {
	// CategoriesDisabled turns trigger categories off for the account.
	CategoriesDisabled bool
	// CategoryLimit caps trigger categories; 0 means Zendesk's 500.
	CategoryLimit int
	// CategoryDeleteMovesInactive moves a deleted category's inactive
	// triggers to the first remaining category instead of deleting them.
	CategoryDeleteMovesInactive bool
	// TriggerPositionsGlobal numbers trigger positions across the account
	// instead of per category.
	TriggerPositionsGlobal bool
	// TriggerPositionsInserted makes a written position move the trigger
	// there, shifting the others, and renumbers positions from 1.
	TriggerPositionsInserted bool
	// TriggerListOmitsCategoryID leaves category_id out of trigger lists, as
	// the docs' list example does.
	TriggerListOmitsCategoryID bool
	// TriggerNumericValues stores all-digit string values as numbers.
	TriggerNumericValues bool
	// TriggerArraysUnwrapped stores one-element array values as scalars.
	TriggerArraysUnwrapped bool
	// TriggerWebhookBodyRewritten re-encodes JSON webhook bodies compactly
	// with sorted keys.
	TriggerWebhookBodyRewritten bool
	// WebhookNullHeadersIgnored keeps a webhook's headers when an update
	// sends custom_headers: null; {} still clears them.
	WebhookNullHeadersIgnored bool
	// WebhookSubscriptionsFixed refuses updates that change subscriptions.
	WebhookSubscriptionsFixed bool
	// WebhookDeleteInUseAllowed lets a webhook that triggers call be
	// deleted, leaving their actions dangling.
	WebhookDeleteInUseAllowed bool
	// WebhookLimit caps webhooks, as on trial accounts (10); 0 means none.
	WebhookLimit int

	// AutomationNumericValues stores all-digit string values of automations
	// as numbers.
	AutomationNumericValues bool
	// AutomationDefaultsLocked refuses updates to the default automations
	// Zendesk doesn't let admins delete.
	AutomationDefaultsLocked bool

	// MacroRestrictionEmptyObject returns restriction: {} for unrestricted
	// macros, as the docs' examples show, instead of null.
	MacroRestrictionEmptyObject bool
	// MacroRestrictionSingleID returns a one-group restriction as
	// {type, id}, without ids.
	MacroRestrictionSingleID bool
	// MacroEmptyDescriptionNull stores an empty macro description as null.
	MacroEmptyDescriptionNull bool
	// MacroBooleanValues stores "true" and "false" macro action values as
	// booleans.
	MacroBooleanValues bool
	// MacroListOmitsActions returns actions: [] in macro lists, as the docs'
	// list examples show.
	MacroListOmitsActions bool
}

// rulesState holds rules data that doesn't fit a Store.
type rulesState struct {
	// creds are each webhook's credentials, which responses never show.
	creds      map[string]Object
	webhookSeq int
	// locked are default automations Zendesk doesn't let admins delete.
	locked map[string]bool
}

// Store kinds of the rules area.
const (
	ruleWebhooks    = "webhooks"
	ruleCategories  = "trigger_categories"
	ruleTriggers    = "triggers"
	ruleAutomations = "automations"
	ruleMacros      = "macros"
)

// DefaultTriggerCategoryName is the category the account's standard
// triggers are in, and where new triggers go without a category_id.
const DefaultTriggerCategoryName = "Notifications"

func (s *Server) registerRules() {
	s.rules.creds = map[string]Object{}
	s.ruleSeed()
	s.ruleSeedAutomations()
	s.ruleSeedMacros()

	s.Handle("GET /api/v2/webhooks", s.ruleListWebhooks)
	s.Handle("POST /api/v2/webhooks", s.ruleCreateWebhook)
	s.Handle("GET /api/v2/webhooks/{id}", s.ruleGetWebhook)
	s.Handle("PUT /api/v2/webhooks/{id}", s.ruleUpdateWebhook)
	s.Handle("DELETE /api/v2/webhooks/{id}", s.ruleDeleteWebhook)

	s.Handle("GET /api/v2/trigger_categories", s.ruleListCategories)
	s.Handle("POST /api/v2/trigger_categories", s.ruleCreateCategory)
	s.Handle("GET /api/v2/trigger_categories/{id}", s.ruleGetCategory)
	s.Handle("PATCH /api/v2/trigger_categories/{id}", s.rulePatchCategory)
	s.Handle("DELETE /api/v2/trigger_categories/{id}", s.ruleDeleteCategory)

	s.Handle("GET /api/v2/triggers", s.ruleListTriggers)
	s.Handle("POST /api/v2/triggers", s.ruleCreateTrigger)
	s.Handle("PUT /api/v2/triggers/update_many", s.ruleUpdateManyTriggers)
	s.Handle("GET /api/v2/triggers/{id}", s.ruleGetTrigger)
	s.Handle("PUT /api/v2/triggers/{id}", s.ruleUpdateTrigger)
	s.Handle("DELETE /api/v2/triggers/{id}", s.ruleDeleteTrigger)

	s.Handle("GET /api/v2/automations", s.ruleListAutomations)
	s.Handle("POST /api/v2/automations", s.ruleCreateAutomation)
	s.Handle("GET /api/v2/automations/{id}", s.ruleGetAutomation)
	s.Handle("PUT /api/v2/automations/{id}", s.ruleUpdateAutomation)
	s.Handle("DELETE /api/v2/automations/{id}", s.ruleDeleteAutomation)

	s.Handle("GET /api/v2/macros", s.ruleListMacros)
	s.Handle("POST /api/v2/macros", s.ruleCreateMacro)
	s.Handle("GET /api/v2/macros/{id}", s.ruleGetMacro)
	s.Handle("PUT /api/v2/macros/{id}", s.ruleUpdateMacro)
	s.Handle("DELETE /api/v2/macros/{id}", s.ruleDeleteMacro)
}

// ruleSeed adds the default category and some of Zendesk's standard
// triggers.
func (s *Server) ruleSeed() {
	now := s.stamp()
	catID := IDString(s.NewID())
	s.Store(ruleCategories).Put(catID, Object{
		"id": catID, "name": DefaultTriggerCategoryName, "position": int64(0), "created_at": now, "updated_at": now,
	})
	standard := []struct {
		title      string
		conditions []any
		recipient  string
	}{
		{"Notify requester and CCs of received request", []any{
			Object{"field": "update_type", "value": "Create"},
			Object{"field": "status", "operator": "is_not", "value": "solved"},
		}, "requester_and_ccs"},
		{"Notify all agents of received request", []any{
			Object{"field": "update_type", "value": "Create"},
		}, "all_agents"},
		{"Notify assignee of assignment", []any{
			Object{"field": "assignee_id", "operator": "changed"},
			Object{"field": "assignee_id", "operator": "is_not", "value": "current_user"},
		}, "assignee_id"},
	}
	for i, st := range standard {
		id := s.NewID()
		s.Store(ruleTriggers).Put(IDString(id), Object{
			"id": id, "title": st.title, "raw_title": st.title, "description": "", "active": true,
			"position": int64(i + 1), "default": true, "category_id": catID,
			"conditions": Object{"all": st.conditions, "any": []any{}},
			"actions": []any{Object{"field": "notification_user", "value": []any{
				st.recipient, "[{{ticket.account}}] {{ticket.title}}", "{{ticket.comments_formatted}}",
			}}},
			"created_at": now, "updated_at": now,
		})
	}
}

// WebhookCredentials returns a copy of the credentials Zendesk holds for a
// webhook: type and data, as last sent.
func (s *Server) WebhookCredentials(id string) (Object, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.rules.creds[id]
	if !ok {
		return nil, false
	}
	return Clone(c), true
}

// ruleWriteErrors writes the {"errors": [...]} shape the webhook and
// trigger category APIs use.
func ruleWriteErrors(w http.ResponseWriter, status int, code, title, detail string) {
	e := map[string]any{"code": code, "title": title}
	if detail != "" {
		e["detail"] = detail
	}
	writeJSON(w, status, map[string]any{"errors": []any{e}})
}

// ruleSortedCategories returns categories by position, then age.
func (s *Server) ruleSortedCategories() []Object {
	items := s.Store(ruleCategories).All()
	sort.SliceStable(items, func(i, j int) bool {
		a, _ := Int(items[i]["position"])
		b, _ := Int(items[j]["position"])
		return a < b
	})
	return items
}
