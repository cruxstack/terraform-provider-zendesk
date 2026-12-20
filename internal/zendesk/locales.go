// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// Locales are the translation locales available to the account.
var Locales = Collection{
	Kind:     "locales",
	ListPath: "/api/v2/locales",
	ListKey:  "locales",
	ItemKey:  "locale",
	ItemPath: func(id string) string { return "/api/v2/locales/" + url.PathEscape(id) },
}

// Locale is a translation locale.
type Locale struct {
	ID     int64  `json:"id"`
	Locale string `json:"locale"`
	Name   string `json:"name"`
}
