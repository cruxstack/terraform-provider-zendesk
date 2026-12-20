// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// Webhooks send HTTP requests to an external endpoint. Their IDs are
// strings (ULIDs).
var Webhooks = Collection{
	Kind:     "webhooks",
	ListPath: "/api/v2/webhooks",
	ListKey:  "webhooks",
	ItemKey:  "webhook",
	ItemPath: func(id string) string { return "/api/v2/webhooks/" + url.PathEscape(id) },
	Cursor:   true,
}

// Webhook is a webhook. Credentials and the signing secret are never
// decoded.
type Webhook struct {
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	Description    string                 `json:"description"`
	Endpoint       string                 `json:"endpoint"`
	HTTPMethod     string                 `json:"http_method"`
	RequestFormat  string                 `json:"request_format"`
	Status         string                 `json:"status"`
	Subscriptions  []string               `json:"subscriptions"`
	CustomHeaders  map[string]string      `json:"custom_headers"`
	Authentication *WebhookAuthentication `json:"authentication"`
	CreatedAt      string                 `json:"created_at"`
	UpdatedAt      string                 `json:"updated_at"`
}

// WebhookAuthentication is the non-secret part of a webhook's
// authentication.
type WebhookAuthentication struct {
	Type        string `json:"type"`
	AddPosition string `json:"add_position"`
}
