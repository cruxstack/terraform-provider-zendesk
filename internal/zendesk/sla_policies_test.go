// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func viewSeedSLA(srv *fake.Server, title string, position int64) string {
	return srv.Seed("sla_policies", fake.Object{
		"title": title, "description": "", "position": position,
		"filter": fake.Object{"all": []any{fake.Object{"field": "priority", "operator": "is", "value": "urgent"}}, "any": []any{}},
		"policy_metrics": []any{fake.Object{"priority": "urgent", "metric": "first_reply_time", "target": int64(30),
			"target_in_seconds": int64(1800), "business_hours": true}},
	})
}

func TestListSLAPoliciesPages(t *testing.T) {
	c, srv := ruleTestClient(t)
	srv.MaxPageSize = 2
	for i := int64(1); i <= 5; i++ {
		viewSeedSLA(srv, "p", i)
	}
	ps, err := List[SLAPolicy](context.Background(), c, SLAPolicies)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 5 {
		t.Fatalf("listed %d policies, want 5", len(ps))
	}
	m := ps[0].PolicyMetrics
	if len(m) != 1 || m[0].Target != 30 || m[0].TargetInSeconds != 1800 || !m[0].BusinessHours || len(ps[0].Filter.All) != 1 {
		t.Errorf("first policy %+v", ps[0])
	}
	if n := srv.CallCount("GET /api/v2/slas/policies"); n != 3 {
		t.Errorf("listed in %d pages, want 3", n)
	}
}

func TestReorderSLAPolicies(t *testing.T) {
	c, srv := ruleTestClient(t)
	a, b := viewSeedSLA(srv, "a", 1), viewSeedSLA(srv, "b", 2)
	ia, _ := fake.Int(a)
	ib, _ := fake.Int(b)
	if err := ReorderSLAPolicies(context.Background(), c, []int64{ib, ia}); err != nil {
		t.Fatal(err)
	}
	ps, err := List[SLAPolicy](context.Background(), c, SLAPolicies)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].ID != ib || ps[1].ID != ia {
		t.Errorf("policies after reorder: %+v", ps)
	}
}
