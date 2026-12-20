// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"testing"
)

func TestAcctBoolUnmarshal(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		in   string
		want *bool
	}{
		{`true`, &yes},
		{`false`, &no},
		{`"true"`, &yes},
		{`" TRUE "`, &yes},
		{`"False"`, &no},
		{`"maybe"`, nil},
		{`null`, nil},
		{`1`, nil},
	} {
		var v struct {
			B acctBool `json:"b"`
		}
		if err := json.Unmarshal([]byte(`{"b":`+tc.in+`}`), &v); err != nil {
			t.Fatalf("%s: %v", tc.in, err)
		}
		got := v.B.Ptr()
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("%s: got %v, want %v", tc.in, got, tc.want)
		}
	}
	var v struct {
		B acctBool `json:"b"`
	}
	if err := json.Unmarshal([]byte(`{}`), &v); err != nil || v.B.Ptr() != nil {
		t.Errorf("missing: got %v, %v; want nil", v.B.Ptr(), err)
	}
}
