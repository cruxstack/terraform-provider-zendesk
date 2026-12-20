// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"net/http"
	"sort"
	"strings"
)

// viewSLAPriorities rank the priorities a policy metric targets.
var viewSLAPriorities = map[string]int{"low": 0, "normal": 1, "high": 2, "urgent": 3}

var viewSLAMetrics = map[string]bool{
	"agent_work_time": true, "first_reply_time": true, "next_reply_time": true, "pausable_update_time": true,
	"periodic_update_time": true, "requester_wait_time": true, "total_resolution_time": true,
}

// viewSLAGated writes the plan-gated error when SLAs aren't on the account's
// plan.
func (s *Server) viewSLAGated(w http.ResponseWriter) bool {
	switch s.Quirks.Views.SLAPlanGated {
	case 0:
		return false
	case http.StatusNotFound:
		WriteError(w, http.StatusNotFound, "InvalidEndpoint", "Not found")
	default:
		WriteError(w, s.Quirks.Views.SLAPlanGated, "Forbidden",
			"You do not have access to this page. Please contact the account owner of this help desk for further help.")
	}
	return true
}

// viewSLASorted returns policies by position, then ID.
func (s *Server) viewSLASorted() []Object {
	items := s.Store(viewSLAPolicies).All()
	SortBy(items, "position")
	return items
}

func (s *Server) viewSLAOut(p Object) Object {
	out := Clone(p)
	out["url"] = s.URL + "/api/v2/slas/policies/" + IDString(p["id"])
	if s.Quirks.Views.SLAMetricsSorted {
		metrics := viewAnyList(out["policy_metrics"])
		sort.SliceStable(metrics, func(i, j int) bool {
			a, _ := metrics[i].(map[string]any)
			b, _ := metrics[j].(map[string]any)
			if pa, pb := viewSLAPriorities[Str(a["priority"])], viewSLAPriorities[Str(b["priority"])]; pa != pb {
				return pa < pb
			}
			return Str(a["metric"]) < Str(b["metric"])
		})
	}
	return out
}

func (s *Server) viewSLAList(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	var items []Object
	for _, p := range s.viewSLASorted() {
		items = append(items, s.viewSLAOut(p))
	}
	s.WriteOffsetList(w, r, "sla_policies", items)
}

func (s *Server) viewSLAGet(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	p, ok := s.Store(viewSLAPolicies).Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "sla_policy", s.viewSLAOut(p))
}

func (s *Server) viewSLACreate(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	in, ok := DecodeItem(w, r, "sla_policy")
	if !ok {
		return
	}
	p := Object{"description": "", "policy_metrics": []any{}}
	if !s.viewSLAApply(w, p, in, true) {
		return
	}
	p["id"] = s.NewID()
	p["created_at"], p["updated_at"] = s.stamp(), s.stamp()
	s.Store(viewSLAPolicies).Put(IDString(p["id"]), p)
	WriteItem(w, http.StatusCreated, "sla_policy", s.viewSLAOut(p))
}

func (s *Server) viewSLAUpdate(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	id := r.PathValue("id")
	cur, ok := s.Store(viewSLAPolicies).Get(id)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "sla_policy")
	if !ok {
		return
	}
	p := Clone(cur)
	if !s.viewSLAApply(w, p, in, false) {
		return
	}
	p["updated_at"] = s.stamp()
	s.Store(viewSLAPolicies).Put(id, p)
	WriteItem(w, http.StatusOK, "sla_policy", s.viewSLAOut(p))
}

func (s *Server) viewSLADelete(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	if !s.Store(viewSLAPolicies).Delete(r.PathValue("id")) {
		WriteNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// viewSLAApply validates in and applies it to p. The filter and the metrics
// are replaced whole. On failure it writes a 422 and returns false.
func (s *Server) viewSLAApply(w http.ResponseWriter, p, in Object, creating bool) bool {
	invalid := func(field, msg string) bool {
		WriteInvalid(w, map[string]string{field: msg})
		return false
	}
	if t, ok := in["title"]; ok || creating {
		if strings.TrimSpace(Str(t)) == "" {
			return invalid("title", "Title: cannot be blank")
		}
		p["title"] = Str(t)
	}
	if d, ok := in["description"]; ok {
		p["description"] = Str(d)
	}
	if f, ok := in["filter"]; ok || creating {
		m, ok := f.(map[string]any)
		if !ok {
			return invalid("filter", "Filter: cannot be blank")
		}
		filter := Object{}
		for _, key := range []string{"all", "any"} {
			list, msg := s.viewConditionsIn(m[key], "Filter")
			if msg != "" {
				return invalid("filter", msg)
			}
			filter[key] = list
		}
		p["filter"] = filter
	}
	if v, ok := in["policy_metrics"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return invalid("policy_metrics", "Policy metrics: must be an array")
		}
		seen := map[string]bool{}
		metrics := make([]any, 0, len(list))
		for _, it := range list {
			m, ok := it.(map[string]any)
			if !ok {
				return invalid("policy_metrics", "Policy metrics: each metric must be an object")
			}
			priority, metric := Str(m["priority"]), Str(m["metric"])
			if _, ok := viewSLAPriorities[priority]; !ok {
				return invalid("policy_metrics", "Policy metrics: priority "+priority+" is not valid")
			}
			if !viewSLAMetrics[metric] {
				return invalid("policy_metrics", "Policy metrics: metric "+metric+" is not valid")
			}
			if seen[priority+"/"+metric] {
				return invalid("policy_metrics", "Policy metrics: "+metric+" is set twice for "+priority+" priority")
			}
			seen[priority+"/"+metric] = true
			target, ok := Int(m["target"])
			if !ok || target <= 0 {
				return invalid("policy_metrics", "Policy metrics: target must be a positive number of minutes")
			}
			bh := false
			if b, ok := m["business_hours"]; ok && b != nil {
				v, isBool := b.(bool)
				if !isBool {
					return invalid("policy_metrics", "Policy metrics: business_hours must be true or false")
				}
				bh = v
			}
			metrics = append(metrics, Object{
				"priority": priority, "metric": metric, "target": target, "target_in_seconds": target * 60,
				"business_hours": bh,
			})
		}
		p["policy_metrics"] = metrics
	}
	if v, ok := in["position"]; ok && v != nil {
		n, ok := Int(v)
		if !ok {
			return invalid("position", "Position: must be an integer")
		}
		p["position"] = n
	} else if creating {
		var last int64
		for _, o := range s.Store(viewSLAPolicies).All() {
			if n, _ := Int(o["position"]); n > last {
				last = n
			}
		}
		p["position"] = last + 1
	}
	return true
}

// viewSLAReorder puts the listed policies first, in order, and the others
// after them in their current order.
func (s *Server) viewSLAReorder(w http.ResponseWriter, r *http.Request) {
	if s.viewSLAGated(w) {
		return
	}
	body, ok := DecodeBody(w, r)
	if !ok {
		return
	}
	list, ok := body["sla_policy_ids"].([]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter sla_policy_ids is required")
		return
	}
	listed := map[string]bool{}
	order := make([]Object, 0, len(list))
	for _, it := range list {
		id := IDString(it)
		p, ok := s.Store(viewSLAPolicies).Get(id)
		if !ok {
			WriteInvalid(w, map[string]string{"sla_policy_ids": "SLA policy " + id + " doesn't exist"})
			return
		}
		if listed[id] {
			WriteInvalid(w, map[string]string{"sla_policy_ids": "SLA policy " + id + " is listed twice"})
			return
		}
		listed[id] = true
		order = append(order, p)
	}
	for _, p := range s.viewSLASorted() {
		if listed[IDString(p["id"])] {
			continue
		}
		if s.Quirks.Views.SLAReorderRequiresAll {
			WriteInvalid(w, map[string]string{"sla_policy_ids": "SLA policy ids must list every policy"})
			return
		}
		order = append(order, p)
	}
	viewRenumber(order)
	writeJSON(w, http.StatusOK, nil)
}
