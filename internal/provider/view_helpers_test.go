// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

func viewStringList(ss ...string) types.List {
	els := make([]attr.Value, len(ss))
	for i, s := range ss {
		els[i] = types.StringValue(s)
	}
	return types.ListValueMust(types.StringType, els)
}

func TestViewExecutionFromAPI(t *testing.T) {
	api := zendesk.ViewExecution{
		Columns: []zendesk.ViewColumn{{ID: "status"}, {ID: "subject"}},
		GroupBy: "subject", GroupOrder: "asc", SortBy: "created", SortOrder: "desc",
	}
	// On import, Zendesk's names are kept.
	got := viewExecutionFromAPI(api, nil).Attributes()
	if !got["columns"].Equal(viewStringList("status", "subject")) || got["group_by"].(types.String).ValueString() != "subject" {
		t.Errorf("import: %v", got)
	}
	// The configured alias of an equivalent column is kept.
	prior := &viewExecutionModel{
		Columns: viewStringList("status", "description"),
		GroupBy: types.StringValue("description"),
		SortBy:  types.StringValue("updated"),
	}
	got = viewExecutionFromAPI(api, prior).Attributes()
	if !got["columns"].Equal(viewStringList("status", "description")) {
		t.Errorf("columns %v, want the configured alias", got["columns"])
	}
	if got["group_by"].(types.String).ValueString() != "description" {
		t.Errorf("group_by %v, want the configured alias", got["group_by"])
	}
	if got["sort_by"].(types.String).ValueString() != "created" {
		t.Errorf("sort_by %v, want Zendesk's value when it differs", got["sort_by"])
	}
	// A different number of columns is drift, in Zendesk's names.
	prior.Columns = viewStringList("description")
	got = viewExecutionFromAPI(api, prior).Attributes()
	if !got["columns"].Equal(viewStringList("status", "subject")) {
		t.Errorf("columns %v, want Zendesk's", got["columns"])
	}
}

func TestViewRestrictionFromAPI(t *testing.T) {
	if !viewRestrictionFromAPI(nil).IsNull() || !viewRestrictionFromAPI(&zendesk.ViewRestriction{}).IsNull() {
		t.Error("no restriction isn't null")
	}
	got := viewRestrictionFromAPI(&zendesk.ViewRestriction{Type: "Group", IDs: []string{"2", "1"}}).Attributes()
	want := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("1"), types.StringValue("2")})
	if got["type"].(types.String).ValueString() != "Group" || !got["ids"].Equal(want) {
		t.Errorf("restriction %v", got)
	}
}

func TestViewMergeKnown(t *testing.T) {
	obj := func(cols types.List, groupBy types.String) types.Object {
		return types.ObjectValueMust(viewExecutionAttrTypes, map[string]attr.Value{
			"columns": cols, "group_by": groupBy, "group_order": types.StringValue("asc"),
			"sort_by": types.StringValue("created"), "sort_order": types.StringValue("desc"),
		})
	}
	api := obj(viewStringList("status", "subject"), types.StringValue("status"))
	plan := obj(viewStringList("status", "description"), types.StringUnknown())
	got := viewMergeKnown(plan, api).Attributes()
	if !got["columns"].Equal(viewStringList("status", "description")) {
		t.Errorf("columns %v, want the planned value", got["columns"])
	}
	if got["group_by"].(types.String).ValueString() != "status" {
		t.Errorf("group_by %v, want Zendesk's value for an unknown", got["group_by"])
	}
	partly := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("status"), types.StringUnknown()})
	got = viewMergeKnown(obj(partly, types.StringValue("status")), api).Attributes()
	if !got["columns"].Equal(viewStringList("status", "subject")) {
		t.Errorf("columns %v, want Zendesk's value for a partly unknown list", got["columns"])
	}
	unknown := types.ObjectUnknown(viewExecutionAttrTypes)
	if !viewMergeKnown(unknown, api).Equal(api) {
		t.Error("an unknown plan doesn't give Zendesk's value")
	}
	null := types.ObjectNull(viewExecutionAttrTypes)
	if !viewMergeKnown(api, null).Equal(api) {
		t.Error("a null API value replaced a known plan")
	}
}

func TestViewSLAMetricsFromAPI(t *testing.T) {
	m := func(priority, metric string) viewSLAMetricModel {
		return viewSLAMetricModel{Priority: types.StringValue(priority), Metric: types.StringValue(metric)}
	}
	keys := func(ms []viewSLAMetricModel) string {
		out := make([]string, len(ms))
		for i, x := range ms {
			out[i] = x.key()
		}
		return strings.Join(out, ",")
	}
	api := []zendesk.SLAPolicyMetric{
		{Priority: "high", Metric: "first_reply_time", Target: 60},
		{Priority: "urgent", Metric: "first_reply_time", Target: 30, BusinessHours: true},
	}
	cases := []struct {
		name  string
		prior []viewSLAMetricModel
		want  string
	}{
		{"import", nil, "high/first_reply_time,urgent/first_reply_time"},
		{"prior order", []viewSLAMetricModel{m("urgent", "first_reply_time"), m("high", "first_reply_time")},
			"urgent/first_reply_time,high/first_reply_time"},
		{"other pairs", []viewSLAMetricModel{m("urgent", "first_reply_time"), m("low", "first_reply_time")},
			"high/first_reply_time,urgent/first_reply_time"},
		{"other count", []viewSLAMetricModel{m("urgent", "first_reply_time")},
			"high/first_reply_time,urgent/first_reply_time"},
	}
	for _, c := range cases {
		got := viewSLAMetricsFromAPI(api, c.prior)
		if keys(got) != c.want {
			t.Errorf("%s: %s, want %s", c.name, keys(got), c.want)
		}
	}
	got := viewSLAMetricsFromAPI(api, nil)
	if got[1].Target.ValueInt64() != 30 || !got[1].BusinessHours.ValueBool() || got[0].BusinessHours.ValueBool() {
		t.Errorf("values %+v", got)
	}
}

func TestViewOrderHelpers(t *testing.T) {
	if got := viewOrderPositions([]int64{3, 3, 1, 7, 7}); !reflect.DeepEqual(got, []int64{3, 4, 5, 7, 8}) {
		t.Errorf("viewOrderPositions = %v", got)
	}
	if got := viewOrderPositions(nil); len(got) != 0 {
		t.Errorf("viewOrderPositions(nil) = %v", got)
	}
	for _, c := range []struct {
		ids, prefix []string
		want        bool
	}{
		{[]string{"1", "2", "3"}, []string{"1", "2"}, true},
		{[]string{"1", "2", "3"}, []string{"2"}, false},
		{[]string{"1"}, []string{"1", "2"}, false},
		{[]string{"1"}, nil, true},
	} {
		if got := viewHasPrefix(c.ids, c.prefix); got != c.want {
			t.Errorf("viewHasPrefix(%v, %v) = %t", c.ids, c.prefix, got)
		}
	}
	type item struct{ id, pos int64 }
	items := []item{{5, 2}, {3, 1}, {1, 2}, {4, 0}}
	viewSortByPosition(items, func(i item) int64 { return i.pos }, func(i item) int64 { return i.id })
	if !reflect.DeepEqual(items, []item{{4, 0}, {3, 1}, {1, 2}, {5, 2}}) {
		t.Errorf("viewSortByPosition = %v", items)
	}
}

func TestViewSLAHint(t *testing.T) {
	for status, want := range map[int]bool{403: true, 404: true, 422: false, 500: false} {
		err := &zendesk.Error{Status: status}
		if got := viewSLAHint(err) != ""; got != want {
			t.Errorf("hint for %d: %t, want %t", status, got, want)
		}
	}
	base := errors.New("boom")
	if viewAPIError(&viewListError{base}) != base || viewAPIError(base) != base {
		t.Error("viewAPIError doesn't unwrap")
	}
}

func TestViewValidators(t *testing.T) {
	ctx := context.Background()
	condType := types.ObjectType{AttrTypes: map[string]attr.Type{"field": types.StringType}}
	cond := func(field string) attr.Value {
		return types.ObjectValueMust(condType.AttrTypes, map[string]attr.Value{"field": types.StringValue(field)})
	}
	list := func(fields ...string) types.List {
		els := make([]attr.Value, len(fields))
		for i, f := range fields {
			els[i] = cond(f)
		}
		return types.ListValueMust(condType, els)
	}
	listErr := func(v validator.List, l types.List) bool {
		resp := &validator.ListResponse{}
		v.ValidateList(ctx, validator.ListRequest{Path: path.Root("x"), ConfigValue: l}, resp)
		return resp.Diagnostics.HasError()
	}
	if listErr(viewAllValidator{}, list("current_tags", "status")) {
		t.Error("all with status failed")
	}
	if !listErr(viewAllValidator{}, list("current_tags")) {
		t.Error("all without a required field passed")
	}
	if listErr(viewAnyValidator{}, list("current_tags")) {
		t.Error("any with tags failed")
	}

	objErr := func(v validator.Object, at map[string]attr.Type, vals map[string]attr.Value) bool {
		resp := &validator.ObjectResponse{}
		v.ValidateObject(ctx, validator.ObjectRequest{Path: path.Root("x"), ConfigValue: types.ObjectValueMust(at, vals)}, resp)
		return resp.Diagnostics.HasError()
	}
	exec := func(groupBy, groupOrder string) map[string]attr.Value {
		return map[string]attr.Value{
			"columns": types.ListNull(types.StringType), "group_by": types.StringValue(groupBy),
			"group_order": types.StringValue(groupOrder), "sort_by": types.StringNull(), "sort_order": types.StringNull(),
		}
	}
	if objErr(viewExecutionValidator{}, viewExecutionAttrTypes, exec("status", "asc")) {
		t.Error("grouped execution failed")
	}
	if !objErr(viewExecutionValidator{}, viewExecutionAttrTypes, exec("", "asc")) {
		t.Error("group_order without group_by passed")
	}
	ids := func(ss ...string) types.Set {
		els := make([]attr.Value, len(ss))
		for i, s := range ss {
			els[i] = types.StringValue(s)
		}
		return types.SetValueMust(types.StringType, els)
	}
	restrict := func(typ string, s types.Set) map[string]attr.Value {
		return map[string]attr.Value{"type": types.StringValue(typ), "ids": s}
	}
	if objErr(viewRestrictionValidator{}, viewRestrictionAttrTypes, restrict("Group", ids("1", "2"))) {
		t.Error("group restriction with two groups failed")
	}
	if !objErr(viewRestrictionValidator{}, viewRestrictionAttrTypes, restrict("User", ids("1", "2"))) {
		t.Error("user restriction with two users passed")
	}
}
