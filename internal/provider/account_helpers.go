// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

// acctAddAPIError adds an API error. When Zendesk answered 403 or 404 and
// hint is set, the hint comes first: those statuses usually mean a plan or
// permission gate rather than a missing object.
func acctAddAPIError(diags *diag.Diagnostics, summary string, err error, hint string) {
	k := zendesk.KindOf(err)
	if hint != "" && (k == zendesk.KindForbidden || k == zendesk.KindNotFound) {
		diags.AddError(summary, hint+"\n\n"+explain(err))
		return
	}
	addAPIError(diags, summary, err)
}

// acctRawOr returns raw when set, else plain. Zendesk sends the dynamic
// content placeholder in raw fields, which is what a configuration holds.
func acctRawOr(raw, plain string) string {
	if raw != "" {
		return raw
	}
	return plain
}

// acctStringOrEmpty maps a missing string to "".
func acctStringOrEmpty(p *string) types.String {
	if p == nil {
		return types.StringValue("")
	}
	return types.StringValue(*p)
}

// acctSpaceList splits a space-separated value, such as IP ranges, into a
// list. A missing or blank value is an empty list.
func acctSpaceList(p *string) types.List {
	vals := []attr.Value{}
	if p != nil {
		for _, s := range strings.Fields(*p) {
			vals = append(vals, types.StringValue(s))
		}
	}
	return types.ListValueMust(types.StringType, vals)
}

// acctIDList turns integer IDs into a list of string IDs.
func acctIDList(ids []int64) types.List {
	vals := make([]attr.Value, 0, len(ids))
	for _, id := range ids {
		vals = append(vals, types.StringValue(zendesk.ID(id)))
	}
	return types.ListValueMust(types.StringType, vals)
}
