// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"net/url"
)

// TicketFields are system and custom ticket fields. The list endpoint
// supports cursor pagination.
var TicketFields = Collection{
	Kind:     "ticket_fields",
	ListPath: "/api/v2/ticket_fields",
	ListKey:  "ticket_fields",
	ItemKey:  "ticket_field",
	ItemPath: func(id string) string { return "/api/v2/ticket_fields/" + url.PathEscape(id) },
	Cursor:   true,
}

// TicketField is a system or custom ticket field.
type TicketField struct {
	ID                     int64               `json:"id"`
	Type                   string              `json:"type"`
	Key                    *string             `json:"key"`
	Title                  string              `json:"title"`
	RawTitle               *string             `json:"raw_title"`
	Description            *string             `json:"description"`
	RawDescription         *string             `json:"raw_description"`
	TitleInPortal          *string             `json:"title_in_portal"`
	RawTitleInPortal       *string             `json:"raw_title_in_portal"`
	AgentDescription       *string             `json:"agent_description"`
	Active                 bool                `json:"active"`
	Required               bool                `json:"required"`
	RequiredInPortal       bool                `json:"required_in_portal"`
	VisibleInPortal        bool                `json:"visible_in_portal"`
	EditableInPortal       bool                `json:"editable_in_portal"`
	CollapsedForAgents     bool                `json:"collapsed_for_agents"`
	RegexpForValidation    *string             `json:"regexp_for_validation"`
	Tag                    *string             `json:"tag"`
	Removable              *bool               `json:"removable"`
	Position               int64               `json:"position"`
	RelationshipTargetType *string             `json:"relationship_target_type"`
	RelationshipFilter     json.RawMessage     `json:"relationship_filter"`
	CustomFieldOptions     []CustomFieldOption `json:"custom_field_options"`
	CreatedAt              string              `json:"created_at"`
	UpdatedAt              string              `json:"updated_at"`
}

// CustomFieldOption is one option of a drop-down or multi-select field.
// Default and AllowSolving exist on ticket field options only.
type CustomFieldOption struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	RawName      *string `json:"raw_name"`
	Value        string  `json:"value"`
	Default      *bool   `json:"default"`
	AllowSolving *bool   `json:"allow_solving"`
}

// TicketFieldCustomTypes are the types of custom ticket fields. Every other
// type is a system field.
var TicketFieldCustomTypes = []string{
	"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
	"partialcreditcard", "multiselect", "tagger", "lookup", "multi_lookup",
}

// IsRemovable reports whether the field can be deleted. Zendesk's
// removable flag decides; when a response lacks it, custom field types are
// removable and system types aren't.
func (f TicketField) IsRemovable() bool {
	if f.Removable != nil {
		return *f.Removable
	}
	for _, t := range TicketFieldCustomTypes {
		if f.Type == t {
			return true
		}
	}
	return false
}
