// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestViewUnmarshal(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		exec     ViewExecution
		restrict *ViewRestriction
		complete bool
	}{
		{
			name: "flat keys",
			in: `{"id":1,"conditions":{"all":[],"any":[]},"restriction":null,
				"execution":{"columns":[{"id":"status","title":"Status"},{"id":360001,"title":"Plan"}],
				"group_by":"assignee","group_order":"asc","sort_by":360001,"sort_order":"desc"}}`,
			exec: ViewExecution{
				Columns: []ViewColumn{{ID: "status", Title: "Status"}, {ID: "360001", Title: "Plan"}},
				GroupBy: "assignee", GroupOrder: "asc", SortBy: "360001", SortOrder: "desc",
			},
			complete: true,
		},
		{
			name: "group and sort objects",
			in: `{"id":1,"conditions":{"all":[]},"restriction":{"type":"Group","ids":[10,"11"]},
				"execution":{"columns":["status","subject"],"group":{"id":"status","order":"asc"},
				"sort":{"id":360001,"order":"desc"}}}`,
			exec: ViewExecution{
				Columns: []ViewColumn{{ID: "status"}, {ID: "subject"}},
				GroupBy: "status", GroupOrder: "asc", SortBy: "360001", SortOrder: "desc",
			},
			restrict: &ViewRestriction{Type: "Group", IDs: []string{"10", "11"}},
			complete: true,
		},
		{
			name:     "restriction with id",
			in:       `{"id":1,"conditions":{},"execution":{},"restriction":{"type":"User","id":7}}`,
			restrict: &ViewRestriction{Type: "User", IDs: []string{"7"}},
			complete: true,
		},
		{
			name: "list entry without details",
			in:   `{"id":1,"title":"Open"}`,
		},
		{
			name: "restriction missing",
			in:   `{"id":1,"conditions":{},"execution":{}}`,
		},
		{
			name: "conditions null",
			in:   `{"id":1,"conditions":null,"execution":{},"restriction":null}`,
		},
	}
	for _, c := range cases {
		var v View
		if err := json.Unmarshal([]byte(c.in), &v); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if v.ID != 1 || v.Complete != c.complete {
			t.Errorf("%s: ID %d, complete %t, want complete %t", c.name, v.ID, v.Complete, c.complete)
		}
		if !reflect.DeepEqual(v.Execution, c.exec) {
			t.Errorf("%s: execution %+v, want %+v", c.name, v.Execution, c.exec)
		}
		if !reflect.DeepEqual(v.Restriction, c.restrict) {
			t.Errorf("%s: restriction %+v, want %+v", c.name, v.Restriction, c.restrict)
		}
	}
	if (View{Title: "Plain"}).DisplayTitle() != "Plain" {
		t.Error("DisplayTitle ignores title without raw_title")
	}
	if (View{Title: "Rendered", RawTitle: "{{dc.queue}}"}).DisplayTitle() != "{{dc.queue}}" {
		t.Error("DisplayTitle doesn't prefer raw_title")
	}
}

func TestViewWriteBody(t *testing.T) {
	all := []any{map[string]any{"field": "status", "operator": "is", "value": "open"}}
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{
			name: "read shape",
			in: map[string]any{
				"title":      "Open",
				"active":     false,
				"conditions": map[string]any{"all": all, "any": []any{}},
				"execution": map[string]any{"columns": []string{"status", "360001"}, "group_by": "360001",
					"group_order": "asc", "sort_by": "created"},
				"restriction": map[string]any{"type": "Group", "ids": []string{"10", "11"}},
			},
			want: `{"active":false,"all":[{"field":"status","operator":"is","value":"open"}],"any":[],` +
				`"output":{"columns":["status",360001],"group_by":360001,"group_order":"asc","sort_by":"created"},` +
				`"restriction":{"ids":[10,11],"type":"Group"},"title":"Open"}`,
		},
		{
			name: "user restriction",
			in:   map[string]any{"restriction": map[string]any{"type": "User", "ids": []string{"7"}}},
			want: `{"restriction":{"id":7,"type":"User"}}`,
		},
		{
			name: "cleared",
			in:   map[string]any{"restriction": nil, "execution": map[string]any{"group_by": nil}},
			want: `{"output":{"group_by":null},"restriction":null}`,
		},
		{
			name: "conditions without any",
			in:   map[string]any{"conditions": map[string]any{"all": all}},
			want: `{"all":[{"field":"status","operator":"is","value":"open"}]}`,
		},
	}
	for _, c := range cases {
		b, err := json.Marshal(ViewWriteBody(c.in))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(b) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, b, c.want)
		}
	}
}

func viewSeed(srv *fake.Server, title string) string {
	return srv.Seed("views", fake.Object{
		"title": title, "raw_title": title, "description": "", "active": true, "default": false,
		"position": int64(10), "restriction": nil,
		"conditions": fake.Object{"all": []any{fake.Object{"field": "status", "operator": "is", "value": "open"}}, "any": []any{}},
		"execution":  fake.Object{"columns": []any{"status"}, "sort_by": "created", "sort_order": "desc"},
	})
}

func TestFindViewReadsDetails(t *testing.T) {
	c, srv := ruleTestClient(t)
	srv.Quirks.Views.ViewListOmitsDetails = true
	id := viewSeed(srv, "Open tickets")
	v, err := FindView(context.Background(), c, id)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Complete || len(v.Conditions.All) != 1 || len(v.Execution.Columns) != 1 || v.Execution.SortBy != "created" {
		t.Errorf("FindView returned %+v", v)
	}
	if n := srv.CallCount("GET /api/v2/views/{id}"); n != 1 {
		t.Errorf("read the view directly %d times, want 1", n)
	}
}

func TestUpdateViewReadsBack(t *testing.T) {
	c, srv := ruleTestClient(t)
	srv.Quirks.Views.ViewWriteResponseMinimal = true
	id := viewSeed(srv, "Open tickets")
	v, err := UpdateView(context.Background(), c, id, map[string]any{
		"description": "",
		"execution":   map[string]any{"columns": []string{"status", "priority"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Complete || len(v.Execution.Columns) != 2 || v.Execution.Columns[1].ID != "priority" {
		t.Errorf("UpdateView returned %+v", v)
	}
	if n := srv.CallCount("GET /api/v2/views/{id}"); n != 1 {
		t.Errorf("read the view back %d times, want 1", n)
	}
	for _, call := range srv.Calls() {
		if call.Route == "PUT /api/v2/views/{id}" && !strings.Contains(string(call.Body), `"output":{"columns":["status","priority"]}`) {
			t.Errorf("update body %s", call.Body)
		}
	}

	srv.Quirks.Views.ViewWriteResponseMinimal = false
	if _, err := UpdateView(context.Background(), c, id, map[string]any{"active": false}); err != nil {
		t.Fatal(err)
	}
	if n := srv.CallCount("GET /api/v2/views/{id}"); n != 1 {
		t.Errorf("read a complete response back again: %d reads", n)
	}
}

func TestUpdateManyViews(t *testing.T) {
	c, srv := ruleTestClient(t)
	a, b := viewSeed(srv, "a"), viewSeed(srv, "b")
	if err := UpdateManyViews(context.Background(), c, []map[string]any{
		{"id": a, "position": 30}, {"id": b, "position": 20},
	}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{a: 30, b: 20} {
		o, _ := srv.Object("views", id)
		if pos, _ := fake.Int(o["position"]); pos != want {
			t.Errorf("view %s at position %d, want %d", id, pos, want)
		}
	}
	err := UpdateManyViews(context.Background(), c, make([]map[string]any, MaxViewsPerUpdateMany+1))
	if err == nil || !strings.Contains(err.Error(), "at most 100") {
		t.Errorf("an oversized update_many returned %v", err)
	}
}
