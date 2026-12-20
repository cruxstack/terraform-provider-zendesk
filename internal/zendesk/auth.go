// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type tokenSource interface {
	// token returns a bearer token, minting one if needed.
	token(ctx context.Context) (string, error)
	// renew drops the current token after a 401 and reports whether a new
	// one can be minted.
	renew() bool
}

type staticToken struct{ value string }

func (s *staticToken) token(context.Context) (string, error) { return s.value, nil }
func (s *staticToken) renew() bool                           { return false }

// tokenError is a failed token request.
type tokenError struct {
	status int
	msg    string
}

func (e *tokenError) Error() string {
	if e.status != 0 {
		return fmt.Sprintf("the token request returned HTTP %d: %s", e.status, e.msg)
	}
	return "the token request failed: " + e.msg
}

// clientCredentials mints tokens with the OAuth client credentials grant.
// expires_in is always sent: clients created before 2026-04-30 otherwise
// mint tokens that never expire.
type clientCredentials struct {
	c        *Client
	id       string
	secret   string
	lifetime time.Duration
	scope    string

	mu      sync.Mutex
	current string
	expiry  time.Time
}

func (cc *clientCredentials) token(ctx context.Context) (string, error) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.current != "" && time.Until(cc.expiry) > time.Minute {
		return cc.current, nil
	}
	tok, ttl, err := cc.mint(ctx)
	if err != nil {
		return "", err
	}
	cc.current, cc.expiry = tok, time.Now().Add(ttl)
	return tok, nil
}

func (cc *clientCredentials) renew() bool {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	cc.current = ""
	return true
}

func (cc *clientCredentials) mint(ctx context.Context) (string, time.Duration, error) {
	body, _ := json.Marshal(map[string]any{
		"grant_type":    "client_credentials",
		"client_id":     cc.id,
		"client_secret": cc.secret,
		"scope":         cc.scope,
		"expires_in":    int(cc.lifetime.Seconds()),
	})
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cc.c.baseURL+"/oauth/tokens", bytes.NewReader(body))
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if cc.c.userAgent != "" {
			req.Header.Set("User-Agent", cc.c.userAgent)
		}
		resp, err := cc.c.http.Do(req)
		if err != nil {
			lastErr = &tokenError{msg: err.Error()}
		} else {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var out struct {
					AccessToken string `json:"access_token"`
					ExpiresIn   int    `json:"expires_in"`
				}
				if err := json.Unmarshal(b, &out); err != nil || out.AccessToken == "" {
					return "", 0, &tokenError{status: resp.StatusCode, msg: "the response had no access_token"}
				}
				ttl := cc.lifetime
				if out.ExpiresIn > 0 {
					ttl = time.Duration(out.ExpiresIn) * time.Second
				}
				return out.AccessToken, ttl, nil
			}
			_, msg := parseErrorBody(b)
			var oauth struct {
				Error            string `json:"error"`
				ErrorDescription string `json:"error_description"`
			}
			if json.Unmarshal(b, &oauth) == nil && oauth.ErrorDescription != "" {
				msg = oauth.Error + ": " + oauth.ErrorDescription
			}
			lastErr = &tokenError{status: resp.StatusCode, msg: msg}
			if resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
				return "", 0, lastErr
			}
		}
		if err := realSleep(ctx, time.Duration(attempt+1)*2*time.Second); err != nil {
			return "", 0, lastErr
		}
	}
	return "", 0, lastErr
}
