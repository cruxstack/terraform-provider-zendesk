// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

// addAPIError appends one diagnostic for a failed API call. summary names
// what failed, such as `Creating group "Tier 1" failed`.
func addAPIError(diags *diag.Diagnostics, summary string, err error) {
	diags.AddError(summary, explain(err))
}

// explain turns an API error into an actionable detail.
func explain(err error) string {
	var e *zendesk.Error
	if !errors.As(err, &e) {
		return err.Error()
	}
	var b strings.Builder
	switch {
	case e.DeadlineTooShort > 0:
		fmt.Fprintf(&b, "Zendesk asked to wait %s before retrying, longer than the time left in the operation. Run "+
			"apply again later, or raise the resource's timeouts.", e.DeadlineTooShort.Round(time.Second))
	case e.Kind == zendesk.KindUnauthorized:
		b.WriteString("Zendesk rejected the credentials. An access_token is used as is and never refreshed: start the " +
			"run with a fresh token, or use client_id and client_secret, which the provider renews.")
	case e.Kind == zendesk.KindTokenExchange:
		b.WriteString("Minting a token with the client credentials grant failed, so no API call was made. Check " +
			"client_id and client_secret, that the OAuth client is confidential, and that its allowed scopes include " +
			"read and write.")
	case e.Kind == zendesk.KindForbidden:
		b.WriteString("The credential isn't allowed to do this. Most configuration needs an admin (or an agent whose " +
			"custom role allows it), OAuth tokens need the write scope for changes, and some features need a higher " +
			"Zendesk plan.")
	case e.Kind == zendesk.KindRateLimited:
		b.WriteString("Zendesk kept rate-limiting requests until the operation's timeout. Run apply again later, raise " +
			"the resource's timeouts, or check which other clients use the account's limit.")
	case e.Ambiguous && e.Kind == zendesk.KindTimeout:
		b.WriteString("The operation timed out or was cancelled before Zendesk answered, so the change may have " +
			"been saved. Run plan again: if the object exists, import it.")
	case e.Ambiguous:
		b.WriteString("Zendesk failed without saying whether the change was saved. Run plan again: if the object " +
			"exists, import it.")
	case e.Kind == zendesk.KindTimeout:
		b.WriteString("The operation timed out. Raise the resource's timeouts and run apply again.")
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	// err may add context to e, such as the objects an ambiguous create
	// left behind.
	b.WriteString(err.Error())
	return b.String()
}
