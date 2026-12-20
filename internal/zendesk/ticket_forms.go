// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
)

// TicketForms are ticket forms. The list endpoint documents no pagination
// section, so next_page is followed when present.
var TicketForms = Collection{
	Kind:     "ticket_forms",
	ListPath: "/api/v2/ticket_forms",
	ListKey:  "ticket_forms",
	ItemKey:  "ticket_form",
	ItemPath: func(id string) string { return "/api/v2/ticket_forms/" + url.PathEscape(id) },
}

// TicketForm is a ticket form.
type TicketForm struct {
	ID                 int64                 `json:"id"`
	Name               string                `json:"name"`
	RawName            *string               `json:"raw_name"`
	DisplayName        *string               `json:"display_name"`
	RawDisplayName     *string               `json:"raw_display_name"`
	Active             bool                  `json:"active"`
	Default            bool                  `json:"default"`
	EndUserVisible     bool                  `json:"end_user_visible"`
	InAllBrands        bool                  `json:"in_all_brands"`
	Position           int64                 `json:"position"`
	FormType           string                `json:"form_type"`
	RestrictedBrandIDs []int64               `json:"restricted_brand_ids"`
	TicketFieldIDs     []int64               `json:"ticket_field_ids"`
	AgentConditions    []TicketFormCondition `json:"agent_conditions"`
	EndUserConditions  []TicketFormCondition `json:"end_user_conditions"`
	CreatedAt          string                `json:"created_at"`
	UpdatedAt          string                `json:"updated_at"`
}

// TicketFormCondition shows child fields when the parent field has a value.
// Value is a string for drop-down parents and a boolean for checkboxes.
type TicketFormCondition struct {
	ParentFieldID int64                  `json:"parent_field_id"`
	Value         json.RawMessage        `json:"value"`
	ChildFields   []TicketFormChildField `json:"child_fields"`
}

// TicketFormChildField is a field a condition shows.
type TicketFormChildField struct {
	ID                 int64                         `json:"id"`
	IsRequired         bool                          `json:"is_required"`
	RequiredOnStatuses *TicketFormRequiredOnStatuses `json:"required_on_statuses"`
}

// TicketFormRequiredOnStatuses says on which statuses an agent condition's
// child field is required.
type TicketFormRequiredOnStatuses struct {
	Type     string   `json:"type"`
	Statuses []string `json:"statuses"`
}

// ListTicketFormsInOrder returns every ticket form sorted by position, ties
// kept in Zendesk's order.
func ListTicketFormsInOrder(ctx context.Context, c *Client) ([]TicketForm, error) {
	forms, err := List[TicketForm](ctx, c, TicketForms)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(forms, func(i, j int) bool { return forms[i].Position < forms[j].Position })
	return forms, nil
}

// ReorderTicketForms sets the order of ticket forms.
func ReorderTicketForms(ctx context.Context, c *Client, ids []int64) error {
	return c.Write(ctx, TicketForms.Kind, http.MethodPut, "/api/v2/ticket_forms/reorder",
		map[string]any{"ticket_form_ids": ids}, nil)
}
