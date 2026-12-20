// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"bytes"
	"encoding/json"
	"net/url"
)

// SupportAddresses are the email addresses that receive tickets, called
// recipient addresses in the API.
var SupportAddresses = Collection{
	Kind:     "recipient_addresses",
	ListPath: "/api/v2/recipient_addresses",
	ListKey:  "recipient_addresses",
	ItemKey:  "recipient_address",
	ItemPath: func(id string) string { return "/api/v2/recipient_addresses/" + url.PathEscape(id) },
	Cursor:   true,
}

// SupportAddress is a support address.
type SupportAddress struct {
	ID                       int64   `json:"id"`
	Email                    string  `json:"email"`
	Name                     string  `json:"name"`
	BrandID                  *int64  `json:"brand_id"`
	Default                  bool    `json:"default"`
	ForwardingStatus         *string `json:"forwarding_status"`
	SPFStatus                *string `json:"spf_status"`
	DomainVerificationStatus *string `json:"domain_verification_status"`
	DomainVerificationCode   *string `json:"domain_verification_code"`
	// DNSResults is documented as a string; it is kept raw in case Zendesk
	// sends an object.
	DNSResults json.RawMessage `json:"dns_results"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`
}

// DNSResultsText returns dns_results as text: the string Zendesk sent, or
// its JSON when it isn't a string. It is nil when Zendesk sent none.
func (a SupportAddress) DNSResultsText() *string {
	raw := bytes.TrimSpace(a.DNSResults)
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return &s
	}
	var buf bytes.Buffer
	if json.Compact(&buf, raw) != nil {
		return nil
	}
	out := buf.String()
	return &out
}
