// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

var (
	subdomainRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	numericRE   = regexp.MustCompile(`^[0-9]+$`)
)

const (
	defaultTimeout = 10 * time.Minute
	// adoptWindow is how far before the create attempt an object's
	// created_at may be, to allow for clock skew, when adopting the object
	// an ambiguous create may have made.
	adoptWindow = 2 * time.Minute
)

// clientFrom extracts the configured client from provider data.
func clientFrom(data any, diags *diag.Diagnostics) *zendesk.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*zendesk.Client)
	if !ok {
		diags.AddError("Unexpected provider data", fmt.Sprintf("Expected *zendesk.Client, got %T. This is a provider bug.", data))
		return nil
	}
	return c
}

// requireClient reports a missing client, which happens when the provider
// configuration couldn't be resolved.
func requireClient(c *zendesk.Client, diags *diag.Diagnostics) bool {
	if c == nil {
		diags.AddError("Provider not configured", "The zendesk provider has no credentials. Check the provider "+
			"configuration and the errors reported for it.")
		return false
	}
	return true
}

// withTimeout bounds ctx by a timeouts value, or def when it isn't set.
func withTimeout(ctx context.Context, get func(context.Context, time.Duration) (time.Duration, diag.Diagnostics), def time.Duration, diags *diag.Diagnostics) (context.Context, context.CancelFunc) {
	d, ds := get(ctx, def)
	diags.Append(ds...)
	if d <= 0 {
		d = def
	}
	return context.WithTimeout(ctx, d)
}

// known reports whether v has a value Terraform knows.
func known(v attr.Value) bool { return !v.IsNull() && !v.IsUnknown() }

// putString sets body[key] when v is known. An empty string is sent, so
// configuring "" clears the value.
func putString(body map[string]any, key string, v types.String) {
	if known(v) {
		body[key] = v.ValueString()
	}
}

// putBool sets body[key] when v is known. false is sent.
func putBool(body map[string]any, key string, v types.Bool) {
	if known(v) {
		body[key] = v.ValueBool()
	}
}

// putInt64 sets body[key] when v is known.
func putInt64(body map[string]any, key string, v types.Int64) {
	if known(v) {
		body[key] = v.ValueInt64()
	}
}

// putID sets body[key] to the numeric ID in v when v is known; "" sends null.
func putID(body map[string]any, key string, v types.String, diags *diag.Diagnostics) {
	if !known(v) {
		return
	}
	if v.ValueString() == "" {
		body[key] = nil
		return
	}
	n, err := zendesk.ParseID(v.ValueString())
	if err != nil {
		diags.AddError("Invalid ID for "+key, err.Error())
		return
	}
	body[key] = n
}

func stringOrNull(p *string) types.String {
	if p == nil {
		return types.StringNull()
	}
	return types.StringValue(*p)
}

func idOrNull(p *int64) types.String {
	if p == nil || *p == 0 {
		return types.StringNull()
	}
	return types.StringValue(zendesk.ID(*p))
}

func int64OrNull(p *int64) types.Int64 {
	if p == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*p)
}

func boolOrNull(p *bool) types.Bool {
	if p == nil {
		return types.BoolNull()
	}
	return types.BoolValue(*p)
}

func removedWarning(diags *diag.Diagnostics, what string) {
	diags.AddWarning(what+" no longer exists",
		"Zendesk returns 404 for it, so it was removed from the Terraform state. The next apply creates it again if "+
			"it's still in the configuration.")
}

func importHint(resourceType, id string) string {
	return fmt.Sprintf("To manage the existing object, import it:\n\nimport {\n  to = %s.<name>\n  id = %q\n}", resourceType, id)
}

// resolveImportID turns an import ID into an object ID. A numeric ID is
// returned as is; anything else is matched against nameOf, exactly first
// and then without case, and must match one object.
func resolveImportID[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, raw, what string, nameOf, idOf func(T) string) (string, error) {
	raw = strings.TrimSpace(raw)
	if numericRE.MatchString(raw) {
		return raw, nil
	}
	items, err := zendesk.List[T](ctx, c, coll)
	if err != nil {
		return "", err
	}
	if id, ok, err := matchOne(items, raw, what, nameOf, idOf, true); ok || err != nil {
		return id, err
	}
	if id, ok, err := matchOne(items, raw, what, nameOf, idOf, false); ok || err != nil {
		return id, err
	}
	return "", fmt.Errorf("no %s has the ID or name %q", what, raw)
}

func matchOne[T any](items []T, name, what string, nameOf, idOf func(T) string, exact bool) (string, bool, error) {
	var ids []string
	for _, it := range items {
		n := nameOf(it)
		if (exact && n == name) || (!exact && strings.EqualFold(n, name)) {
			ids = append(ids, idOf(it))
		}
	}
	switch len(ids) {
	case 0:
		return "", false, nil
	case 1:
		return ids[0], true, nil
	}
	sort.Strings(ids)
	return "", false, fmt.Errorf("%d objects of type %s are named %q (IDs %s); import by ID instead", len(ids), what, name, strings.Join(ids, ", "))
}

// createObject creates an object. When the outcome of the request is
// unknown (a server or network error after the request was sent), it looks
// for the object the attempt may have made: one match created since the
// attempt began is adopted and updated to body, several fail with their
// IDs, and none means the create is sent again, once.
func createObject[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, body map[string]any, match func(T) bool, createdAt, idOf func(T) string) (*T, error) {
	started := time.Now().Add(-adoptWindow)
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		obj, err := zendesk.Create[T](ctx, c, coll, body)
		if err == nil {
			return obj, nil
		}
		lastErr = err
		if !zendesk.IsAmbiguous(err) || match == nil {
			return nil, err
		}
		c.Invalidate(coll.Kind)
		items, lerr := zendesk.List[T](ctx, c, coll)
		if lerr != nil {
			return nil, errors.Join(err, fmt.Errorf("looking for the object the failed create may have made: %w", lerr))
		}
		var ids []string
		for _, it := range items {
			if !match(it) {
				continue
			}
			if t, terr := time.Parse(time.RFC3339, createdAt(it)); terr == nil && t.Before(started) {
				continue
			}
			ids = append(ids, idOf(it))
		}
		switch {
		case len(ids) == 1:
			updated, uerr := zendesk.Update[T](ctx, c, coll, ids[0], body)
			if uerr != nil {
				return nil, uerr
			}
			if updated == nil {
				return zendesk.Read[T](ctx, c, coll, ids[0])
			}
			return updated, nil
		case len(ids) > 1:
			sort.Strings(ids)
			return nil, errors.Join(err, fmt.Errorf("the create may have succeeded, and %d matching objects were created "+
				"since (IDs %s). Delete the extra ones, then import the one to keep", len(ids), strings.Join(ids, ", ")))
		}
	}
	return nil, lastErr
}
