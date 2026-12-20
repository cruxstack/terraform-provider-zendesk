// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

// Package zendesk is a small client for the Zendesk Support API with the
// authentication, rate limiting and retries the provider needs.
package zendesk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/terraform-plugin-log/tflog"
)

// DefaultCallTimeout bounds calls whose context carries no deadline.
const DefaultCallTimeout = 10 * time.Minute

var subdomainRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Config selects the account and the credential.
type Config struct {
	// Subdomain is the account's subdomain: "example" in example.zendesk.com.
	Subdomain string
	// AccessToken is an OAuth access token used as is.
	AccessToken string
	// ClientID and ClientSecret mint tokens with the client credentials grant.
	ClientID     string
	ClientSecret string
	// TokenLifetime is sent as expires_in when minting tokens.
	TokenLifetime time.Duration
	// Scope is the space-separated scope requested when minting tokens.
	Scope string
	// MaxRequestsPerMinute caps the provider's request rate. Zero means a
	// quarter of the account's limit.
	MaxRequestsPerMinute int
	// UserAgent is sent with every request.
	UserAgent string
}

// Client calls the Zendesk API for one account.
type Client struct {
	baseURL   string
	http      *http.Client
	auth      tokenSource
	limiter   *Limiter
	userAgent string
	backoff   Backoff

	// Mode describes the credential, for messages.
	Mode string
	// Subdomain is the account's subdomain.
	Subdomain string

	locks     sync.Map // write lock per object type
	snapshots sync.Map // list snapshot per object type
	created   sync.Map // "kind/id" of objects this client created
}

// Option changes how a client is built. Options are for tests.
type Option func(*Client)

// WithBaseURL sends requests to base instead of https://<subdomain>.zendesk.com.
func WithBaseURL(base string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(base, "/") }
}

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// WithBackoff replaces the retry backoff.
func WithBackoff(b Backoff) Option {
	return func(c *Client) { c.backoff = b }
}

// WithLimiter replaces the rate limiter.
func WithLimiter(l *Limiter) Option {
	return func(c *Client) { c.limiter = l }
}

// New builds a client. It makes no request.
func New(cfg Config, opts ...Option) (*Client, error) {
	if !subdomainRE.MatchString(cfg.Subdomain) {
		return nil, fmt.Errorf("subdomain %q is not valid: use the account's subdomain only, such as \"example\" for example.zendesk.com", cfg.Subdomain)
	}
	c := &Client{
		baseURL:   "https://" + cfg.Subdomain + ".zendesk.com",
		http:      &http.Client{Timeout: 2 * time.Minute},
		userAgent: cfg.UserAgent,
		backoff:   DefaultBackoff,
		Subdomain: cfg.Subdomain,
	}
	c.limiter = NewLimiter(cfg.MaxRequestsPerMinute)
	for _, o := range opts {
		o(c)
	}
	switch {
	case cfg.AccessToken != "":
		c.auth = &staticToken{value: cfg.AccessToken}
		c.Mode = "access token"
	case cfg.ClientID != "" && cfg.ClientSecret != "":
		lifetime := cfg.TokenLifetime
		if lifetime == 0 {
			lifetime = 30 * time.Minute
		}
		scope := cfg.Scope
		if scope == "" {
			scope = "read write"
		}
		c.auth = &clientCredentials{c: c, id: cfg.ClientID, secret: cfg.ClientSecret, lifetime: lifetime, scope: scope}
		c.Mode = "client credentials"
	default:
		return nil, errors.New("no credentials: set access_token, or client_id and client_secret")
	}
	return c, nil
}

// Limiter returns the client's rate limiter.
func (c *Client) Limiter() *Limiter { return c.limiter }

// Get reads path into out.
func (c *Client) Get(ctx context.Context, path string, query url.Values, out any) error {
	return c.Do(ctx, http.MethodGet, path, query, nil, out)
}

// Write sends a create, update or delete for an object type. Writes to the
// same type are serialized, and the type's list snapshot is dropped.
func (c *Client) Write(ctx context.Context, kind, method, path string, body, out any) error {
	unlock := c.lockKind(kind)
	defer unlock()
	defer c.Invalidate(kind)
	return c.Do(ctx, method, path, nil, body, out)
}

func (c *Client) lockKind(kind string) func() {
	v, _ := c.locks.LoadOrStore(kind, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

// Do sends one API request with rate limiting and retries. body is encoded
// as JSON; out, when not nil, receives the decoded response.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultCallTimeout)
		defer cancel()
	}
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding the request body: %w", err)
		}
		payload = b
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	route := routeOf(method, path)
	p := policy{method: method}
	for attempt := 0; ; attempt++ {
		if err := c.limiter.Wait(ctx, route); err != nil {
			return &Error{Method: method, Path: path, Kind: KindRateLimited, Err: err, Message: c.limiter.waitReason(route)}
		}
		resp, sent, err := c.send(ctx, method, target, payload) //nolint:bodyclose // decode and errorFrom close it
		if err != nil {
			if ctx.Err() != nil {
				// A create cancelled in flight may still have landed.
				return &Error{Method: method, Path: path, Kind: KindTimeout, Err: err,
					Ambiguous: p.ambiguous || (sent && !p.idempotent())}
			}
			var te *tokenError
			if errors.As(err, &te) {
				return &Error{Method: method, Path: path, Kind: KindTokenExchange, Status: te.status, Message: te.msg, Err: err}
			}
			e := &Error{Method: method, Path: path, Kind: KindNetwork, Err: err}
			wait, retry := p.next(e, attempt, c.backoff)
			if !retry {
				return e
			}
			if err := c.sleepWithin(ctx, wait, e); err != nil {
				return err
			}
			continue
		}
		c.limiter.Observe(route, resp)
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return decode(resp, out)
		}
		e := errorFrom(method, path, resp)
		if e.Status == http.StatusUnauthorized && !p.renewed && c.auth.renew() {
			p.renewed = true
			continue
		}
		wait, retry := p.next(e, attempt, c.backoff)
		if !retry {
			e.Ambiguous = e.Ambiguous || p.ambiguous
			return e
		}
		if e.Status == http.StatusTooManyRequests {
			if e.EndpointLimit != "" {
				c.limiter.PauseRoute(route, wait)
			} else {
				c.limiter.PauseAll(wait)
			}
		}
		tflog.Debug(ctx, "retrying Zendesk request", map[string]any{
			"method": method, "path": path, "status": e.Status, "wait": wait.String(), "attempt": attempt + 1,
		})
		if err := c.sleepWithin(ctx, wait, e); err != nil {
			return err
		}
	}
}

// sleepWithin waits d, or fails at once when d runs past the deadline.
func (c *Client) sleepWithin(ctx context.Context, d time.Duration, last *Error) error {
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < d {
		last.DeadlineTooShort = d
		return last
	}
	if d >= time.Second {
		tflog.Info(ctx, "waiting before retrying a Zendesk request", map[string]any{
			"wait": d.String(), "status": last.Status, "path": last.Path,
		})
	}
	if err := c.limiter.sleep(ctx, d); err != nil {
		last.Err = errors.Join(last.Err, err)
		if last.Kind == "" {
			last.Kind = KindTimeout
		}
		return last
	}
	return nil
}

// send sends one attempt. sent reports whether the request was handed to
// the HTTP client, so a failure may have reached Zendesk.
func (c *Client) send(ctx context.Context, method, target string, payload []byte) (resp *http.Response, sent bool, err error) {
	token, err := c.auth.token(ctx)
	if err != nil {
		return nil, false, err
	}
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	start := time.Now()
	logFields := map[string]any{"method": method, "url": redactQuery(target)}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = c.http.Do(req)
	logFields["duration_ms"] = time.Since(start).Milliseconds()
	if err != nil {
		logFields["error"] = err.Error()
		tflog.Debug(ctx, "Zendesk request failed", logFields)
		return nil, true, err
	}
	logFields["status"] = resp.StatusCode
	for _, h := range []string{"X-Rate-Limit", "X-Rate-Limit-Remaining", "Ratelimit-Reset", "X-Zendesk-Request-Id"} {
		if v := resp.Header.Get(h); v != "" {
			logFields[strings.ToLower(h)] = v
		}
	}
	for k, v := range resp.Header {
		if strings.HasPrefix(strings.ToLower(k), "zendesk-ratelimit-") && len(v) > 0 {
			logFields[strings.ToLower(k)] = v[0]
		}
	}
	tflog.Debug(ctx, "Zendesk request", logFields)
	return resp, true, nil
}

func decode(resp *http.Response, out any) error {
	defer func() { _ = resp.Body.Close() }()
	if out == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("decoding the Zendesk response: %w", err)
	}
	return nil
}

var idSegment = regexp.MustCompile(`^(\d+|[0-9a-fA-F-]{20,}|[0-9A-Z]{26})(\.json)?$`)

// routeOf names an endpoint with IDs replaced, such as "GET /api/v2/groups/{id}".
func routeOf(method, path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if idSegment.MatchString(p) {
			parts[i] = "{id}"
		}
	}
	return method + " " + strings.Join(parts, "/")
}

func redactQuery(target string) string {
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	q := u.Query()
	for k := range q {
		if strings.Contains(strings.ToLower(k), "token") || strings.Contains(strings.ToLower(k), "secret") {
			q.Set(k, "REDACTED")
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
