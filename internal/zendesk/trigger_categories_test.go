// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestTriggerCategoryUnmarshal(t *testing.T) {
	for _, in := range []string{`{"id":"10001","name":"A","position":3}`, `{"id":10001,"name":"A","position":3}`} {
		var c TriggerCategory
		if err := json.Unmarshal([]byte(in), &c); err != nil {
			t.Fatal(err)
		}
		if c.ID != "10001" || c.Name != "A" || c.Position != 3 {
			t.Errorf("%s: got %+v", in, c)
		}
	}
	for in, want := range map[string]string{``: "", `null`: "", `"x"`: "x", `12`: "12", `true`: "true"} {
		if got := ruleString(json.RawMessage(in)); got != want {
			t.Errorf("ruleString(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestPatchTriggerCategory(t *testing.T) {
	c, srv := ruleTestClient(t)
	cat := srv.Seed("trigger_categories", fake.Object{"id": "5002", "name": "old", "position": int64(4)})
	got, err := PatchTriggerCategory(context.Background(), c, cat, map[string]any{"name": "new"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != cat || got.Name != "new" || got.Position != 4 {
		t.Errorf("got %+v", got)
	}
	if _, err := PatchTriggerCategory(context.Background(), c, "404", map[string]any{"name": "x"}); !IsNotFound(err) {
		t.Errorf("missing category: err = %v", err)
	}
}
