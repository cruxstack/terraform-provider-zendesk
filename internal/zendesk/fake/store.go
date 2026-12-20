// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Object is a JSON object as Zendesk returns it. Numbers decoded from
// requests are json.Number.
type Object = map[string]any

// Store holds the objects of one type in creation order.
type Store struct {
	byID  map[string]Object
	order []string
}

// Store returns the store of kind, creating it.
func (s *Server) Store(kind string) *Store {
	st, ok := s.stores[kind]
	if !ok {
		st = &Store{byID: map[string]Object{}}
		s.stores[kind] = st
	}
	return st
}

// Put inserts or replaces an object, keeping its place.
func (st *Store) Put(id string, o Object) {
	if _, ok := st.byID[id]; !ok {
		st.order = append(st.order, id)
	}
	st.byID[id] = o
}

// Get returns the stored object itself.
func (st *Store) Get(id string) (Object, bool) {
	o, ok := st.byID[id]
	return o, ok
}

// Delete removes an object and reports whether it existed.
func (st *Store) Delete(id string) bool {
	if _, ok := st.byID[id]; !ok {
		return false
	}
	delete(st.byID, id)
	for i, v := range st.order {
		if v == id {
			st.order = append(st.order[:i], st.order[i+1:]...)
			break
		}
	}
	return true
}

// All returns the stored objects in creation order.
func (st *Store) All() []Object {
	out := make([]Object, 0, len(st.order))
	for _, id := range st.order {
		out = append(out, st.byID[id])
	}
	return out
}

// Len counts the objects.
func (st *Store) Len() int { return len(st.order) }

// Object returns a copy of a stored object, for test assertions.
func (s *Server) Object(kind, id string) (Object, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.Store(kind).Get(id)
	if !ok {
		return nil, false
	}
	return Clone(o), true
}

// Objects returns copies of every object of kind.
func (s *Server) Objects(kind string) []Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.Store(kind).All()
	out := make([]Object, len(all))
	for i, o := range all {
		out[i] = Clone(o)
	}
	return out
}

// Mutate changes a stored object out of band, as an admin in the UI would.
// It reports whether the object exists.
func (s *Server) Mutate(kind, id string, fn func(Object)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, ok := s.Store(kind).Get(id)
	if !ok {
		return false
	}
	fn(o)
	o["updated_at"] = s.stamp()
	return true
}

// Remove deletes a stored object out of band.
func (s *Server) Remove(kind, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Store(kind).Delete(id)
}

// Seed adds an object out of band, with an ID and timestamps when it has
// none, and returns its ID.
func (s *Server) Seed(kind string, o Object) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := o["id"]; !ok {
		o["id"] = s.NewID()
	}
	now := s.stamp()
	if _, ok := o["created_at"]; !ok {
		o["created_at"] = now
	}
	if _, ok := o["updated_at"]; !ok {
		o["updated_at"] = now
	}
	id := IDString(o["id"])
	s.Store(kind).Put(id, o)
	return id
}

// NewID returns a new integer ID. Call it from handlers or with the lock held.
func (s *Server) NewID() int64 {
	s.nextID++
	return s.nextID
}

// Stamp returns the fake's current time as Zendesk formats it. Call it from
// handlers.
func (s *Server) Stamp() string { return s.stamp() }

func (s *Server) stamp() string { return s.Now().UTC().Format(time.RFC3339) }

// Clone deep-copies an object.
func Clone(o Object) Object {
	b, _ := json.Marshal(o)
	var out Object
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	_ = dec.Decode(&out)
	return out
}

// DecodeItem reads the request body and returns the object under key. On
// failure it writes a 400 and returns false.
func DecodeItem(w http.ResponseWriter, r *http.Request, key string) (Object, bool) {
	body, ok := DecodeBody(w, r)
	if !ok {
		return nil, false
	}
	item, ok := body[key].(map[string]any)
	if !ok {
		WriteError(w, http.StatusBadRequest, "ParameterMissing", "Parameter "+key+" is required")
		return nil, false
	}
	return item, true
}

// DecodeBody reads the request body as a JSON object. On failure it writes a
// 400 and returns false.
func DecodeBody(w http.ResponseWriter, r *http.Request) (Object, bool) {
	var body Object
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "InvalidJSON", "The request body is not valid JSON: "+err.Error())
		return nil, false
	}
	return body, true
}

// WriteJSON writes v with status.
func WriteJSON(w http.ResponseWriter, status int, v any) { writeJSON(w, status, v) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError writes Zendesk's common error shape.
func WriteError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]any{"error": code, "description": description})
}

// WriteNotFound writes Zendesk's 404.
func WriteNotFound(w http.ResponseWriter) {
	WriteError(w, http.StatusNotFound, "RecordNotFound", "Not found")
}

// WriteInvalid writes a 422 RecordInvalid with a description per field.
func WriteInvalid(w http.ResponseWriter, details map[string]string) {
	d := map[string]any{}
	for field, msg := range details {
		d[field] = []map[string]any{{"description": msg, "error": "InvalidValue"}}
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"error": "RecordInvalid", "description": "Record validation errors", "details": d,
	})
}

// WriteItem writes {key: o} with status.
func WriteItem(w http.ResponseWriter, status int, key string, o Object) {
	writeJSON(w, status, map[string]any{key: o})
}

// WriteList writes a list with the pagination the request asks for: cursor
// pagination when it sends page[size] or page[after], offset pagination
// otherwise.
func (s *Server) WriteList(w http.ResponseWriter, r *http.Request, key string, items []Object) {
	q := r.URL.Query()
	if q.Has("page[size]") || q.Has("page[after]") {
		s.WriteCursorList(w, r, key, items)
		return
	}
	s.WriteOffsetList(w, r, key, items)
}

// WriteCursorList writes one page of a cursor-paginated list.
func (s *Server) WriteCursorList(w http.ResponseWriter, r *http.Request, key string, items []Object) {
	q := r.URL.Query()
	size := s.pageSize(q.Get("page[size]"))
	start := 0
	if a := q.Get("page[after]"); a != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(a, "c"))
		if err != nil || n < 0 {
			WriteError(w, http.StatusBadRequest, "InvalidPaginationParameter", "page[after] is not a valid cursor")
			return
		}
		start = n
	}
	if start > len(items) {
		start = len(items)
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	page := items[start:end]
	hasMore := end < len(items)
	meta := map[string]any{"has_more": hasMore, "after_cursor": nil, "before_cursor": nil}
	links := map[string]any{"next": nil, "prev": nil}
	if len(page) > 0 {
		meta["before_cursor"] = "c" + strconv.Itoa(start)
		meta["after_cursor"] = "c" + strconv.Itoa(end)
	}
	if hasMore {
		nq := cloneQuery(q)
		nq.Set("page[after]", "c"+strconv.Itoa(end))
		links["next"] = s.URL + r.URL.Path + "?" + nq.Encode()
	}
	writeJSON(w, http.StatusOK, map[string]any{key: nonNil(page), "meta": meta, "links": links})
}

// WriteOffsetList writes one page of an offset-paginated list.
func (s *Server) WriteOffsetList(w http.ResponseWriter, r *http.Request, key string, items []Object) {
	q := r.URL.Query()
	size := s.pageSize(q.Get("per_page"))
	page := 1
	if p := q.Get("page"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 {
			WriteError(w, http.StatusBadRequest, "InvalidPaginationParameter", "page must be a positive number")
			return
		}
		page = n
	}
	start := (page - 1) * size
	if start > len(items) {
		start = len(items)
	}
	end := start + size
	if end > len(items) {
		end = len(items)
	}
	var next, prev any
	if end < len(items) {
		nq := cloneQuery(q)
		nq.Set("page", strconv.Itoa(page+1))
		nq.Set("per_page", strconv.Itoa(size))
		next = s.URL + r.URL.Path + "?" + nq.Encode()
	}
	if page > 1 {
		pq := cloneQuery(q)
		pq.Set("page", strconv.Itoa(page-1))
		pq.Set("per_page", strconv.Itoa(size))
		prev = s.URL + r.URL.Path + "?" + pq.Encode()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		key: nonNil(items[start:end]), "next_page": next, "previous_page": prev, "count": len(items),
	})
}

func (s *Server) pageSize(v string) int {
	size := 100
	if n, err := strconv.Atoi(v); err == nil && n > 0 && n < size {
		size = n
	}
	if s.MaxPageSize > 0 && size > s.MaxPageSize {
		size = s.MaxPageSize
	}
	return size
}

func nonNil(items []Object) []Object {
	if items == nil {
		return []Object{}
	}
	return items
}

func cloneQuery(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// IDString formats an ID from a stored or decoded value.
func IDString(v any) string {
	switch t := v.(type) {
	case int64:
		return strconv.FormatInt(t, 10)
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	case string:
		return t
	}
	return ""
}

// Int returns v as an integer, accepting json.Number, numbers and numeric
// strings.
func Int(v any) (int64, bool) {
	switch t := v.(type) {
	case int64:
		return t, true
	case int:
		return int64(t), true
	case float64:
		return int64(t), true
	case json.Number:
		n, err := t.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(t, 10, 64)
		return n, err == nil
	}
	return 0, false
}

// Str returns v as a string, or "".
func Str(v any) string {
	s, _ := v.(string)
	return s
}

// Bool returns v as a bool, or def when v isn't a bool.
func Bool(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// Merge copies the keys of in onto o, replacing arrays and objects whole,
// as Zendesk does on update.
func Merge(o, in Object, skip ...string) {
	skipped := map[string]bool{}
	for _, k := range skip {
		skipped[k] = true
	}
	for k, v := range in {
		if skipped[k] {
			continue
		}
		o[k] = v
	}
}

// SortBy sorts objects by an integer key, then by ID.
func SortBy(items []Object, key string) {
	sort.SliceStable(items, func(i, j int) bool {
		a, _ := Int(items[i][key])
		b, _ := Int(items[j][key])
		if a != b {
			return a < b
		}
		x, _ := Int(items[i]["id"])
		y, _ := Int(items[j]["id"])
		return x < y
	})
}
