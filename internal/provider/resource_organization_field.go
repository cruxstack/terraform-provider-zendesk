// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var fieldOrganizationKind = fieldProfileKind{
	suffix: "_organization_field",
	noun:   "organization field",
	owners: "organizations",
	coll:   zendesk.OrganizationFields,
	fieldTypes: []string{
		"text", "textarea", "checkbox", "date", "integer", "decimal", "regexp",
		"dropdown", "lookup", "multiselect",
	},
	optionTypes: []string{"dropdown", "multiselect"},
}

// NewOrganizationFieldResource returns the zendesk_organization_field
// resource.
func NewOrganizationFieldResource() resource.Resource {
	return &fieldProfileResource{kind: fieldOrganizationKind}
}
