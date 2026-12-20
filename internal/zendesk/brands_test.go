// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"testing"
)

func TestBrandUnmarshalHostMapping(t *testing.T) {
	for _, tc := range []struct {
		name, in   string
		hidden     bool
		wantHost   *string
		wantFormID int64
	}{
		{name: "missing", in: `{"id":1,"ticket_form_ids":[7]}`, hidden: true, wantFormID: 7},
		{name: "null", in: `{"id":1,"host_mapping":null,"ticket_form_ids":[7]}`, wantFormID: 7},
		{name: "empty", in: `{"id":1,"host_mapping":"","ticket_form_ids":[7]}`, wantHost: strPtr(""), wantFormID: 7},
		{name: "set", in: `{"id":1,"host_mapping":"help.example.com","ticket_form_ids":[7]}`, wantHost: strPtr("help.example.com"), wantFormID: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b Brand
			if err := json.Unmarshal([]byte(tc.in), &b); err != nil {
				t.Fatal(err)
			}
			if b.HostMappingHidden != tc.hidden {
				t.Errorf("HostMappingHidden = %t, want %t", b.HostMappingHidden, tc.hidden)
			}
			switch {
			case tc.wantHost == nil && b.HostMapping != nil:
				t.Errorf("HostMapping = %q, want nil", *b.HostMapping)
			case tc.wantHost != nil && (b.HostMapping == nil || *b.HostMapping != *tc.wantHost):
				t.Errorf("HostMapping = %v, want %q", b.HostMapping, *tc.wantHost)
			}
			if b.ID != 1 || len(b.TicketFormIDs) != 1 || b.TicketFormIDs[0] != tc.wantFormID {
				t.Errorf("other fields lost: %+v", b)
			}
		})
	}
	var b Brand
	if err := json.Unmarshal([]byte(`{"host_mapping":5}`), &b); err == nil {
		t.Error("a numeric host_mapping was accepted")
	}
}

func strPtr(s string) *string { return &s }
