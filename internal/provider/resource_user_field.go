// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var fieldUserKind = fieldProfileKind{
	suffix: "_user_field",
	noun:   "user field",
	owners: "users",
	coll:   zendesk.UserFields,
	fieldTypes: []string{
		"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
		"dropdown", "tagger", "lookup", "multiselect",
	},
	optionTypes: []string{"dropdown", "tagger", "multiselect"},
}

// NewUserFieldResource returns the zendesk_user_field resource.
func NewUserFieldResource() resource.Resource { return &fieldProfileResource{kind: fieldUserKind} }
