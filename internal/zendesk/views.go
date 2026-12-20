// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

// Views are ticket views. Writes to views and to their order share this
// Kind, so they are serialized.
var Views = Collection{
	Kind:     "views",
	ListPath: "/api/v2/views",
	ListKey:  "views",
	ItemKey:  "view",
	ItemPath: func(id string) string { return "/api/v2/views/" + url.PathEscape(id) },
	Cursor:   true,
}

var viewDigitsRE = regexp.MustCompile(`^[0-9]+$`)

// View is a ticket view in the shape Zendesk returns: conditions and
// execution. Writes use another shape; see ViewWriteBody.
type View struct {
	ID          int64          `json:"id"`
	Title       string         `json:"title"`
	RawTitle    string         `json:"raw_title"`
	Description string         `json:"description"`
	Active      bool           `json:"active"`
	Position    int64          `json:"position"`
	Default     bool           `json:"default"`
	Conditions  RuleConditions `json:"conditions"`
	Execution   ViewExecution  `json:"execution"`
	// Restriction is nil when every agent can use the view.
	Restriction *ViewRestriction `json:"restriction"`
	CreatedAt   string           `json:"created_at"`
	UpdatedAt   string           `json:"updated_at"`
	// Complete reports whether the response had conditions, execution and
	// restriction, so a response without them can be read again.
	Complete bool `json:"-"`
}

// UnmarshalJSON records whether the detail objects were present.
func (v *View) UnmarshalJSON(b []byte) error {
	type plain View
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(b, &keys); err != nil {
		return err
	}
	*v = View(p)
	v.Complete = viewIsObject(keys["conditions"]) && viewIsObject(keys["execution"])
	if _, ok := keys["restriction"]; !ok {
		v.Complete = false
	}
	return nil
}

func viewIsObject(raw json.RawMessage) bool {
	for _, c := range raw {
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		case '{':
			return true
		}
		return false
	}
	return false
}

// DisplayTitle is the title as configured: raw_title keeps dynamic content
// placeholders that title renders.
func (v View) DisplayTitle() string {
	if v.RawTitle != "" {
		return v.RawTitle
	}
	return v.Title
}

// ViewExecution is how a view displays tickets. Group and sort fields are
// "" when the view isn't grouped or sorted.
type ViewExecution struct {
	Columns    []ViewColumn
	GroupBy    string
	GroupOrder string
	SortBy     string
	SortOrder  string
}

// UnmarshalJSON reads group_by, group_order, sort_by and sort_order, or the
// group and sort objects when they are absent.
func (e *ViewExecution) UnmarshalJSON(b []byte) error {
	var raw struct {
		Columns    []ViewColumn    `json:"columns"`
		GroupBy    json.RawMessage `json:"group_by"`
		GroupOrder json.RawMessage `json:"group_order"`
		SortBy     json.RawMessage `json:"sort_by"`
		SortOrder  json.RawMessage `json:"sort_order"`
		Group      *viewColumnRef  `json:"group"`
		Sort       *viewColumnRef  `json:"sort"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*e = ViewExecution{
		Columns:    raw.Columns,
		GroupBy:    ruleString(raw.GroupBy),
		GroupOrder: ruleString(raw.GroupOrder),
		SortBy:     ruleString(raw.SortBy),
		SortOrder:  ruleString(raw.SortOrder),
	}
	if raw.Group != nil {
		if e.GroupBy == "" {
			e.GroupBy = ruleString(raw.Group.ID)
		}
		if e.GroupOrder == "" {
			e.GroupOrder = raw.Group.Order
		}
	}
	if raw.Sort != nil {
		if e.SortBy == "" {
			e.SortBy = ruleString(raw.Sort.ID)
		}
		if e.SortOrder == "" {
			e.SortOrder = raw.Sort.Order
		}
	}
	return nil
}

type viewColumnRef struct {
	ID    json.RawMessage `json:"id"`
	Order string          `json:"order"`
}

// ViewColumn is a displayed column: a system column name, or a custom
// ticket field ID as a string.
type ViewColumn struct {
	ID    string
	Title string
}

// UnmarshalJSON accepts the ID as a string or a number, and a bare column
// name instead of an object.
func (c *ViewColumn) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*c = ViewColumn{ID: name}
		return nil
	}
	var raw struct {
		ID    json.RawMessage `json:"id"`
		Title string          `json:"title"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*c = ViewColumn{ID: ruleString(raw.ID), Title: raw.Title}
	return nil
}

// ViewRestriction limits a view to groups or one user.
type ViewRestriction struct {
	// Type is "Group" or "User".
	Type string
	IDs  []string
}

// UnmarshalJSON reads ids, or id when ids is absent.
func (r *ViewRestriction) UnmarshalJSON(b []byte) error {
	var raw struct {
		Type string            `json:"type"`
		ID   json.RawMessage   `json:"id"`
		IDs  []json.RawMessage `json:"ids"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*r = ViewRestriction{Type: raw.Type}
	for _, id := range raw.IDs {
		if s := ruleString(id); s != "" {
			r.IDs = append(r.IDs, s)
		}
	}
	if len(r.IDs) == 0 {
		if s := ruleString(raw.ID); s != "" {
			r.IDs = []string{s}
		}
	}
	return nil
}

// ViewWriteBody turns a view in the shape Zendesk returns (conditions,
// execution, restriction with ids) into the shape it accepts: all and any
// at the top level, output instead of execution, and numeric IDs as
// numbers. Other keys are copied.
func ViewWriteBody(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		switch k {
		case "conditions":
			if m, ok := v.(map[string]any); ok {
				for _, list := range []string{"all", "any"} {
					if l, ok := m[list]; ok {
						out[list] = l
					}
				}
			}
		case "execution":
			out["output"] = viewOutputBody(v)
		case "restriction":
			out["restriction"] = viewRestrictionBody(v)
		default:
			out[k] = v
		}
	}
	return out
}

func viewOutputBody(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(m))
	for k, val := range m {
		switch k {
		case "columns":
			if cols, ok := val.([]string); ok {
				items := make([]any, len(cols))
				for i, c := range cols {
					items[i] = viewNumberIfDigits(c)
				}
				val = items
			}
		case "group_by", "sort_by":
			if s, ok := val.(string); ok {
				val = viewNumberIfDigits(s)
			}
		}
		out[k] = val
	}
	return out
}

func viewRestrictionBody(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{"type": m["type"]}
	ids, _ := m["ids"].([]string)
	nums := make([]any, len(ids))
	for i, id := range ids {
		nums[i] = viewNumberIfDigits(id)
	}
	if m["type"] == "Group" {
		out["ids"] = nums
	} else if len(nums) > 0 {
		out["id"] = nums[0]
	}
	return out
}

func viewNumberIfDigits(s string) any {
	if viewDigitsRE.MatchString(s) {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	}
	return s
}

// FindView reads a view from the list snapshot, or directly when the list
// entry lacks its conditions, execution or restriction.
func FindView(ctx context.Context, c *Client, id string) (*View, error) {
	v, err := Find[View](ctx, c, Views, id)
	if err == nil && !v.Complete {
		return Read[View](ctx, c, Views, id)
	}
	return v, err
}

// CompleteView returns v, or reads the view again when v is nil or the
// write response that made it lacks details.
func CompleteView(ctx context.Context, c *Client, id string, v *View) (*View, error) {
	if v != nil && v.Complete {
		return v, nil
	}
	return Read[View](ctx, c, Views, id)
}

// UpdateView updates a view from a body in the read shape and returns the
// view as Zendesk then has it.
func UpdateView(ctx context.Context, c *Client, id string, body map[string]any) (*View, error) {
	v, err := Update[View](ctx, c, Views, id, ViewWriteBody(body))
	if err != nil {
		return nil, err
	}
	return CompleteView(ctx, c, id, v)
}

// MaxViewsPerUpdateMany is the most views one update_many request carries.
const MaxViewsPerUpdateMany = 100

// UpdateManyViews sets the position or active status of up to
// MaxViewsPerUpdateMany views.
func UpdateManyViews(ctx context.Context, c *Client, items []map[string]any) error {
	if len(items) > MaxViewsPerUpdateMany {
		return fmt.Errorf("update_many accepts at most %d views, got %d", MaxViewsPerUpdateMany, len(items))
	}
	return c.Write(ctx, Views.Kind, http.MethodPut, Views.ListPath+"/update_many", map[string]any{"views": items}, nil)
}
