// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// maxPages stops a list that never ends.
const maxPages = 2000

// Collection describes an object type: where it is listed and read, and the
// JSON keys that wrap it.
type Collection struct {
	// Kind keys the write lock and the list snapshot, such as "groups".
	Kind string
	// ListPath is the list endpoint and, for most types, the create endpoint.
	ListPath string
	// ListKey wraps the items in a list response, such as "groups".
	ListKey string
	// ItemKey wraps one object in requests and responses, such as "group".
	ItemKey string
	// ItemPath returns the path of one object.
	ItemPath func(id string) string
	// Query is sent with list requests.
	Query url.Values
	// Cursor sends page[size]=100 and follows cursor pagination. Without it,
	// offset pagination is followed through next_page.
	Cursor bool
	// NoSnapshot reads objects one by one instead of from a list snapshot,
	// for types whose list response lacks fields.
	NoSnapshot bool
}

// ListAll fetches every page of a list endpoint and returns the items
// under key.
func (c *Client) ListAll(ctx context.Context, path string, query url.Values, key string, cursor bool) ([]json.RawMessage, error) {
	base := url.Values{}
	for k, v := range query {
		base[k] = append([]string(nil), v...)
	}
	if cursor {
		base.Set("page[size]", "100")
	}
	var out []json.RawMessage
	nextPath, nextQuery := path, base
	for pages := 0; pages < maxPages; pages++ {
		var page map[string]json.RawMessage
		if err := c.Get(ctx, nextPath, nextQuery, &page); err != nil {
			return nil, err
		}
		if raw, ok := page[key]; ok && string(raw) != "null" {
			var items []json.RawMessage
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, fmt.Errorf("decoding %s: %w", key, err)
			}
			out = append(out, items...)
		}
		var meta struct {
			HasMore     bool   `json:"has_more"`
			AfterCursor string `json:"after_cursor"`
		}
		if raw, ok := page["meta"]; ok {
			_ = json.Unmarshal(raw, &meta)
		}
		if meta.HasMore && meta.AfterCursor != "" {
			nextQuery = url.Values{}
			for k, v := range base {
				nextQuery[k] = v
			}
			nextQuery.Set("page[after]", meta.AfterCursor)
			continue
		}
		var next string
		if raw, ok := page["next_page"]; ok {
			_ = json.Unmarshal(raw, &next)
		}
		if next == "" || meta.HasMore {
			return out, nil
		}
		u, err := url.Parse(next)
		if err != nil {
			return nil, fmt.Errorf("following next_page %q: %w", next, err)
		}
		nextPath, nextQuery = u.Path, u.Query()
	}
	return nil, fmt.Errorf("listing %s: more than %d pages", path, maxPages)
}

type snapshot struct {
	mu     sync.Mutex
	loaded bool
	items  []json.RawMessage
	byID   map[string]json.RawMessage
}

// Snapshot returns every object of coll, listing them at most once until
// the next write to coll.Kind. Concurrent callers share one listing.
func (c *Client) Snapshot(ctx context.Context, coll Collection) ([]json.RawMessage, map[string]json.RawMessage, error) {
	v, _ := c.snapshots.LoadOrStore(coll.Kind, &snapshot{})
	s := v.(*snapshot)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return s.items, s.byID, nil
	}
	items, err := c.ListAll(ctx, coll.ListPath, coll.Query, coll.ListKey, coll.Cursor)
	if err != nil {
		return nil, nil, err
	}
	s.items = items
	s.byID = make(map[string]json.RawMessage, len(items))
	for _, raw := range items {
		if id := IDOf(raw); id != "" {
			s.byID[id] = raw
		}
	}
	s.loaded = true
	return s.items, s.byID, nil
}

// Invalidate drops the list snapshot of kind.
func (c *Client) Invalidate(kind string) { c.snapshots.Delete(kind) }

// MarkCreated records that this client created or adopted an object, so
// it is never adopted for another create.
func (c *Client) MarkCreated(kind, id string) { c.created.Store(kind+"/"+id, true) }

// Created reports whether this client created or adopted an object.
func (c *Client) Created(kind, id string) bool {
	_, ok := c.created.Load(kind + "/" + id)
	return ok
}

// IDOf returns the "id" of a JSON object, as a string.
func IDOf(raw json.RawMessage) string {
	var o struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(raw, &o) != nil || len(o.ID) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(o.ID, &s) == nil {
		return s
	}
	var n json.Number
	if json.Unmarshal(o.ID, &n) == nil {
		return n.String()
	}
	return strings.Trim(string(o.ID), `"`)
}

// Find returns the object with id. It comes from the type's list snapshot;
// when the snapshot lacks it or can't be listed, a direct read decides, so
// a 404 is always confirmed by Zendesk.
func Find[T any](ctx context.Context, c *Client, coll Collection, id string) (*T, error) {
	if !coll.NoSnapshot {
		if _, byID, err := c.Snapshot(ctx, coll); err == nil {
			if raw, ok := byID[id]; ok {
				var v T
				if err := json.Unmarshal(raw, &v); err != nil {
					return nil, fmt.Errorf("decoding %s %s: %w", coll.ItemKey, id, err)
				}
				return &v, nil
			}
		}
	}
	return Read[T](ctx, c, coll, id)
}

// Read reads one object directly.
func Read[T any](ctx context.Context, c *Client, coll Collection, id string) (*T, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Get(ctx, coll.ItemPath(id), nil, &wrapper); err != nil {
		return nil, err
	}
	return unwrap[T](wrapper, coll.ItemKey)
}

// List returns every object of coll, in Zendesk's order.
func List[T any](ctx context.Context, c *Client, coll Collection) ([]T, error) {
	items, _, err := c.Snapshot(ctx, coll)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(items))
	for _, raw := range items {
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("decoding %s: %w", coll.ListKey, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// Create posts body, wrapped in coll.ItemKey, to coll.ListPath.
func Create[T any](ctx context.Context, c *Client, coll Collection, body any) (*T, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Write(ctx, coll.Kind, http.MethodPost, coll.ListPath, map[string]any{coll.ItemKey: body}, &wrapper); err != nil {
		return nil, err
	}
	return unwrap[T](wrapper, coll.ItemKey)
}

// Update puts body, wrapped in coll.ItemKey, to the object's path. The
// result is nil when Zendesk returns no body.
func Update[T any](ctx context.Context, c *Client, coll Collection, id string, body any) (*T, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Write(ctx, coll.Kind, http.MethodPut, coll.ItemPath(id), map[string]any{coll.ItemKey: body}, &wrapper); err != nil {
		return nil, err
	}
	if len(wrapper) == 0 {
		return nil, nil
	}
	return unwrap[T](wrapper, coll.ItemKey)
}

// Delete deletes the object. A 404 counts as success.
func Delete(ctx context.Context, c *Client, coll Collection, id string) error {
	err := c.Write(ctx, coll.Kind, http.MethodDelete, coll.ItemPath(id), nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

func unwrap[T any](wrapper map[string]json.RawMessage, key string) (*T, error) {
	raw, ok := wrapper[key]
	if !ok || string(raw) == "null" {
		return nil, fmt.Errorf("the Zendesk response has no %q object", key)
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("decoding %s: %w", key, err)
	}
	return &v, nil
}

// ID formats an integer ID.
func ID(n int64) string { return strconv.FormatInt(n, 10) }

// ParseID parses an integer ID.
func ParseID(s string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not a numeric Zendesk ID", s)
	}
	return n, nil
}
