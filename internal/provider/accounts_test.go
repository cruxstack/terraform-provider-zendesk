// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// acctConfigAs is e.config with the provider acting through token.
func (e *testEnv) acctConfigAs(token, hcl string, args ...any) string {
	return fmt.Sprintf("provider \"zendesk\" {\n  subdomain    = %q\n  access_token = %q\n}\n", fake.Subdomain, token) +
		fmt.Sprintf(hcl, args...)
}

// acctLastBody decodes the body of the last call to route.
func (e *testEnv) acctLastBody(route string) (map[string]any, error) {
	calls := e.Fake.Calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Route != route {
			continue
		}
		var body map[string]any
		dec := json.NewDecoder(bytes.NewReader(calls[i].Body))
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			return nil, fmt.Errorf("decoding the body of %s: %w", route, err)
		}
		return body, nil
	}
	return nil, fmt.Errorf("no call to %s", route)
}

// acctCheckLastItem runs fn on the object under key in the last call to
// route.
func (e *testEnv) acctCheckLastItem(route, key string, fn func(item map[string]any) error) resource.TestCheckFunc {
	return func(*terraform.State) error {
		body, err := e.acctLastBody(route)
		if err != nil {
			return err
		}
		item, ok := body[key].(map[string]any)
		if !ok {
			return fmt.Errorf("the last call to %s has no %q object: %v", route, key, body)
		}
		return fn(item)
	}
}

// acctCheckGone checks that kind id is no longer in the fake.
func (e *testEnv) acctCheckGone(kind string, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object(kind, *id); ok {
			return fmt.Errorf("%s %s is still in the fake", kind, *id)
		}
		return nil
	}
}

func TestAcctRawOr(t *testing.T) {
	if got := acctRawOr("{{dc.x}}", "X"); got != "{{dc.x}}" {
		t.Errorf("raw set: got %q", got)
	}
	if got := acctRawOr("", "X"); got != "X" {
		t.Errorf("raw empty: got %q", got)
	}
}

func TestAcctStringOrEmpty(t *testing.T) {
	s := "x"
	if got := acctStringOrEmpty(&s); got.ValueString() != "x" || got.IsNull() {
		t.Errorf("set: got %v", got)
	}
	if got := acctStringOrEmpty(nil); got.IsNull() || got.ValueString() != "" {
		t.Errorf("nil: got %v, want \"\"", got)
	}
}

func TestAcctSpaceList(t *testing.T) {
	for _, tc := range []struct {
		in   *string
		want []string
	}{
		{nil, nil},
		{acctPtr(""), nil},
		{acctPtr("   "), nil},
		{acctPtr(" 10.0.0.0/8  192.168.1.* "), []string{"10.0.0.0/8", "192.168.1.*"}},
	} {
		got := acctSpaceList(tc.in)
		if got.IsNull() {
			t.Fatalf("acctSpaceList returned null")
		}
		var vals []string
		for _, v := range got.Elements() {
			vals = append(vals, v.(types.String).ValueString())
		}
		if strings.Join(vals, ",") != strings.Join(tc.want, ",") {
			t.Errorf("acctSpaceList(%v) = %v, want %v", tc.in, vals, tc.want)
		}
	}
}

func TestAcctIDList(t *testing.T) {
	got := acctIDList([]int64{360000000001, 7})
	want := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("360000000001"), types.StringValue("7")})
	if !got.Equal(want) {
		t.Errorf("acctIDList = %v, want %v", got, want)
	}
	if got := acctIDList(nil); got.IsNull() || len(got.Elements()) != 0 {
		t.Errorf("acctIDList(nil) = %v, want an empty list", got)
	}
}

func TestAcctAddAPIError(t *testing.T) {
	for _, tc := range []struct {
		status   int
		wantHint bool
	}{
		{http.StatusForbidden, true},
		{http.StatusNotFound, true},
		{http.StatusUnprocessableEntity, false},
	} {
		var diags diag.Diagnostics
		err := &zendesk.Error{Method: "GET", Path: "/api/v2/custom_roles", Status: tc.status, Kind: acctKindOf(tc.status)}
		acctAddAPIError(&diags, "Listing failed", err, "HINT")
		if len(diags) != 1 {
			t.Fatalf("%d: %d diagnostics", tc.status, len(diags))
		}
		detail := diags[0].Detail()
		if got := strings.HasPrefix(detail, "HINT\n\n"); got != tc.wantHint {
			t.Errorf("%d: hint first = %t, want %t: %q", tc.status, got, tc.wantHint, detail)
		}
		if !strings.Contains(detail, fmt.Sprintf("HTTP %d", tc.status)) {
			t.Errorf("%d: detail lacks the API error: %q", tc.status, detail)
		}
	}
	var diags diag.Diagnostics
	acctAddAPIError(&diags, "Listing failed", errors.New("plain"), "HINT")
	if d := diags[0].Detail(); d != "plain" {
		t.Errorf("non-API error detail = %q", d)
	}
	diags = nil
	acctAddAPIError(&diags, "Listing failed", &zendesk.Error{Status: 403, Kind: zendesk.KindForbidden}, "")
	if d := diags[0].Detail(); strings.HasPrefix(d, "\n") {
		t.Errorf("empty hint left a blank first line: %q", d)
	}
}

func acctKindOf(status int) zendesk.Kind {
	switch status {
	case http.StatusForbidden:
		return zendesk.KindForbidden
	case http.StatusNotFound:
		return zendesk.KindNotFound
	}
	return zendesk.KindInvalid
}

func TestAcctBrandBody(t *testing.T) {
	m := brandModel{
		Name: types.StringValue("Acme"), Subdomain: types.StringValue("acme"), HostMapping: types.StringValue(""),
		Active: types.BoolValue(false), SignatureTemplate: types.StringValue(""),
	}
	body := m.body()
	if v, ok := body["host_mapping"]; !ok || v != nil {
		t.Errorf("host_mapping \"\" sent as %v (present %t), want null", v, ok)
	}
	if body["active"] != false || body["signature_template"] != "" {
		t.Errorf("false and \"\" not sent: %v", body)
	}
	m.HostMapping = types.StringValue("help.example.com")
	if body := m.body(); body["host_mapping"] != "help.example.com" {
		t.Errorf("host_mapping = %v", body["host_mapping"])
	}
	m.HostMapping, m.Active, m.SignatureTemplate = types.StringUnknown(), types.BoolNull(), types.StringUnknown()
	body = m.body()
	for _, k := range []string{"host_mapping", "active", "signature_template"} {
		if _, ok := body[k]; ok {
			t.Errorf("unknown %s was sent: %v", k, body)
		}
	}
}

func TestAcctBrandFromAPIHiddenHostMapping(t *testing.T) {
	host := "help.example.com"
	m := brandModel{HostMapping: types.StringValue(host)}
	m.fromAPI(&zendesk.Brand{ID: 1, HostMappingHidden: true})
	if m.HostMapping.ValueString() != host {
		t.Errorf("hidden host mapping replaced the known value: %v", m.HostMapping)
	}
	m.HostMapping = types.StringUnknown()
	m.fromAPI(&zendesk.Brand{ID: 1, HostMappingHidden: true})
	if !m.HostMapping.IsNull() {
		t.Errorf("hidden host mapping with no known value = %v, want null", m.HostMapping)
	}
	m.fromAPI(&zendesk.Brand{ID: 1})
	if m.HostMapping.IsNull() || m.HostMapping.ValueString() != "" {
		t.Errorf("null host mapping = %v, want \"\"", m.HostMapping)
	}
}

func TestAcctCustomStatusBody(t *testing.T) {
	m := customStatusModel{
		StatusCategory: types.StringValue("open"), AgentLabel: types.StringValue("Waiting"),
		EndUserLabel: types.StringUnknown(), Description: types.StringValue(""), EndUserDescription: types.StringNull(),
		Active: types.BoolUnknown(),
	}
	create := m.body(true)
	if create["end_user_label"] != "Waiting" || create["status_category"] != "open" || create["description"] != "" {
		t.Errorf("create body = %v", create)
	}
	for _, k := range []string{"end_user_description", "active"} {
		if _, ok := create[k]; ok {
			t.Errorf("unknown %s was sent: %v", k, create)
		}
	}
	update := m.body(false)
	for _, k := range []string{"status_category", "end_user_label"} {
		if _, ok := update[k]; ok {
			t.Errorf("update sent %s: %v", k, update)
		}
	}
	m.EndUserLabel = types.StringValue("Being handled")
	if got := m.body(true)["end_user_label"]; got != "Being handled" {
		t.Errorf("configured end_user_label = %v", got)
	}
}

func TestAcctAuthObjectNull(t *testing.T) {
	if !acctAuthObject(nil, true).IsNull() || !acctAuthObject(nil, false).IsNull() {
		t.Error("missing authentication is not null")
	}
	obj := acctAuthObject(&zendesk.RoleAuthentication{}, true)
	pw, ok := obj.Attributes()["password"].(types.Object)
	if !ok || !pw.IsNull() {
		t.Errorf("missing password policy = %v, want null", obj.Attributes()["password"])
	}
	if _, ok := acctAuthObject(&zendesk.RoleAuthentication{}, false).Attributes()["password"]; ok {
		t.Error("end-user authentication has a password policy")
	}
}

func acctPtr[T any](v T) *T { return &v }
