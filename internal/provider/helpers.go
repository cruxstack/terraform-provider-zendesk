// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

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
// returned as is, unless no object has it and one object has it as its
// name; anything else is matched against nameOf, exactly first and then
// without case, and must match one object.
func resolveImportID[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, raw, what string, nameOf, idOf func(T) string) (string, error) {
	raw = strings.TrimSpace(raw)
	if numericRE.MatchString(raw) {
		if _, err := zendesk.Find[T](ctx, c, coll, raw); !zendesk.IsNotFound(err) {
			return raw, nil
		}
		id, ok, err := findByName(ctx, c, coll, raw, what, nameOf, idOf)
		if err != nil || ok {
			return id, err
		}
		return raw, nil
	}
	id, ok, err := findByName(ctx, c, coll, raw, what, nameOf, idOf)
	if err != nil || ok {
		return id, err
	}
	return "", fmt.Errorf("no %s has the ID or name %q", what, raw)
}

// findByName returns the ID of the one object named name, matched exactly
// and then without case. ok is false when none is.
func findByName[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, name, what string, nameOf, idOf func(T) string) (string, bool, error) {
	items, err := zendesk.List[T](ctx, c, coll)
	if err != nil {
		return "", false, err
	}
	if id, ok, err := matchOne(items, name, what, nameOf, idOf, true); ok || err != nil {
		return id, ok, err
	}
	return matchOne(items, name, what, nameOf, idOf, false)
}

// lookupByName is findByName for data sources: a name with no match is an
// error, and a numeric name is still a name.
func lookupByName[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, name, what string, nameOf, idOf func(T) string) (string, error) {
	id, ok, err := findByName(ctx, c, coll, name, what, nameOf, idOf)
	if err == nil && !ok {
		err = fmt.Errorf("no %s is named %q", what, name)
	}
	return id, err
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
// attempt began, and not created by another resource in this run, is
// adopted and updated to body, several fail with their IDs, and none means
// the create is sent again, once.
func createObject[T any](ctx context.Context, c *zendesk.Client, coll zendesk.Collection, body map[string]any, match func(T) bool, createdAt, idOf func(T) string) (*T, error) {
	started := time.Now().Add(-adoptWindow)
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		obj, err := zendesk.Create[T](ctx, c, coll, body)
		if err == nil {
			c.MarkCreated(coll.Kind, idOf(*obj))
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
			if !match(it) || c.Created(coll.Kind, idOf(it)) {
				continue
			}
			if t, terr := time.Parse(time.RFC3339, createdAt(it)); terr == nil && t.Before(started) {
				continue
			}
			ids = append(ids, idOf(it))
		}
		switch {
		case len(ids) == 1:
			c.MarkCreated(coll.Kind, ids[0])
			updated, uerr := zendesk.Update[T](ctx, c, coll, ids[0], body)
			if uerr == nil && updated == nil {
				updated, uerr = zendesk.Read[T](ctx, c, coll, ids[0])
			}
			if uerr != nil {
				return nil, fmt.Errorf("the create may have made object %s, but updating it failed; import it to "+
					"manage it: %w", ids[0], uerr)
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
