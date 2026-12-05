// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

// Package fake is an in-memory fake of the parts of the Zendesk Support API
// the provider calls, for unit and acceptance tests. It is written from
// Zendesk's documentation, enforces OAuth scopes and rate limits with
// Zendesk's headers, and can inject failures. No test talks to a real
// Zendesk account.
package fake

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Defaults for a new fake account.
const (
	Subdomain = "example"
	// AdminToken acts as AdminUserID with the read and write scopes.
	AdminToken = "fake-admin-token"
	// ReadToken acts as AdminUserID with the read scope only.
	ReadToken = "fake-read-token"
	// AgentToken acts as AgentUserID, an agent, with read and write.
	AgentToken = "fake-agent-token"
	// ClientID and ClientSecret are a confidential OAuth client owned by
	// AdminUserID, for the client credentials grant.
	ClientID     = "fake-oauth-client"
	ClientSecret = "fake-oauth-secret"

	AdminUserID int64 = 1001
	AgentUserID int64 = 1002
)

// EndpointLimit is an endpoint's own limit, reported in a
// Zendesk-RateLimit-<Name> header.
type EndpointLimit struct {
	Name string
	// Total is requests a minute.
	Total int
}

// Profile is an account's rate limits.
type Profile struct {
	Name string
	// AccountLimit is requests a minute for the whole account.
	AccountLimit int
	// Endpoints are endpoint limits keyed by route, such as
	// "GET /api/v2/ticket_fields".
	Endpoints map[string]EndpointLimit
}

// DefaultProfile is a production account on the highest plan.
func DefaultProfile() Profile {
	return Profile{Name: "default", AccountLimit: 2500, Endpoints: map[string]EndpointLimit{
		"GET /api/v2/ticket_fields":      {Name: "ticket-fields-index", Total: 300},
		"PUT /api/v2/ticket_fields/{id}": {Name: "ticket-fields-update", Total: 75},
	}}
}

// SandboxProfile is a sandbox account, with lower endpoint limits.
func SandboxProfile() Profile {
	p := DefaultProfile()
	p.Name = "sandbox"
	p.Endpoints["GET /api/v2/ticket_fields"] = EndpointLimit{Name: "ticket-fields-index", Total: 40}
	p.Endpoints["PUT /api/v2/ticket_fields/{id}"] = EndpointLimit{Name: "ticket-fields-update", Total: 50}
	return p
}

// TrialProfile is a trial account: the lowest account limit and endpoint
// limits.
func TrialProfile() Profile {
	p := DefaultProfile()
	p.Name = "trial"
	p.AccountLimit = 200
	p.Endpoints["GET /api/v2/ticket_fields"] = EndpointLimit{Name: "ticket-fields-index", Total: 20}
	p.Endpoints["PUT /api/v2/ticket_fields/{id}"] = EndpointLimit{Name: "ticket-fields-update", Total: 25}
	return p
}

// Call is one API request the fake received.
type Call struct {
	Method string
	Path   string
	// Route is the matched pattern with IDs as {id}, such as
	// "PUT /api/v2/groups/{id}".
	Route string
	Query url.Values
	Body  []byte
	// Status is the response status.
	Status int
}

// Failure is an error the fake returns for one call.
type Failure struct {
	Status int
	// RetryAfter is sent as Retry-After. Zendesk sends whole seconds; the
	// fake sends fractions for shorter waits in tests.
	RetryAfter time.Duration
	// Code and Description make the error body. Defaults suit Status.
	Code        string
	Description string
	// EndpointLimit names an endpoint limit for a 429, sent as an exhausted
	// Zendesk-RateLimit-<name> header. Without it, a 429 is account-level.
	EndpointLimit string
	// Commit applies the request before failing, like a server error after
	// the write landed.
	Commit bool
	// Drop closes the connection without a response.
	Drop bool
}

// Quirks switches on behaviours the provider must cope with. Each area keeps
// its own switches.
type Quirks struct {
	Accounts AccountQuirks
	Fields   FieldQuirks
	Rules    RuleQuirks
	Views    ViewQuirks
	Content  ContentQuirks
}

// Server is a running fake account.
type Server struct {
	*httptest.Server

	mu  sync.Mutex
	mux *http.ServeMux

	// Quirks may be changed between calls.
	Quirks Quirks
	// Profile sets the rate limits.
	Profile Profile
	// MaxPageSize caps page[size] and per_page. Tests lower it to make lists
	// span pages.
	MaxPageSize int
	// Now is the fake's clock.
	Now func() time.Time
	// Inject, when set, is asked before every API call and can make it fail.
	Inject func(Call) *Failure

	failures map[string][]Failure
	calls    []Call

	tokens   map[string]token
	minted   int
	noExpiry int
	scopes   map[string]string

	window    time.Time
	used      int
	external  int
	routeUsed map[string]int

	nextID int64
	stores map[string]*Store

	accounts accountsState
	fields   fieldsState
	rules    rulesState
	views    viewsState
	content  contentState
}

type token struct {
	userID  int64
	scopes  map[string]bool
	expiry  time.Time
	minted  bool
	revoked bool
}

// New starts a fake account with an admin, an agent, the account's default
// group, and the seed data of each area.
func New() *Server {
	s := &Server{
		mux:         http.NewServeMux(),
		Profile:     DefaultProfile(),
		MaxPageSize: 100,
		Now:         time.Now,
		failures:    map[string][]Failure{},
		tokens:      map[string]token{},
		scopes:      map[string]string{},
		routeUsed:   map[string]int{},
		nextID:      360000000000,
		stores:      map[string]*Store{},
	}
	all := map[string]bool{"read": true, "write": true}
	s.tokens[AdminToken] = token{userID: AdminUserID, scopes: all}
	s.tokens[ReadToken] = token{userID: AdminUserID, scopes: map[string]bool{"read": true}}
	s.tokens[AgentToken] = token{userID: AgentUserID, scopes: all}

	s.registerCore()
	s.registerAccounts()
	s.registerFields()
	s.registerRules()
	s.registerViews()
	s.registerContent()

	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

// Handle registers an API route. Handlers run one at a time with the
// server's lock held, so they use the stores without locking.
func (s *Server) Handle(pattern string, h func(w http.ResponseWriter, r *http.Request)) {
	s.mux.HandleFunc(pattern, h)
}

// RequireScope makes route need scope, such as "security:read", instead of
// read or write.
func (s *Server) RequireScope(route, scope string) {
	s.scopes[route] = scope
}

// FailNext makes the next n calls to route fail with f.
func (s *Server) FailNext(route string, n int, f Failure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := 0; i < n; i++ {
		s.failures[route] = append(s.failures[route], f)
	}
}

// Calls returns the API calls received so far.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// CallCount counts calls to route.
func (s *Server) CallCount(route string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c.Route == route {
			n++
		}
	}
	return n
}

// ResetCalls forgets the calls received so far.
func (s *Server) ResetCalls() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = nil
}

// UseExternal counts n requests from other clients against the current
// minute, as the account's apps and integrations would.
func (s *Server) UseExternal(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rollWindow()
	s.external += n
}

// Minted counts tokens minted with the client credentials grant, and those
// minted without expires_in.
func (s *Server) Minted() (total, withoutExpiry int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.minted, s.noExpiry
}

// RevokeMinted revokes every minted token, so the next call with one
// returns 401.
func (s *Server) RevokeMinted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, t := range s.tokens {
		if t.minted {
			t.revoked = true
			s.tokens[k] = t
		}
	}
}

// AddToken adds a bearer token acting as userID with scopes.
func (s *Server) AddToken(value string, userID int64, scopes ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]bool{}
	for _, sc := range scopes {
		m[sc] = true
	}
	s.tokens[value] = token{userID: userID, scopes: m}
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/oauth/tokens" {
		s.mintToken(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))

	_, pattern := s.mux.Handler(r)
	route := routeName(pattern)
	call := Call{Method: r.Method, Path: r.URL.Path, Route: route, Query: r.URL.Query(), Body: body}
	w.Header().Set("X-Zendesk-Request-Id", requestID())
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	status := s.admit(w, r, route, call)
	if status != 0 {
		s.record(call, status)
		return
	}
	if pattern == "" {
		s.record(call, http.StatusNotFound)
		WriteError(w, http.StatusNotFound, "InvalidEndpoint", "Not found")
		return
	}

	s.mu.Lock()
	inject := s.Inject
	var f *Failure
	if q := s.failures[route]; len(q) > 0 {
		f = &q[0]
		s.failures[route] = q[1:]
	}
	s.mu.Unlock()
	if f == nil && inject != nil {
		f = inject(call)
	}
	if f != nil {
		if f.Commit {
			rec := httptest.NewRecorder()
			s.mu.Lock()
			s.mux.ServeHTTP(rec, r)
			s.mu.Unlock()
		}
		s.record(call, f.Status)
		s.fail(w, *f)
		return
	}

	rw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	s.mu.Lock()
	s.mux.ServeHTTP(rw, r)
	s.mu.Unlock()
	s.record(call, rw.status)
}

// admit authenticates the call and applies the rate limits. It returns the
// status written when the call is refused, or 0.
func (s *Server) admit(w http.ResponseWriter, r *http.Request, route string, call Call) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	if !ok || tok.revoked || (!tok.expiry.IsZero() && s.Now().After(tok.expiry)) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":             "invalid_token",
			"error_description": "The access token provided is expired, revoked, malformed or invalid for other reasons.",
		})
		return http.StatusUnauthorized
	}
	need := "write"
	if r.Method == http.MethodGet {
		need = "read"
	}
	if sc, ok := s.scopes[route]; ok {
		need = sc
	}
	if !tok.scopes[need] {
		WriteError(w, http.StatusForbidden, "Forbidden", "You do not have access to this page. Please contact the account "+
			"owner of this help desk for further help.")
		return http.StatusForbidden
	}

	s.rollWindow()
	s.used++
	limit := s.Profile.AccountLimit
	reset := s.resetSeconds()
	remaining := limit - s.used - s.external
	if remaining < 0 {
		remaining = 0
	}
	h := w.Header()
	h.Set("X-Rate-Limit", strconv.Itoa(limit))
	h.Set("X-Rate-Limit-Remaining", strconv.Itoa(remaining))
	h.Set("Ratelimit-Limit", strconv.Itoa(limit))
	h.Set("Ratelimit-Remaining", strconv.Itoa(remaining))
	h.Set("Ratelimit-Reset", strconv.Itoa(reset))
	if s.used+s.external > limit {
		h.Set("Retry-After", strconv.Itoa(reset))
		WriteError(w, http.StatusTooManyRequests, "TooManyRequests", "You have exceeded the rate limit.")
		return http.StatusTooManyRequests
	}
	if el, ok := s.Profile.Endpoints[route]; ok {
		s.routeUsed[route]++
		left := el.Total - s.routeUsed[route]
		if left < 0 {
			left = 0
		}
		h.Set("Zendesk-RateLimit-"+el.Name, fmt.Sprintf("total=%d; remaining=%d; resets=%d", el.Total, left, reset))
		if s.routeUsed[route] > el.Total {
			h.Set("Retry-After", strconv.Itoa(reset))
			WriteError(w, http.StatusTooManyRequests, "TooManyRequests", "You have exceeded the rate limit for this endpoint.")
			return http.StatusTooManyRequests
		}
	}
	return 0
}

func (s *Server) rollWindow() {
	start := s.Now().Truncate(time.Minute)
	if !start.Equal(s.window) {
		s.window, s.used, s.external = start, 0, 0
		s.routeUsed = map[string]int{}
	}
}

func (s *Server) resetSeconds() int {
	left := s.window.Add(time.Minute).Sub(s.Now()).Seconds()
	n := int(math.Ceil(left))
	if n < 1 {
		n = 1
	}
	return n
}

func (s *Server) fail(w http.ResponseWriter, f Failure) {
	if f.Drop {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		panic(http.ErrAbortHandler)
	}
	if f.RetryAfter > 0 {
		w.Header().Set("Retry-After", formatSeconds(f.RetryAfter))
	}
	if f.EndpointLimit != "" {
		w.Header().Set("Zendesk-RateLimit-"+f.EndpointLimit, fmt.Sprintf("total=10; remaining=0; resets=%s",
			strconv.Itoa(int(math.Ceil(f.RetryAfter.Seconds())))))
	}
	code, desc := f.Code, f.Description
	if code == "" {
		switch f.Status {
		case http.StatusTooManyRequests:
			code, desc = "TooManyRequests", "You have exceeded the rate limit."
		case http.StatusConflict:
			code, desc = "Conflict", "The request conflicts with another change. Try again."
		case http.StatusServiceUnavailable:
			code, desc = "DatabaseError", "A database timeout or deadlock occurred."
		default:
			code, desc = "InternalError", "Something went wrong."
		}
	}
	WriteError(w, f.Status, code, desc)
}

func (s *Server) record(c Call, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Status = status
	s.calls = append(s.calls, c)
}

// routeName turns a mux pattern into a route, such as
// "PUT /api/v2/groups/{id}".
func routeName(pattern string) string {
	parts := strings.Split(pattern, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			parts[i] = "{id}"
		}
	}
	return strings.Join(parts, "/")
}

func formatSeconds(d time.Duration) string {
	if d%time.Second == 0 {
		return strconv.Itoa(int(d / time.Second))
	}
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}

func requestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
