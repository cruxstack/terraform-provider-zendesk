// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package zendesk

// Brands are the account's customer-facing identities.
var Brands = Collection{
	Kind:     "brands",
	ListPath: "/api/v2/brands",
	ListKey:  "brands",
	ItemKey:  "brand",
	ItemPath: func(id string) string { return "/api/v2/brands/" + id },
	Cursor:   true,
}

// Brand is a brand. Logos aren't read.
type Brand struct {
	ID                int64   `json:"id"`
	Name              string  `json:"name"`
	Subdomain         string  `json:"subdomain"`
	HostMapping       *string `json:"host_mapping"`
	BrandURL          string  `json:"brand_url"`
	Active            bool    `json:"active"`
	Default           bool    `json:"default"`
	HasHelpCenter     bool    `json:"has_help_center"`
	HelpCenterState   string  `json:"help_center_state"`
	SignatureTemplate string  `json:"signature_template"`
	TicketFormIDs     []int64 `json:"ticket_form_ids"`
	IsDeleted         bool    `json:"is_deleted"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         string  `json:"updated_at"`
}
