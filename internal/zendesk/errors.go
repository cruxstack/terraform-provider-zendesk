// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind classifies a failed call.
type Kind string

const (
	KindNotFound      Kind = "not_found"
	KindUnauthorized  Kind = "unauthorized"
	KindForbidden     Kind = "forbidden"
	KindInvalid       Kind = "invalid"
	KindConflict      Kind = "conflict"
	KindRateLimited   Kind = "rate_limited"
	KindServer        Kind = "server"
	KindNetwork       Kind = "network"
	KindTimeout       Kind = "timeout"
	KindTokenExchange Kind = "token_exchange"
	KindOther         Kind = "other"
)

// Error is a failed Zendesk API call.
type Error struct {
	Method string
	Path   string
	Status int
	Kind   Kind
	// Code is Zendesk's error code, such as "RecordInvalid".
	Code string
	// Message is Zendesk's description, with field details appended.
	Message string
	// RequestID is the X-Zendesk-Request-Id header, for Zendesk support.
	RequestID string
	// RetryAfter is the Retry-After header.
	RetryAfter time.Duration
	// EndpointLimit names the endpoint rate limit that was exhausted, when
	// the 429 came from one rather than the account limit.
	EndpointLimit string
	// AccountLimit is the account's requests-per-minute limit, if known.
	AccountLimit int
	// Ambiguous marks a create whose outcome is unknown: an earlier attempt
	// may have succeeded.
	Ambiguous bool
	// DeadlineTooShort is set when Zendesk asked for a longer wait than the
	// time left in the operation.
	DeadlineTooShort time.Duration
	Err              error
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Zendesk %s %s", e.Method, e.Path)
	if e.Status != 0 {
		fmt.Fprintf(&b, " returned HTTP %d", e.Status)
	} else {
		b.WriteString(" failed")
	}
	if e.Code != "" {
		fmt.Fprintf(&b, " (%s)", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	} else if e.Err != nil {
		fmt.Fprintf(&b, ": %s", e.Err)
	}
	if e.RequestID != "" {
		fmt.Fprintf(&b, " [X-Zendesk-Request-Id: %s]", e.RequestID)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the kind of err, or "" when err isn't an *Error.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ""
}

// IsNotFound reports a 404.
func IsNotFound(err error) bool { return KindOf(err) == KindNotFound }

// IsAmbiguous reports a create whose outcome is unknown.
func IsAmbiguous(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Ambiguous
}

// StatusOf returns the HTTP status of err, or 0.
func StatusOf(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func errorFrom(method, path string, resp *http.Response) *Error {
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	e := &Error{
		Method:     method,
		Path:       path,
		Status:     resp.StatusCode,
		RequestID:  resp.Header.Get("X-Zendesk-Request-Id"),
		RetryAfter: retryAfter(resp.Header.Get("Retry-After")),
	}
	if n, err := strconv.Atoi(firstHeader(resp.Header, "X-Rate-Limit", "Ratelimit-Limit")); err == nil {
		e.AccountLimit = n
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		for name, lim := range endpointLimits(resp.Header) {
			if lim.remaining <= 0 {
				e.EndpointLimit = name
			}
		}
	}
	e.Code, e.Message = parseErrorBody(body)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		e.Kind = KindNotFound
	case resp.StatusCode == http.StatusUnauthorized:
		e.Kind = KindUnauthorized
	case resp.StatusCode == http.StatusForbidden:
		e.Kind = KindForbidden
	case resp.StatusCode == http.StatusConflict:
		e.Kind = KindConflict
	case resp.StatusCode == http.StatusTooManyRequests:
		e.Kind = KindRateLimited
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		e.Kind = KindInvalid
	case resp.StatusCode >= 500:
		e.Kind = KindServer
	default:
		e.Kind = KindOther
	}
	return e
}

func firstHeader(h http.Header, names ...string) string {
	for _, n := range names {
		if v := h.Get(n); v != "" {
			return v
		}
	}
	return ""
}

func retryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && s >= 0 {
		return time.Duration(s * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// parseErrorBody reads the error shapes Zendesk uses:
//
//	{"error":"RecordNotFound","description":"Not found"}
//	{"error":{"title":"Forbidden","message":"..."}}
//	{"error":"RecordInvalid","description":"...","details":{"name":[{"description":"..."}]}}
//	{"errors":[{"code":"...","title":"...","detail":"..."}]}
func parseErrorBody(body []byte) (string, string) {
	var raw struct {
		Error       json.RawMessage `json:"error"`
		Description string          `json:"description"`
		Message     string          `json:"message"`
		Details     map[string]any  `json:"details"`
		Errors      []struct {
			Code   string `json:"code"`
			Title  string `json:"title"`
			Detail string `json:"detail"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &raw) != nil {
		s := strings.TrimSpace(string(body))
		if len(s) > 300 {
			s = s[:300] + "..."
		}
		return "", s
	}
	var code, msg string
	if len(raw.Error) > 0 {
		var s string
		if json.Unmarshal(raw.Error, &s) == nil {
			code = s
		} else {
			var o struct {
				Title   string `json:"title"`
				Message string `json:"message"`
			}
			if json.Unmarshal(raw.Error, &o) == nil {
				code, msg = o.Title, o.Message
			}
		}
	}
	if raw.Description != "" {
		msg = raw.Description
	}
	if msg == "" {
		msg = raw.Message
	}
	var parts []string
	for _, e := range raw.Errors {
		if code == "" {
			code = e.Code
		}
		switch {
		case e.Detail != "":
			parts = append(parts, e.Detail)
		case e.Title != "":
			parts = append(parts, e.Title)
		}
	}
	keys := make([]string, 0, len(raw.Details))
	for k := range raw.Details {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, detailText(k, raw.Details[k]))
	}
	if len(parts) > 0 {
		if msg != "" {
			msg += ": "
		}
		msg += strings.Join(parts, "; ")
	}
	return code, msg
}

func detailText(field string, v any) string {
	list, ok := v.([]any)
	if !ok {
		return fmt.Sprintf("%s: %v", field, v)
	}
	var out []string
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if d, ok := m["description"].(string); ok && d != "" {
				out = append(out, d)
				continue
			}
		}
		out = append(out, fmt.Sprint(item))
	}
	return fmt.Sprintf("%s: %s", field, strings.Join(out, ", "))
}
