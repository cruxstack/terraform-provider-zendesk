// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"math/rand/v2"
	"net/http"
	"time"
)

// Backoff is exponential with full jitter.
type Backoff struct {
	// Base is the first ceiling; it doubles with each attempt.
	Base time.Duration
	// ServerMax caps waits after server and network errors.
	ServerMax time.Duration
	// RateLimitMax caps waits after a 429 without Retry-After.
	RateLimitMax time.Duration
	// Jitter is the most added to a Retry-After wait, so paused requests
	// don't resume together.
	Jitter time.Duration
}

// DefaultBackoff is used unless a test replaces it.
var DefaultBackoff = Backoff{Base: time.Second, ServerMax: 30 * time.Second, RateLimitMax: time.Minute, Jitter: time.Second}

// maxConflictRetries bounds retries of 409 responses.
const maxConflictRetries = 5

func (b Backoff) delay(attempt int, ceiling time.Duration) time.Duration {
	if attempt > 20 {
		attempt = 20
	}
	d := b.Base << attempt
	if d <= 0 || d > ceiling {
		d = ceiling
	}
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Float64() * float64(d))
}

func (b Backoff) jitter() time.Duration {
	if b.Jitter <= 0 {
		return 0
	}
	return time.Duration(rand.Float64() * float64(b.Jitter))
}

// policy decides whether a failed attempt is retried and after how long.
type policy struct {
	method    string
	conflicts int
	renewed   bool
	// ambiguous is set once a create may have reached Zendesk.
	ambiguous bool
}

func (p *policy) idempotent() bool {
	switch p.method {
	case http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	}
	return false
}

// next returns the wait before the next attempt, and false when the error
// is final.
func (p *policy) next(e *Error, attempt int, b Backoff) (time.Duration, bool) {
	switch {
	case e.Status == http.StatusTooManyRequests:
		// Not processed, so every method is retried.
		if e.RetryAfter > 0 {
			return e.RetryAfter + b.jitter(), true
		}
		return b.delay(attempt, b.RateLimitMax), true
	case e.Status == http.StatusServiceUnavailable && e.RetryAfter > 0:
		// Zendesk documents this as a database timeout or deadlock.
		return e.RetryAfter + b.jitter(), true
	case e.Kind == KindServer || e.Kind == KindNetwork:
		if !p.idempotent() {
			p.ambiguous = true
			e.Ambiguous = true
			return 0, false
		}
		return b.delay(attempt, b.ServerMax), true
	case e.Status == http.StatusConflict:
		if p.conflicts >= maxConflictRetries {
			return 0, false
		}
		p.conflicts++
		return b.delay(p.conflicts, b.ServerMax), true
	}
	return 0, false
}
