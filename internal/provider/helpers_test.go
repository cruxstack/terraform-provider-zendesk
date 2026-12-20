// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func createGroup(e *testEnv, name string) (*zendesk.Group, error) {
	return createObject(e.ctx(), e.Client, zendesk.Groups, map[string]any{"name": name},
		func(g zendesk.Group) bool { return g.Name == name },
		func(g zendesk.Group) string { return g.CreatedAt },
		func(g zendesk.Group) string { return zendesk.ID(g.ID) })
}

func groupsNamed(e *testEnv, name string) int {
	n := 0
	for _, g := range e.Fake.Objects("groups") {
		if g["name"] == name {
			n++
		}
	}
	return n
}

func TestCreateObject(t *testing.T) {
	t.Run("adopts the object a lost response created", func(t *testing.T) {
		e := newFakeEnv(t)
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
		g, err := createGroup(e, "adopted")
		if err != nil {
			t.Fatal(err)
		}
		if n := groupsNamed(e, "adopted"); n != 1 || g.Name != "adopted" {
			t.Fatalf("%d groups, want 1", n)
		}
		if n := e.Fake.CallCount("PUT /api/v2/groups/{id}"); n != 1 {
			t.Fatalf("%d updates, want 1 to apply the desired state to the adopted object", n)
		}
	})
	t.Run("sends the create again when nothing was created", func(t *testing.T) {
		e := newFakeEnv(t)
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway})
		if _, err := createGroup(e, "retried"); err != nil {
			t.Fatal(err)
		}
		if n := e.Fake.CallCount("POST /api/v2/groups"); n != 2 {
			t.Fatalf("%d creates, want 2", n)
		}
	})
	t.Run("ignores objects created before the attempt", func(t *testing.T) {
		e := newFakeEnv(t)
		old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
		e.Fake.Seed("groups", fake.Object{"name": "older", "created_at": old, "deleted": false})
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway})
		if _, err := createGroup(e, "older"); err != nil {
			t.Fatal(err)
		}
		if n := groupsNamed(e, "older"); n != 2 {
			t.Fatalf("%d groups, want the old one and a new one", n)
		}
	})
	t.Run("never adopts an object another create made", func(t *testing.T) {
		e := newFakeEnv(t)
		first, err := createGroup(e, "shared")
		if err != nil {
			t.Fatal(err)
		}
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway})
		second, err := createGroup(e, "shared")
		if err != nil {
			t.Fatal(err)
		}
		if first.ID == second.ID || groupsNamed(e, "shared") != 2 {
			t.Fatalf("the second create adopted the first's group %d", first.ID)
		}
	})
	t.Run("names the adopted object when updating it fails", func(t *testing.T) {
		e := newFakeEnv(t)
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
		e.Fake.FailNext("PUT /api/v2/groups/{id}", 1, fake.Failure{Status: http.StatusForbidden})
		_, err := createGroup(e, "half")
		var id string
		for _, g := range e.Fake.Objects("groups") {
			if g["name"] == "half" {
				id = fake.IDString(g["id"])
			}
		}
		if err == nil || id == "" || !strings.Contains(explain(err), id) {
			t.Fatalf("err = %v, want it to name group %s", err, id)
		}
	})
	t.Run("fails with the candidates when several match", func(t *testing.T) {
		e := newFakeEnv(t)
		a := e.Fake.Seed("groups", fake.Object{"name": "twin", "deleted": false})
		b := e.Fake.Seed("groups", fake.Object{"name": "twin", "deleted": false})
		e.Fake.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusBadGateway})
		_, err := createGroup(e, "twin")
		if err == nil || !strings.Contains(err.Error(), a) || !strings.Contains(err.Error(), b) {
			t.Fatalf("err = %v, want both candidate IDs", err)
		}
	})
	t.Run("gives up after a second ambiguous attempt", func(t *testing.T) {
		e := newFakeEnv(t)
		e.Fake.FailNext("POST /api/v2/groups", 2, fake.Failure{Status: http.StatusBadGateway})
		_, err := createGroup(e, "unlucky")
		if !zendesk.IsAmbiguous(err) {
			t.Fatalf("err = %v, want the ambiguous error", err)
		}
	})
	t.Run("returns other errors at once", func(t *testing.T) {
		e := newFakeEnv(t)
		_, err := createGroup(e, "")
		if zendesk.KindOf(err) != zendesk.KindInvalid {
			t.Fatalf("err = %v, want a validation error", err)
		}
	})
}

func TestResolveImportID(t *testing.T) {
	e := newFakeEnv(t)
	id := e.Fake.Seed("groups", fake.Object{"name": "Tier 2", "deleted": false})
	e.Fake.Seed("groups", fake.Object{"name": "tier 3", "deleted": false})
	e.Fake.Seed("groups", fake.Object{"name": "Tier 3", "deleted": false})
	resolve := func(raw string) (string, error) {
		return resolveImportID(e.ctx(), e.Client, zendesk.Groups, raw, "zendesk_group",
			func(g zendesk.Group) string { return g.Name },
			func(g zendesk.Group) string { return zendesk.ID(g.ID) })
	}
	for raw, want := range map[string]string{"Tier 2": id, "tier 2": id, " 12345 ": "12345"} {
		got, err := resolve(raw)
		if err != nil || got != want {
			t.Fatalf("resolve(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	// An exact match wins over case-insensitive ones.
	got, err := resolve("Tier 3")
	if err != nil || got == "" {
		t.Fatalf("exact match: %q, %v", got, err)
	}
	if _, err := resolve("TIER 3"); err == nil || !strings.Contains(err.Error(), "2 objects") {
		t.Fatalf("ambiguous name: err = %v", err)
	}
	if _, err := resolve("nobody"); err == nil || !strings.Contains(err.Error(), "no zendesk_group") {
		t.Fatalf("unknown name: err = %v", err)
	}
	// A number names an object when no object has it as its ID.
	numeric := e.Fake.Seed("groups", fake.Object{"name": "2024", "deleted": false})
	e.Client.Invalidate(zendesk.Groups.Kind)
	if got, err := resolve("2024"); err != nil || got != numeric {
		t.Fatalf("numeric name: %q, %v; want %q", got, err, numeric)
	}
	if got, err := resolve(numeric); err != nil || got != numeric {
		t.Fatalf("numeric ID: %q, %v; want %q", got, err, numeric)
	}
}
