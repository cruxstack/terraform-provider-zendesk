// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import "net/url"

// OrganizationFields are custom organization fields. The list endpoint
// supports cursor pagination.
var OrganizationFields = Collection{
	Kind:     "organization_fields",
	ListPath: "/api/v2/organization_fields",
	ListKey:  "organization_fields",
	ItemKey:  "organization_field",
	ItemPath: func(id string) string { return "/api/v2/organization_fields/" + url.PathEscape(id) },
	Cursor:   true,
}

// OrganizationField is a custom organization field.
type OrganizationField = UserField
