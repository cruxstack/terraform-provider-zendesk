// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"net/url"
)

// UserFields are custom user fields. The list endpoint supports cursor
// pagination.
var UserFields = Collection{
	Kind:     "user_fields",
	ListPath: "/api/v2/user_fields",
	ListKey:  "user_fields",
	ItemKey:  "user_field",
	ItemPath: func(id string) string { return "/api/v2/user_fields/" + url.PathEscape(id) },
	Cursor:   true,
}

// UserField is a custom user field. Organization fields have the same
// shape.
type UserField struct {
	ID                     int64               `json:"id"`
	Key                    string              `json:"key"`
	Type                   string              `json:"type"`
	Title                  string              `json:"title"`
	RawTitle               *string             `json:"raw_title"`
	Description            *string             `json:"description"`
	RawDescription         *string             `json:"raw_description"`
	Active                 bool                `json:"active"`
	System                 bool                `json:"system"`
	Position               int64               `json:"position"`
	RegexpForValidation    *string             `json:"regexp_for_validation"`
	Tag                    *string             `json:"tag"`
	RelationshipTargetType *string             `json:"relationship_target_type"`
	RelationshipFilter     json.RawMessage     `json:"relationship_filter"`
	CustomFieldOptions     []CustomFieldOption `json:"custom_field_options"`
	CreatedAt              string              `json:"created_at"`
	UpdatedAt              string              `json:"updated_at"`
}
