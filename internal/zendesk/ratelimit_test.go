// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock whose sleeps advance it at once.
type fakeClock struct {
	mu    sync.Mutex
	t     time.Time
	slept []time.Duration
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.t = c.t.Add(d)
		c.slept = append(c.slept, d)
	}
	return ctx.Err()
}

func (c *fakeClock) total() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	var sum time.Duration
	for _, d := range c.slept {
		sum += d
	}
	return sum
}

func (c *fakeClock) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept = nil
}

func fakeLimiter(perMinute int) (*Limiter, *fakeClock) {
	c := newFakeClock()
	return NewLimiter(perMinute).WithClock(c.now, c.sleep), c
}

// observe passes a response with the given headers to l.
func observe(l *Limiter, route string, kv ...string) {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	l.Observe(route, &http.Response{Header: h, Body: http.NoBody})
}

func TestLimiterBudgetIsAQuarterOfTheAccountLimit(t *testing.T) {
	l, _ := fakeLimiter(0)
	if got := l.Budget(); got != 50 {
		t.Fatalf("budget before the limit is known = %d, want 50 (a quarter of 200)", got)
	}
	observe(l, "GET /api/v2/users/me", "X-Rate-Limit", "700")
	if got := l.AccountLimit(); got != 700 {
		t.Fatalf("account limit = %d, want 700", got)
	}
	if got := l.Budget(); got != 175 {
		t.Fatalf("budget = %d, want 175", got)
	}
	observe(l, "GET /api/v2/users/me", "Ratelimit-Limit", "2500")
	if got := l.Budget(); got != 625 {
		t.Fatalf("budget from ratelimit-limit = %d, want 625", got)
	}
}

func TestLimiterConfiguredBudgetWins(t *testing.T) {
	l, _ := fakeLimiter(90)
	observe(l, "GET /api/v2/users/me", "X-Rate-Limit", "700")
	if got := l.Budget(); got != 90 {
		t.Fatalf("budget = %d, want the configured 90", got)
	}
}

func TestLimiterSpacesRequestsWithinTheBudget(t *testing.T) {
	// 60 a minute is one a second, with a burst of 3.
	l, c := fakeLimiter(60)
	ctx := context.Background()
	for i := 0; i < 13; i++ {
		if err := l.Wait(ctx, "GET /api/v2/groups"); err != nil {
			t.Fatal(err)
		}
	}
	got := c.total()
	if got < 10*time.Second-time.Millisecond || got > 10*time.Second+time.Millisecond {
		t.Fatalf("13 requests at 1/s with a burst of 3 waited %s, want 10s", got)
	}
}

func TestLimiterBudgetHoldsAcrossConcurrentOperations(t *testing.T) {
	// 6000 a minute is 100 a second with a burst of 10: 110 requests from
	// 10 goroutines need at least a second.
	l := NewLimiter(6000)
	ctx := context.Background()
	start := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 10; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 11; i++ {
				if err := l.Wait(ctx, "GET /api/v2/groups"); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	if el := time.Since(start); el < 950*time.Millisecond {
		t.Fatalf("110 requests at 100/s took %s, want at least 1s", el)
	}
}

func TestLimiterHeadroomGuardPausesEveryone(t *testing.T) {
	l, c := fakeLimiter(1_000_000)
	ctx := context.Background()
	observe(l, "GET /api/v2/groups", "X-Rate-Limit", "200", "X-Rate-Limit-Remaining", "100", "Ratelimit-Reset", "7")
	if err := l.Wait(ctx, "GET /api/v2/brands"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 0 {
		t.Fatalf("waited %s with half the limit left, want no wait", got)
	}
	observe(l, "GET /api/v2/groups", "X-Rate-Limit", "200", "X-Rate-Limit-Remaining", "30", "Ratelimit-Reset", "7")
	if err := l.Wait(ctx, "GET /api/v2/brands"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 7*time.Second {
		t.Fatalf("waited %s with 30 of 200 left, want 7s (until the reset)", got)
	}
	c.reset()
	observe(l, "GET /api/v2/groups", "X-Rate-Limit", "200", "X-Rate-Limit-Remaining", "10")
	if err := l.Wait(ctx, "GET /api/v2/brands"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != headroomPause {
		t.Fatalf("waited %s without ratelimit-reset, want %s", got, headroomPause)
	}
}

func TestLimiterEndpointLimitPausesOnlyItsRoute(t *testing.T) {
	l, c := fakeLimiter(1_000_000)
	ctx := context.Background()
	route := "GET /api/v2/ticket_fields"
	observe(l, route, "Zendesk-RateLimit-ticket-fields-index", "total=300; remaining=0; resets=12")
	if err := l.Wait(ctx, "GET /api/v2/groups"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 0 {
		t.Fatalf("another route waited %s, want no wait", got)
	}
	if err := l.Wait(ctx, route); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 12*time.Second {
		t.Fatalf("the exhausted route waited %s, want 12s", got)
	}
}

func TestLimiterPauseAllAndPauseRoute(t *testing.T) {
	l, c := fakeLimiter(1_000_000)
	ctx := context.Background()
	l.PauseRoute("PUT /api/v2/ticket_fields/{id}", 3*time.Second)
	l.PauseAll(2 * time.Second)
	if err := l.Wait(ctx, "GET /api/v2/groups"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 2*time.Second {
		t.Fatalf("waited %s after PauseAll(2s), want 2s", got)
	}
	if err := l.Wait(ctx, "PUT /api/v2/ticket_fields/{id}"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 3*time.Second {
		t.Fatalf("the paused route waited %s in total, want 3s", got)
	}
	// A shorter pause doesn't cut a longer one short.
	l.PauseAll(10 * time.Second)
	l.PauseAll(time.Second)
	c.reset()
	if err := l.Wait(ctx, "GET /api/v2/groups"); err != nil {
		t.Fatal(err)
	}
	if got := c.total(); got != 10*time.Second {
		t.Fatalf("waited %s, want the longer 10s pause", got)
	}
}

func TestLimiterFailsFastPastTheDeadline(t *testing.T) {
	l, c := fakeLimiter(1_000_000)
	l.PauseAll(time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := l.Wait(ctx, "GET /api/v2/groups")
	if err == nil || !strings.Contains(err.Error(), "longer than the time left") {
		t.Fatalf("err = %v, want a wait-past-deadline error", err)
	}
	if !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("err = %v, want the reason for the pause", err)
	}
	if got := c.total(); got != 0 {
		t.Fatalf("slept %s before failing, want no sleep", got)
	}

	l2, _ := fakeLimiter(1)
	_ = l2.Wait(context.Background(), "GET /api/v2/groups")
	err = l2.Wait(ctx, "GET /api/v2/groups")
	if err == nil || !strings.Contains(err.Error(), "budget (1 a minute)") {
		t.Fatalf("err = %v, want a budget error", err)
	}
}

func TestEndpointLimitsParse(t *testing.T) {
	h := http.Header{}
	h.Set("Zendesk-RateLimit-ticket-fields-index", "total=300; remaining=12; resets=41")
	h.Set("Zendesk-RateLimit-broken", "nonsense")
	h.Set("X-Rate-Limit", "700")
	got := endpointLimits(h)
	if len(got) != 1 {
		t.Fatalf("parsed %v, want one limit", got)
	}
	if lim := got["ticket-fields-index"]; lim != (endpointLimit{total: 300, remaining: 12, resets: 41}) {
		t.Fatalf("ticket-fields-index = %+v", lim)
	}
}

func TestWaitReasonNamesTheLimits(t *testing.T) {
	l, _ := fakeLimiter(0)
	if got := l.waitReason("GET /x"); !strings.Contains(got, "not yet known") || !strings.Contains(got, "budget 50") {
		t.Fatalf("reason = %q", got)
	}
	observe(l, "GET /x", "X-Rate-Limit", "400")
	l.PauseAll(time.Second)
	if got := l.waitReason("GET /x"); !strings.Contains(got, "400 a minute") || !strings.Contains(got, "rate limit was reached") {
		t.Fatalf("reason = %q", got)
	}
}
