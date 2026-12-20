// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func acctFakeClient(t *testing.T) (*fake.Server, *Client) {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	c, err := New(Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken}, WithBaseURL(srv.URL),
		WithBackoff(Backoff{Base: time.Millisecond, ServerMax: 10 * time.Millisecond, RateLimitMax: 10 * time.Millisecond}),
		WithLimiter(NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func TestListUsersByRole(t *testing.T) {
	srv, c := acctFakeClient(t)
	srv.MaxPageSize = 1
	staff := srv.Seed("users", fake.Object{"name": "Staff", "role": "agent", "custom_role_id": fake.StaffRoleID, "active": true})
	srv.Seed("users", fake.Object{"name": "Light", "role": "agent", "custom_role_id": fake.LightAgentRoleID, "active": true})
	ctx := context.Background()

	if _, err := c.ListUsersByRole(ctx, "", ""); err == nil {
		t.Error("listing without a role succeeded")
	}
	agents, err := c.ListUsersByRole(ctx, "agent", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 3 {
		t.Errorf("%d agents, want 3", len(agents))
	}

	srv.ResetCalls()
	users, err := c.ListUsersByRole(ctx, "agent", "0"+fake.IDString(fake.StaffRoleID))
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || ID(users[0].ID) != staff {
		t.Errorf("users with the custom role = %+v, want only %s", users, staff)
	}
	for _, call := range srv.Calls() {
		if got := call.Query.Get("permission_set"); got != fake.IDString(fake.StaffRoleID) {
			t.Errorf("permission_set = %q, want %d", got, fake.StaffRoleID)
		}
	}

	srv.Quirks.Accounts.UsersIgnorePermissionSet = true
	users, err = c.ListUsersByRole(ctx, "agent", fake.IDString(fake.StaffRoleID))
	if err != nil || len(users) != 1 {
		t.Errorf("with permission_set ignored: %d users, %v; want 1", len(users), err)
	}

	if _, err := c.ListUsersByRole(ctx, "agent", "staff"); err == nil {
		t.Error("a non-numeric custom role ID was accepted")
	}
}
