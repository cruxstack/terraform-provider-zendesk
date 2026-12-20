// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestParseErrorBody(t *testing.T) {
	for _, tc := range []struct {
		name, body, code, msg string
	}{
		{"simple", `{"error":"RecordNotFound","description":"Not found"}`, "RecordNotFound", "Not found"},
		{"object", `{"error":{"title":"Forbidden","message":"You do not have access"}}`, "Forbidden", "You do not have access"},
		{
			"details",
			`{"error":"RecordInvalid","description":"Record validation errors","details":{"title":[{"description":"Title: is too long"}],"base":[{"description":"Something else"}]}}`,
			"RecordInvalid", "Record validation errors: base: Something else; title: Title: is too long",
		},
		{
			"errors array",
			`{"errors":[{"code":"TriggerCategoryNotEmpty","title":"Category not empty","detail":"Remove its active triggers first"}]}`,
			"TriggerCategoryNotEmpty", "Remove its active triggers first",
		},
		{"message only", `{"message":"Something happened"}`, "", "Something happened"},
		{"not json", "<html>Bad gateway</html>", "", "<html>Bad gateway</html>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, msg := parseErrorBody([]byte(tc.body))
			if code != tc.code || msg != tc.msg {
				t.Fatalf("got (%q, %q), want (%q, %q)", code, msg, tc.code, tc.msg)
			}
		})
	}
}

func TestRetryAfter(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"":      0,
		"7":     7 * time.Second,
		"0.25":  250 * time.Millisecond,
		"-3":    0,
		"later": 0,
	} {
		if got := retryAfter(in); got != want {
			t.Errorf("retryAfter(%q) = %s, want %s", in, got, want)
		}
	}
	future := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if got := retryAfter(future); got < 28*time.Second || got > 31*time.Second {
		t.Errorf("retryAfter(HTTP date in 30s) = %s", got)
	}
}

func TestErrorHelpers(t *testing.T) {
	e := &Error{Method: "GET", Path: "/api/v2/groups/1", Status: 404, Kind: KindNotFound, Code: "RecordNotFound",
		Message: "Not found", RequestID: "abc"}
	wrapped := fmt.Errorf("reading: %w", e)
	if !IsNotFound(wrapped) || KindOf(wrapped) != KindNotFound || StatusOf(wrapped) != 404 {
		t.Fatal("helpers don't see through wrapping")
	}
	if IsAmbiguous(wrapped) {
		t.Fatal("a 404 is not ambiguous")
	}
	want := "Zendesk GET /api/v2/groups/1 returned HTTP 404 (RecordNotFound): Not found [X-Zendesk-Request-Id: abc]"
	if e.Error() != want {
		t.Fatalf("Error() = %q, want %q", e.Error(), want)
	}
	net := &Error{Method: "POST", Path: "/api/v2/groups", Kind: KindNetwork, Err: errors.New("EOF"), Ambiguous: true}
	if net.Error() != "Zendesk POST /api/v2/groups failed: EOF" || !IsAmbiguous(net) {
		t.Fatalf("network error = %q", net.Error())
	}
	if KindOf(errors.New("plain")) != "" || StatusOf(errors.New("plain")) != 0 {
		t.Fatal("plain errors have no kind or status")
	}
}

func TestRouteOf(t *testing.T) {
	for in, want := range map[string]string{
		"GET /api/v2/groups":                              "GET /api/v2/groups",
		"PUT /api/v2/groups/360000123":                    "PUT /api/v2/groups/{id}",
		"GET /api/v2/webhooks/01GZ8Q7V3XKQ2N4ZJ5W6Y7A8B9": "GET /api/v2/webhooks/{id}",
		"GET /api/v2/custom_statuses/12.json":             "GET /api/v2/custom_statuses/{id}",
		"PATCH /api/v2/trigger_categories/10026":          "PATCH /api/v2/trigger_categories/{id}",
	} {
		var method, path string
		_, _ = fmt.Sscanf(in, "%s %s", &method, &path)
		if got := routeOf(method, path); got != want {
			t.Errorf("routeOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPolicy(t *testing.T) {
	b := Backoff{Base: time.Second, ServerMax: 30 * time.Second, RateLimitMax: time.Minute}
	for _, tc := range []struct {
		name      string
		method    string
		err       *Error
		retry     bool
		ambiguous bool
		exact     time.Duration
		max       time.Duration
	}{
		{"429 with Retry-After", "POST", &Error{Status: 429, Kind: KindRateLimited, RetryAfter: 7 * time.Second}, true, false, 7 * time.Second, 0},
		{"429 without Retry-After", "POST", &Error{Status: 429, Kind: KindRateLimited}, true, false, 0, time.Second},
		{"503 with Retry-After", "POST", &Error{Status: 503, Kind: KindServer, RetryAfter: 2 * time.Second}, true, false, 2 * time.Second, 0},
		{"503 without Retry-After on GET", "GET", &Error{Status: 503, Kind: KindServer}, true, false, 0, time.Second},
		{"500 on PUT", "PUT", &Error{Status: 500, Kind: KindServer}, true, false, 0, time.Second},
		{"500 on POST", "POST", &Error{Status: 500, Kind: KindServer}, false, true, 0, 0},
		{"network on POST", "POST", &Error{Kind: KindNetwork}, false, true, 0, 0},
		{"network on DELETE", "DELETE", &Error{Kind: KindNetwork}, true, false, 0, time.Second},
		{"404", "GET", &Error{Status: 404, Kind: KindNotFound}, false, false, 0, 0},
		{"422", "PUT", &Error{Status: 422, Kind: KindInvalid}, false, false, 0, 0},
		{"403", "GET", &Error{Status: 403, Kind: KindForbidden}, false, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := policy{method: tc.method}
			wait, retry := p.next(tc.err, 0, b)
			if retry != tc.retry {
				t.Fatalf("retry = %v, want %v", retry, tc.retry)
			}
			if tc.err.Ambiguous != tc.ambiguous {
				t.Fatalf("ambiguous = %v, want %v", tc.err.Ambiguous, tc.ambiguous)
			}
			if tc.exact > 0 && wait != tc.exact {
				t.Fatalf("wait = %s, want %s", wait, tc.exact)
			}
			if tc.max > 0 && wait > tc.max {
				t.Fatalf("wait = %s, want at most %s", wait, tc.max)
			}
		})
	}
}

func TestPolicyConflictsAreBounded(t *testing.T) {
	b := Backoff{Base: time.Millisecond, ServerMax: time.Millisecond}
	p := policy{method: "PUT"}
	for i := 0; i < maxConflictRetries; i++ {
		if _, retry := p.next(&Error{Status: 409, Kind: KindConflict}, i, b); !retry {
			t.Fatalf("conflict %d not retried", i+1)
		}
	}
	if _, retry := p.next(&Error{Status: 409, Kind: KindConflict}, maxConflictRetries, b); retry {
		t.Fatalf("conflict %d retried, want at most %d retries", maxConflictRetries+1, maxConflictRetries)
	}
}

func TestBackoffDelayIsCapped(t *testing.T) {
	b := Backoff{Base: time.Second, ServerMax: 30 * time.Second}
	for attempt := 0; attempt < 40; attempt++ {
		if d := b.delay(attempt, b.ServerMax); d < 0 || d > 30*time.Second {
			t.Fatalf("delay(%d) = %s", attempt, d)
		}
	}
}
