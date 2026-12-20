// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"encoding/json"
	"fmt"
	"net/url"
)

// Brands are the account's customer-facing identities.
var Brands = Collection{
	Kind:     "brands",
	ListPath: "/api/v2/brands",
	ListKey:  "brands",
	ItemKey:  "brand",
	ItemPath: func(id string) string { return "/api/v2/brands/" + url.PathEscape(id) },
	Cursor:   true,
}

// Brand is a brand. Logos aren't read.
type Brand struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Subdomain   string  `json:"subdomain"`
	HostMapping *string `json:"host_mapping"`
	// HostMappingHidden reports that the response left host_mapping out,
	// as Zendesk does for credentials that aren't an admin's.
	HostMappingHidden bool    `json:"-"`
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

// UnmarshalJSON records whether host_mapping was present.
func (b *Brand) UnmarshalJSON(raw []byte) error {
	type plain Brand
	var p struct {
		plain
		HostMapping json.RawMessage `json:"host_mapping"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	*b = Brand(p.plain)
	b.HostMappingHidden = len(p.HostMapping) == 0
	if !b.HostMappingHidden && string(p.HostMapping) != "null" {
		var s string
		if err := json.Unmarshal(p.HostMapping, &s); err != nil {
			return fmt.Errorf("decoding host_mapping: %w", err)
		}
		b.HostMapping = &s
	}
	return nil
}
