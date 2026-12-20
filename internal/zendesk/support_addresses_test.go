// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"testing"
)

func TestSupportAddressDNSResultsText(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want *string
	}{
		{``, nil},
		{`null`, nil},
		{`"verified"`, acctStrPtr("verified")},
		{`{ "cname": "failed" }`, acctStrPtr(`{"cname":"failed"}`)},
	} {
		var a SupportAddress
		if err := json.Unmarshal([]byte(`{"id":1`+acctJSONField("dns_results", tc.in)+`}`), &a); err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		got := a.DNSResultsText()
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%q: got %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestCustomRoleConfigurationMap(t *testing.T) {
	r := CustomRole{ID: 1, Configuration: json.RawMessage(`{"ticket_access":"all","n":360000000001}`)}
	conf, err := r.ConfigurationMap()
	if err != nil || conf["ticket_access"] != "all" || conf["n"] != json.Number("360000000001") {
		t.Errorf("conf = %v, %v", conf, err)
	}
	for _, raw := range []string{"", "null"} {
		if conf, err := (CustomRole{Configuration: json.RawMessage(raw)}).ConfigurationMap(); err != nil || conf == nil || len(conf) != 0 {
			t.Errorf("%q: conf = %v, %v; want an empty map", raw, conf, err)
		}
	}
	if _, err := (CustomRole{Configuration: json.RawMessage(`[`)}).ConfigurationMap(); err == nil {
		t.Error("invalid configuration decoded")
	}
}

func TestAcctDecodeGroups(t *testing.T) {
	got, err := acctDecodeGroups(map[string]json.RawMessage{
		"brands": json.RawMessage(`{"default_brand_id":360000000001}`),
		"odd":    json.RawMessage(`[1]`),
		"none":   json.RawMessage(`null`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["brands"]["default_brand_id"] != json.Number("360000000001") {
		t.Errorf("groups = %v", got)
	}
	if _, err := acctDecodeGroups(map[string]json.RawMessage{"bad": json.RawMessage(`{"x":}`)}); err == nil {
		t.Error("invalid group decoded")
	}
}

func acctStrPtr(s string) *string { return &s }

// acctJSONField renders `,"key":raw`, or nothing when raw is empty.
func acctJSONField(key, raw string) string {
	if raw == "" {
		return ""
	}
	return `,"` + key + `":` + raw
}
