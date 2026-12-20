// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

// ViewQuirks switches on view and SLA policy behaviours the provider must
// cope with.
type ViewQuirks struct {
	// ViewListOmitsDetails leaves conditions, execution and restriction out
	// of view lists, as the docs' list examples suggest.
	ViewListOmitsDetails bool
	// ViewWriteResponseMinimal makes view creates and updates return only
	// id, title, active and conditions, as the docs' create example does.
	ViewWriteResponseMinimal bool
	// ViewColumnAliases returns the description (Subject) column as
	// "subject".
	ViewColumnAliases bool
	// ViewExecutionObjectsOnly describes grouping and sorting only with the
	// group and sort objects, without group_by, group_order, sort_by and
	// sort_order.
	ViewExecutionObjectsOnly bool
	// ViewOutputReplaced makes an update's output replace the execution
	// whole: keys left out fall back to the defaults.
	ViewOutputReplaced bool
	// ViewAllClearsAny clears any conditions when an update sends all
	// without any.
	ViewAllClearsAny bool
	// ViewRestrictionOmittedClears clears the restriction when an update
	// leaves it out.
	ViewRestrictionOmittedClears bool
	// ViewPositionsInserted makes a written position move the view there,
	// shifting the others, and renumbers positions from 1.
	ViewPositionsInserted bool
	// ConditionNumericValues stores all-digit string values of view
	// conditions and SLA policy filters as numbers.
	ConditionNumericValues bool
	// SLAPlanGated makes every SLA policy endpoint fail with this status
	// (403 or 404), as on plans without SLAs; 0 means available.
	SLAPlanGated int
	// SLAMetricsSorted returns policy metrics sorted by priority and metric
	// instead of in the order sent.
	SLAMetricsSorted bool
	// SLAReorderRequiresAll refuses a reorder that doesn't list every
	// policy.
	SLAReorderRequiresAll bool
}

// Store kinds of the views area.
const (
	viewViews       = "views"
	viewSLAPolicies = "sla_policies"
)

var (
	viewCustomFieldRE = regexp.MustCompile(`^custom_fields_([0-9]+)$`)
	viewDigitsRE      = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	viewDynamicRE     = regexp.MustCompile(`\{\{dc\.([A-Za-z0-9_]+)\}\}`)
)

func (s *Server) registerViews() {
	s.viewSeed()

	s.Handle("GET /api/v2/views", s.viewList)
	s.Handle("POST /api/v2/views", s.viewCreate)
	s.Handle("PUT /api/v2/views/update_many", s.viewUpdateMany)
	s.Handle("GET /api/v2/views/{id}", s.viewGet)
	s.Handle("PUT /api/v2/views/{id}", s.viewUpdate)
	s.Handle("DELETE /api/v2/views/{id}", s.viewDelete)

	s.Handle("GET /api/v2/slas/policies", s.viewSLAList)
	s.Handle("POST /api/v2/slas/policies", s.viewSLACreate)
	s.Handle("PUT /api/v2/slas/policies/reorder", s.viewSLAReorder)
	s.Handle("GET /api/v2/slas/policies/{id}", s.viewSLAGet)
	s.Handle("PUT /api/v2/slas/policies/{id}", s.viewSLAUpdate)
	s.Handle("DELETE /api/v2/slas/policies/{id}", s.viewSLADelete)
}

// viewCaller returns the user the request acts as.
func (s *Server) viewCaller(r *http.Request) int64 {
	return s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")].userID
}

// viewConditionsIn validates a list of conditions and stores values as the
// quirks say.
func (s *Server) viewConditionsIn(v any, what string) ([]any, string) {
	if v == nil {
		return []any{}, ""
	}
	list, ok := v.([]any)
	if !ok {
		return nil, what + ": must be an array"
	}
	out := make([]any, 0, len(list))
	for _, it := range list {
		c, ok := it.(map[string]any)
		if !ok {
			return nil, what + ": each condition must be an object"
		}
		field := Str(c["field"])
		if field == "" {
			return nil, what + ": field cannot be blank"
		}
		if m := viewCustomFieldRE.FindStringSubmatch(field); m != nil {
			if _, ok := s.Store("ticket_fields").Get(m[1]); !ok {
				return nil, "Ticket field " + m[1] + " doesn't exist"
			}
		}
		if field == "group_id" {
			if g := IDString(c["value"]); viewDigitsRE.MatchString(g) {
				if grp, ok := s.Store("groups").Get(g); !ok || Bool(grp["deleted"], false) {
					return nil, "Group " + g + " doesn't exist"
				}
			}
		}
		item := Object{"field": field}
		if op, ok := c["operator"]; ok {
			item["operator"] = op
		}
		if val, ok := c["value"]; ok {
			if str, ok := val.(string); ok && s.Quirks.Views.ConditionNumericValues && viewDigitsRE.MatchString(str) {
				val = json.Number(str)
			}
			item["value"] = val
		}
		out = append(out, item)
	}
	return out, ""
}

func viewAnyList(v any) []any {
	l, _ := v.([]any)
	return l
}

// viewRenumber numbers objects from 1 in order.
func viewRenumber(list []Object) {
	for i, o := range list {
		o["position"] = int64(i + 1)
	}
}
