// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
	"golang.org/x/time/rate"
)

const (
	// assumedAccountLimit is used until Zendesk reports the account's limit.
	// It is the lowest current plan's limit.
	assumedAccountLimit = 200
	// defaultShare is the part of the account limit the provider spends when
	// no explicit budget is set. The rest is left to the account's other
	// clients: apps, identity provisioning and integrations.
	defaultShare = 0.25
	// headroom is the part of the account limit below which the provider
	// stops sending until the minute resets, because other clients are busy.
	headroom = 0.2
	// headroomPause is the wait when Zendesk doesn't say when the minute resets.
	headroomPause = 5 * time.Second
)

// Limiter spaces requests to one account. One limiter is shared by every
// operation of a provider configuration, so concurrent resources share the
// budget, and a 429 pauses all of them rather than each retrying alone.
type Limiter struct {
	mu           sync.Mutex
	configured   int
	accountLimit int
	bucket       *rate.Limiter
	pausedUntil  time.Time
	pauseReason  string
	routes       map[string]routePause

	now     func() time.Time
	sleepFn func(context.Context, time.Duration) error
}

type routePause struct {
	until  time.Time
	reason string
}

// NewLimiter returns a limiter. maxPerMinute caps the request rate; zero
// means a quarter of the account's limit, learned from Zendesk's headers.
func NewLimiter(maxPerMinute int) *Limiter {
	l := &Limiter{
		configured: maxPerMinute,
		routes:     map[string]routePause{},
		now:        time.Now,
		sleepFn:    realSleep,
	}
	b := l.budgetFor(assumedAccountLimit)
	l.bucket = rate.NewLimiter(perSecond(b), burstFor(b))
	return l
}

// WithClock replaces the limiter's clock and sleep, for tests.
func (l *Limiter) WithClock(now func() time.Time, sleep func(context.Context, time.Duration) error) *Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now, l.sleepFn = now, sleep
	return l
}

func perSecond(perMinute int) rate.Limit { return rate.Limit(float64(perMinute) / 60) }

func burstFor(perMinute int) int {
	b := perMinute / 20
	switch {
	case b < 1:
		return 1
	case b > 10:
		return 10
	}
	return b
}

func (l *Limiter) budgetFor(account int) int {
	if l.configured > 0 {
		return l.configured
	}
	b := int(float64(account) * defaultShare)
	if b < 1 {
		b = 1
	}
	return b
}

// Budget returns the provider's requests-per-minute budget.
func (l *Limiter) Budget() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.budgetFor(l.accountOrAssumed())
}

// AccountLimit returns the account's requests-per-minute limit, or 0 until
// Zendesk has reported it.
func (l *Limiter) AccountLimit() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.accountLimit
}

func (l *Limiter) accountOrAssumed() int {
	if l.accountLimit > 0 {
		return l.accountLimit
	}
	return assumedAccountLimit
}

// Wait blocks until a request to route may be sent: after any pause of the
// account or the route, and within the budget. It fails at once when the
// wait would run past ctx's deadline.
func (l *Limiter) Wait(ctx context.Context, route string) error {
	for {
		l.mu.Lock()
		now := l.now()
		until, reason := l.pausedUntil, l.pauseReason
		if rp, ok := l.routes[route]; ok && rp.until.After(until) {
			until, reason = rp.until, rp.reason
		}
		l.mu.Unlock()
		d := until.Sub(now)
		if d <= 0 {
			break
		}
		if err := l.waitFor(ctx, d, reason); err != nil {
			return err
		}
	}
	l.mu.Lock()
	now := l.now()
	r := l.bucket.ReserveN(now, 1)
	d := r.DelayFrom(now)
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		r.CancelAt(now)
		l.mu.Unlock()
		return fmt.Errorf("the provider's request budget (%d a minute) leaves no time before the operation's deadline", l.budgetFor(l.accountOrAssumed()))
	}
	l.mu.Unlock()
	if d > 0 {
		if d >= time.Second {
			tflog.Info(ctx, "waiting for the Zendesk request budget", map[string]any{"wait": d.String()})
		}
		return l.sleep(ctx, d)
	}
	return nil
}

func (l *Limiter) waitFor(ctx context.Context, d time.Duration, reason string) error {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		return fmt.Errorf("zendesk asked to wait %s (%s), longer than the time left in the operation", d.Round(time.Second), reason)
	}
	if d >= time.Second {
		tflog.Info(ctx, "Zendesk requests paused", map[string]any{"wait": d.String(), "reason": reason})
	}
	return l.sleep(ctx, d)
}

func (l *Limiter) sleep(ctx context.Context, d time.Duration) error {
	l.mu.Lock()
	fn := l.sleepFn
	l.mu.Unlock()
	return fn(ctx, d)
}

// PauseAll holds every request for d, after an account-level 429.
func (l *Limiter) PauseAll(d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pauseAllLocked(d, "the account's rate limit was reached")
}

func (l *Limiter) pauseAllLocked(d time.Duration, reason string) {
	if until := l.now().Add(d); until.After(l.pausedUntil) {
		l.pausedUntil, l.pauseReason = until, reason
	}
}

// PauseRoute holds requests to one endpoint for d, after its own limit was
// reached.
func (l *Limiter) PauseRoute(route string, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pauseRouteLocked(route, d, "the endpoint's rate limit was reached")
}

func (l *Limiter) pauseRouteLocked(route string, d time.Duration, reason string) {
	until := l.now().Add(d)
	if rp, ok := l.routes[route]; !ok || until.After(rp.until) {
		l.routes[route] = routePause{until: until, reason: reason}
	}
}

// Observe learns from a response's rate-limit headers: the account's limit,
// how much of it other clients leave, and each endpoint's own limit.
func (l *Limiter) Observe(route string, resp *http.Response) {
	h := resp.Header
	l.mu.Lock()
	defer l.mu.Unlock()
	if n, err := strconv.Atoi(firstHeader(h, "X-Rate-Limit", "Ratelimit-Limit")); err == nil && n > 0 && n != l.accountLimit {
		l.accountLimit = n
		b := l.budgetFor(n)
		l.bucket.SetLimitAt(l.now(), perSecond(b))
		l.bucket.SetBurstAt(l.now(), burstFor(b))
	}
	if rem, err := strconv.Atoi(firstHeader(h, "X-Rate-Limit-Remaining", "Ratelimit-Remaining")); err == nil && l.accountLimit > 0 {
		if float64(rem) < headroom*float64(l.accountLimit) {
			wait := headroomPause
			if s, err := strconv.Atoi(h.Get("Ratelimit-Reset")); err == nil && s > 0 {
				wait = time.Duration(s) * time.Second
			}
			l.pauseAllLocked(wait, fmt.Sprintf("other clients have used most of the account's limit (%d of %d left this minute)", rem, l.accountLimit))
		}
	}
	for name, lim := range endpointLimits(h) {
		if lim.remaining <= 0 {
			wait := time.Duration(lim.resets) * time.Second
			if wait <= 0 {
				wait = headroomPause
			}
			l.pauseRouteLocked(route, wait, fmt.Sprintf("the %s limit (%d a period) is used up", name, lim.total))
		}
	}
}

// waitReason describes the limits that apply to route, for errors.
func (l *Limiter) waitReason(route string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	reason := l.pauseReason
	if rp, ok := l.routes[route]; ok && rp.until.After(l.pausedUntil) {
		reason = rp.reason
	}
	acct := "not yet known"
	if l.accountLimit > 0 {
		acct = fmt.Sprintf("%d a minute", l.accountLimit)
	}
	msg := fmt.Sprintf("account limit %s, provider budget %d a minute", acct, l.budgetFor(l.accountOrAssumed()))
	if reason != "" {
		msg = reason + "; " + msg
	}
	return msg
}

type endpointLimit struct {
	total, remaining, resets int
}

// endpointLimits parses headers such as
// "Zendesk-RateLimit-ticket-fields-index: total=300; remaining=299; resets=41".
func endpointLimits(h http.Header) map[string]endpointLimit {
	out := map[string]endpointLimit{}
	for k, vs := range h {
		lk := strings.ToLower(k)
		if !strings.HasPrefix(lk, "zendesk-ratelimit-") || len(vs) == 0 {
			continue
		}
		name := strings.TrimPrefix(lk, "zendesk-ratelimit-")
		lim := endpointLimit{remaining: 1}
		ok := false
		for _, part := range strings.Split(vs[0], ";") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			n, err := strconv.Atoi(strings.TrimSpace(kv[1]))
			if err != nil {
				continue
			}
			switch strings.TrimSpace(kv[0]) {
			case "total":
				lim.total = n
			case "remaining":
				lim.remaining, ok = n, true
			case "resets":
				lim.resets = n
			}
		}
		if ok {
			out[name] = lim
		}
	}
	return out
}

func realSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
