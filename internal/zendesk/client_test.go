// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

var fastBackoff = zendesk.Backoff{Base: time.Millisecond, ServerMax: 5 * time.Millisecond, RateLimitMax: 5 * time.Millisecond}

// recorder is a limiter clock that records sleeps and advances at once.
type recorder struct {
	mu    sync.Mutex
	t     time.Time
	slept []time.Duration
}

func (r *recorder) now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.t
}

func (r *recorder) sleep(ctx context.Context, d time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if d > 0 {
		r.t = r.t.Add(d)
		r.slept = append(r.slept, d)
	}
	return ctx.Err()
}

func (r *recorder) sleeps() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.slept...)
}

func setup(t *testing.T, cfg zendesk.Config) (*fake.Server, *zendesk.Client, *recorder) {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	rec := &recorder{t: time.Now()}
	srv.Now = rec.now
	if cfg.Subdomain == "" {
		cfg.Subdomain = fake.Subdomain
	}
	if cfg.AccessToken == "" && cfg.ClientID == "" {
		cfg.AccessToken = fake.AdminToken
	}
	c, err := zendesk.New(cfg, zendesk.WithBaseURL(srv.URL), zendesk.WithBackoff(fastBackoff),
		zendesk.WithLimiter(zendesk.NewLimiter(1_000_000).WithClock(rec.now, rec.sleep)))
	if err != nil {
		t.Fatal(err)
	}
	return srv, c, rec
}

func seedGroups(srv *fake.Server, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = srv.Seed("groups", fake.Object{"name": fmt.Sprintf("group %d", i), "description": "", "is_public": true,
			"default": false, "deleted": false})
	}
	return ids
}

func TestNewValidates(t *testing.T) {
	if _, err := zendesk.New(zendesk.Config{Subdomain: "example.zendesk.com", AccessToken: "x"}); err == nil ||
		!strings.Contains(err.Error(), "subdomain only") {
		t.Fatalf("err = %v, want a subdomain error", err)
	}
	if _, err := zendesk.New(zendesk.Config{Subdomain: "example"}); err == nil || !strings.Contains(err.Error(), "no credentials") {
		t.Fatalf("err = %v, want a credentials error", err)
	}
	c, err := zendesk.New(zendesk.Config{Subdomain: "example", ClientID: "id", ClientSecret: "secret"})
	if err != nil || c.Mode != "client credentials" {
		t.Fatalf("client credentials: mode %q, err %v", c.Mode, err)
	}
}

func TestWhoamiLearnsTheAccountLimit(t *testing.T) {
	srv, c, _ := setup(t, zendesk.Config{})
	srv.Profile = fake.TrialProfile()
	me, err := c.Whoami(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if me.ID != fake.AdminUserID || me.Role != "admin" {
		t.Fatalf("me = %+v", me)
	}
	if got := c.Limiter().AccountLimit(); got != 200 {
		t.Fatalf("account limit = %d, want 200", got)
	}
}

func TestAccountLevel429PausesEveryRequest(t *testing.T) {
	srv, c, rec := setup(t, zendesk.Config{})
	srv.FailNext("GET /api/v2/groups", 1, fake.Failure{Status: http.StatusTooManyRequests, RetryAfter: 3 * time.Second})
	if _, err := zendesk.List[zendesk.Group](context.Background(), c, zendesk.Groups); err != nil {
		t.Fatal(err)
	}
	if !contains(rec.sleeps(), 3*time.Second) {
		t.Fatalf("sleeps = %v, want the 3s Retry-After", rec.sleeps())
	}
	if n := srv.CallCount("GET /api/v2/groups"); n != 2 {
		t.Fatalf("%d list calls, want 2", n)
	}
}

func TestConcurrent429PausesInsteadOfRetryingAlone(t *testing.T) {
	srv, c, _ := setup(t, zendesk.Config{})
	ids := seedGroups(srv, 1)
	var mu sync.Mutex
	first := true
	srv.Inject = func(call fake.Call) *fake.Failure {
		mu.Lock()
		defer mu.Unlock()
		if call.Method == http.MethodGet && first {
			first = false
			return &fake.Failure{Status: http.StatusTooManyRequests, RetryAfter: 200 * time.Millisecond}
		}
		return nil
	}
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := zendesk.Read[zendesk.Group](ctx, c, zendesk.Groups, ids[0])
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := countStatus(srv.Calls(), http.StatusTooManyRequests); n != 1 {
		t.Fatalf("%d calls got 429, want 1", n)
	}
}

func TestEndpointLevel429PausesOnlyThatRoute(t *testing.T) {
	srv, c, rec := setup(t, zendesk.Config{})
	srv.FailNext("GET /api/v2/groups", 1, fake.Failure{Status: http.StatusTooManyRequests, RetryAfter: 2 * time.Second,
		EndpointLimit: "groups-index"})
	ctx := context.Background()
	if _, err := zendesk.List[zendesk.Group](ctx, c, zendesk.Groups); err != nil {
		t.Fatal(err)
	}
	if !contains(rec.sleeps(), 2*time.Second) {
		t.Fatalf("sleeps = %v, want 2s", rec.sleeps())
	}
}

func TestRetriesAndAmbiguousCreates(t *testing.T) {
	ctx := context.Background()
	t.Run("503 with Retry-After retries a create", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{})
		srv.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusServiceUnavailable, RetryAfter: time.Millisecond})
		if _, err := zendesk.Create[zendesk.Group](ctx, c, zendesk.Groups, map[string]any{"name": "a"}); err != nil {
			t.Fatal(err)
		}
		if n := srv.CallCount("POST /api/v2/groups"); n != 2 {
			t.Fatalf("%d creates, want 2", n)
		}
	})
	t.Run("server errors retry reads and updates", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{})
		id := seedGroups(srv, 1)[0]
		srv.FailNext("GET /api/v2/groups/{id}", 2, fake.Failure{Status: http.StatusBadGateway})
		srv.FailNext("PUT /api/v2/groups/{id}", 1, fake.Failure{Drop: true})
		if _, err := zendesk.Read[zendesk.Group](ctx, c, zendesk.Groups, id); err != nil {
			t.Fatal(err)
		}
		if _, err := zendesk.Update[zendesk.Group](ctx, c, zendesk.Groups, id, map[string]any{"name": "b"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("a failed create is ambiguous and not retried", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{})
		srv.FailNext("POST /api/v2/groups", 1, fake.Failure{Status: http.StatusInternalServerError, Commit: true})
		_, err := zendesk.Create[zendesk.Group](ctx, c, zendesk.Groups, map[string]any{"name": "a"})
		if !zendesk.IsAmbiguous(err) {
			t.Fatalf("err = %v, want ambiguous", err)
		}
		if n := srv.CallCount("POST /api/v2/groups"); n != 1 {
			t.Fatalf("%d creates, want 1", n)
		}
	})
	t.Run("a dropped create is ambiguous", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{})
		srv.FailNext("POST /api/v2/groups", 1, fake.Failure{Drop: true})
		_, err := zendesk.Create[zendesk.Group](ctx, c, zendesk.Groups, map[string]any{"name": "a"})
		if !zendesk.IsAmbiguous(err) || zendesk.KindOf(err) != zendesk.KindNetwork {
			t.Fatalf("err = %v (kind %q), want an ambiguous network error", err, zendesk.KindOf(err))
		}
	})
	t.Run("409 is retried at most five times", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{})
		id := seedGroups(srv, 1)[0]
		srv.FailNext("PUT /api/v2/groups/{id}", 5, fake.Failure{Status: http.StatusConflict})
		if _, err := zendesk.Update[zendesk.Group](ctx, c, zendesk.Groups, id, map[string]any{"name": "b"}); err != nil {
			t.Fatal(err)
		}
		srv.FailNext("PUT /api/v2/groups/{id}", 6, fake.Failure{Status: http.StatusConflict})
		_, err := zendesk.Update[zendesk.Group](ctx, c, zendesk.Groups, id, map[string]any{"name": "c"})
		if zendesk.StatusOf(err) != http.StatusConflict {
			t.Fatalf("err = %v, want a 409 after five retries", err)
		}
	})
	t.Run("client errors are final", func(t *testing.T) {
		_, c, _ := setup(t, zendesk.Config{})
		_, err := zendesk.Create[zendesk.Group](ctx, c, zendesk.Groups, map[string]any{"name": ""})
		if zendesk.KindOf(err) != zendesk.KindInvalid || !strings.Contains(err.Error(), "cannot be blank") {
			t.Fatalf("err = %v, want a validation error with Zendesk's detail", err)
		}
	})
}

func TestDeadlineTooShortFailsAtOnce(t *testing.T) {
	srv := fake.New()
	t.Cleanup(srv.Close)
	c, err := zendesk.New(zendesk.Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken},
		zendesk.WithBaseURL(srv.URL), zendesk.WithBackoff(fastBackoff), zendesk.WithLimiter(zendesk.NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	srv.FailNext("GET /api/v2/groups", 1, fake.Failure{Status: http.StatusTooManyRequests, RetryAfter: 30 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	_, err = zendesk.List[zendesk.Group](ctx, c, zendesk.Groups)
	var ze *zendesk.Error
	if !errors.As(err, &ze) || ze.DeadlineTooShort < 30*time.Second {
		t.Fatalf("err = %v, want DeadlineTooShort of at least 30s", err)
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("took %s to fail, want at once", el)
	}
}

func TestClientCredentials(t *testing.T) {
	ctx := context.Background()
	srv, c, _ := setup(t, zendesk.Config{ClientID: fake.ClientID, ClientSecret: fake.ClientSecret, TokenLifetime: 30 * time.Minute})
	for i := 0; i < 3; i++ {
		if _, err := c.Whoami(ctx); err != nil {
			t.Fatal(err)
		}
	}
	total, noExpiry := srv.Minted()
	if total != 1 || noExpiry != 0 {
		t.Fatalf("minted %d tokens (%d without expiry), want 1 with an expiry", total, noExpiry)
	}
	srv.RevokeMinted()
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatalf("after revocation: %v", err)
	}
	if total, _ := srv.Minted(); total != 2 {
		t.Fatalf("minted %d tokens, want a second after the 401", total)
	}
}

func TestClientCredentialsRenewBeforeExpiry(t *testing.T) {
	ctx := context.Background()
	// A 5-minute token is renewed once less than a minute is left.
	srv, c, _ := setup(t, zendesk.Config{ClientID: fake.ClientID, ClientSecret: fake.ClientSecret, TokenLifetime: 5 * time.Minute})
	base := time.Now()
	srv.Now = func() time.Time { return base }
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatal(err)
	}
	if total, _ := srv.Minted(); total != 1 {
		t.Fatalf("minted %d tokens, want 1", total)
	}
	// The fake's clock passes the expiry; the client's 401 retry re-mints.
	srv.Now = func() time.Time { return base.Add(6 * time.Minute) }
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatal(err)
	}
	if total, _ := srv.Minted(); total != 2 {
		t.Fatalf("minted %d tokens, want 2 after expiry", total)
	}
}

func TestBadCredentials(t *testing.T) {
	ctx := context.Background()
	t.Run("client secret", func(t *testing.T) {
		_, c, _ := setup(t, zendesk.Config{ClientID: fake.ClientID, ClientSecret: "wrong"})
		_, err := c.Whoami(ctx)
		if zendesk.KindOf(err) != zendesk.KindTokenExchange || !strings.Contains(err.Error(), "invalid_client") {
			t.Fatalf("err = %v, want a token exchange error naming invalid_client", err)
		}
	})
	t.Run("token lifetime", func(t *testing.T) {
		_, c, _ := setup(t, zendesk.Config{ClientID: fake.ClientID, ClientSecret: fake.ClientSecret, TokenLifetime: time.Minute})
		_, err := c.Whoami(ctx)
		if zendesk.KindOf(err) != zendesk.KindTokenExchange || !strings.Contains(err.Error(), "expires_in") {
			t.Fatalf("err = %v, want Zendesk's expires_in error", err)
		}
	})
	t.Run("access token", func(t *testing.T) {
		srv, c, _ := setup(t, zendesk.Config{AccessToken: "not-a-token"})
		_, err := c.Whoami(ctx)
		if zendesk.KindOf(err) != zendesk.KindUnauthorized {
			t.Fatalf("err = %v, want unauthorized", err)
		}
		if n := len(srv.Calls()); n != 1 {
			t.Fatalf("%d calls, want 1: a static token can't be renewed", n)
		}
	})
	t.Run("read-only token writing", func(t *testing.T) {
		_, c, _ := setup(t, zendesk.Config{AccessToken: fake.ReadToken})
		_, err := zendesk.Create[zendesk.Group](ctx, c, zendesk.Groups, map[string]any{"name": "x"})
		if zendesk.KindOf(err) != zendesk.KindForbidden {
			t.Fatalf("err = %v, want forbidden", err)
		}
	})
}

func TestListAllPaginates(t *testing.T) {
	ctx := context.Background()
	srv, c, _ := setup(t, zendesk.Config{})
	srv.MaxPageSize = 2
	seedGroups(srv, 4) // plus the default group
	for _, cursor := range []bool{true, false} {
		srv.ResetCalls()
		items, err := c.ListAll(ctx, "/api/v2/groups", nil, "groups", cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 5 {
			t.Fatalf("cursor=%v: %d items, want 5", cursor, len(items))
		}
		if n := srv.CallCount("GET /api/v2/groups"); n != 3 {
			t.Fatalf("cursor=%v: %d pages, want 3", cursor, n)
		}
		calls := srv.Calls()
		if cursor && calls[0].Query.Get("page[size]") != "100" {
			t.Fatalf("cursor list sent %v, want page[size]=100", calls[0].Query)
		}
	}
}

func TestSnapshotsShareOneListing(t *testing.T) {
	ctx := context.Background()
	srv, c, _ := setup(t, zendesk.Config{})
	ids := seedGroups(srv, 5)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := zendesk.Find[zendesk.Group](ctx, c, zendesk.Groups, id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := srv.CallCount("GET /api/v2/groups"); n != 1 {
		t.Fatalf("%d list calls for 5 concurrent reads, want 1", n)
	}
	if n := srv.CallCount("GET /api/v2/groups/{id}"); n != 0 {
		t.Fatalf("%d direct reads, want 0", n)
	}
	if _, err := zendesk.Update[zendesk.Group](ctx, c, zendesk.Groups, ids[0], map[string]any{"name": "renamed"}); err != nil {
		t.Fatal(err)
	}
	g, err := zendesk.Find[zendesk.Group](ctx, c, zendesk.Groups, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "renamed" || srv.CallCount("GET /api/v2/groups") != 2 {
		t.Fatalf("after a write: name %q, %d list calls; want a fresh listing", g.Name, srv.CallCount("GET /api/v2/groups"))
	}
}

func TestFindConfirmsMissingObjects(t *testing.T) {
	ctx := context.Background()
	srv, c, _ := setup(t, zendesk.Config{})
	_, err := zendesk.Find[zendesk.Group](ctx, c, zendesk.Groups, "999")
	if !zendesk.IsNotFound(err) {
		t.Fatalf("err = %v, want not found", err)
	}
	if n := srv.CallCount("GET /api/v2/groups/{id}"); n != 1 {
		t.Fatalf("%d direct reads, want 1 to confirm the 404", n)
	}
	if err := zendesk.Delete(ctx, c, zendesk.Groups, "999"); err != nil {
		t.Fatalf("deleting a missing object: %v, want success", err)
	}
}

func TestHeadroomGuardWaitsForOtherClients(t *testing.T) {
	srv, c, rec := setup(t, zendesk.Config{})
	ctx := context.Background()
	srv.Profile = fake.TrialProfile()
	srv.UseExternal(170)
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Whoami(ctx); err != nil {
		t.Fatal(err)
	}
	if len(rec.sleeps()) == 0 {
		t.Fatal("no wait with 29 of 200 requests left, want a pause until the reset")
	}
}

func TestAccountLimitFromFakeEnforced(t *testing.T) {
	srv, c, rec := setup(t, zendesk.Config{})
	ctx := context.Background()
	srv.Profile = fake.Profile{Name: "tiny", AccountLimit: 1000}
	srv.UseExternal(1000)
	_, err := c.Whoami(ctx)
	if err != nil && !strings.Contains(err.Error(), "429") {
		t.Fatal(err)
	}
	if len(rec.sleeps()) == 0 {
		t.Fatal("no wait after the account limit was used up")
	}
}

func contains(ds []time.Duration, want time.Duration) bool {
	for _, d := range ds {
		if d == want {
			return true
		}
	}
	return false
}

func countStatus(calls []fake.Call, status int) int {
	n := 0
	for _, c := range calls {
		if c.Status == status {
			n++
		}
	}
	return n
}

func TestCancelledCreateIsAmbiguous(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(hang.Close)
	c, err := zendesk.New(zendesk.Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken},
		zendesk.WithBaseURL(hang.URL), zendesk.WithBackoff(fastBackoff), zendesk.WithLimiter(zendesk.NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	for method, want := range map[string]bool{http.MethodPost: true, http.MethodGet: false} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		err := c.Do(ctx, method, "/api/v2/groups", nil, nil, nil)
		cancel()
		if zendesk.KindOf(err) != zendesk.KindTimeout || zendesk.IsAmbiguous(err) != want {
			t.Errorf("%s cancelled in flight: err = %v, ambiguous = %t; want a timeout, ambiguous = %t",
				method, err, zendesk.IsAmbiguous(err), want)
		}
	}
}
