// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"net/http"
	"sort"
)

// FieldReorder describes a field type's reorder endpoint.
type FieldReorder struct {
	Fields Collection
	// Path is the reorder endpoint.
	Path string
	// IDsKey wraps the ID list in the request body.
	IDsKey string
}

// Reorder endpoints of ticket, user and organization fields.
var (
	TicketFieldReorder       = FieldReorder{Fields: TicketFields, Path: "/api/v2/ticket_fields/reorder", IDsKey: "ticket_field_ids"}
	UserFieldReorder         = FieldReorder{Fields: UserFields, Path: "/api/v2/user_fields/reorder", IDsKey: "user_field_ids"}
	OrganizationFieldReorder = FieldReorder{Fields: OrganizationFields, Path: "/api/v2/organization_fields/reorder", IDsKey: "organization_field_ids"}
)

// FieldPosition is a field's ID and position.
type FieldPosition struct {
	ID       int64 `json:"id"`
	Position int64 `json:"position"`
}

// ListFieldPositions returns every field of the type sorted by position,
// then ID.
func ListFieldPositions(ctx context.Context, c *Client, r FieldReorder) ([]FieldPosition, error) {
	fields, err := List[FieldPosition](ctx, c, r.Fields)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(fields, func(i, j int) bool {
		if fields[i].Position != fields[j].Position {
			return fields[i].Position < fields[j].Position
		}
		return fields[i].ID < fields[j].ID
	})
	return fields, nil
}

// ReorderFields gives the listed fields the first positions, in order.
func ReorderFields(ctx context.Context, c *Client, r FieldReorder, ids []int64) error {
	if ids == nil {
		ids = []int64{}
	}
	return c.Write(ctx, r.Fields.Kind, http.MethodPut, r.Path, map[string]any{r.IDsKey: ids}, nil)
}
