// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"regexp"
	"strings"
)

// FieldQuirks switches on fields behaviours the provider must cope with.
type FieldQuirks struct {
	// KeepTagCase keeps the case of option values and checkbox tags. By
	// default they are lowercased, like every Zendesk tag.
	KeepTagCase bool
	// TitleInPortalIndependent stops title_in_portal following title when it
	// was never set on its own.
	TitleInPortalIndependent bool
	// EmptyFilterKept makes a relationship_filter of {} leave the filter as
	// it is; only null clears it.
	EmptyFilterKept bool
	// KeepTaggerType reports user fields created as "tagger" with that type
	// instead of "dropdown".
	KeepTaggerType bool
	// SortFormConditions returns form conditions sorted by parent field and
	// value, and their child fields by ID.
	SortFormConditions bool
	// AllBrandsListsBrands fills restricted_brand_ids with every brand when
	// in_all_brands is true, instead of leaving it empty.
	AllBrandsListsBrands bool
	// InjectAllSystemFields adds every system ticket field to forms, not only
	// subject and description.
	InjectAllSystemFields bool
	// AppendSystemFields adds missing system fields at the end of a form's
	// ticket_field_ids instead of the start.
	AppendSystemFields bool
}

// fieldsState holds fields data that doesn't fit a Store.
type fieldsState struct {
	// portalTitleSet marks ticket fields whose title_in_portal was set on
	// its own, so it no longer follows title.
	portalTitleSet map[string]bool
}

func (s *Server) registerFields() {
	s.fields.portalTitleSet = map[string]bool{}
	s.fieldSeedTicketFields()
	s.fieldSeedDefaultForm()

	s.Handle("GET /api/v2/ticket_fields", s.fieldListTicketFields)
	s.Handle("POST /api/v2/ticket_fields", s.fieldCreateTicketField)
	s.Handle("GET /api/v2/ticket_fields/{id}", s.fieldGetTicketField)
	s.Handle("PUT /api/v2/ticket_fields/{id}", s.fieldUpdateTicketField)
	s.Handle("DELETE /api/v2/ticket_fields/{id}", s.fieldDeleteTicketField)

	s.fieldRegisterProfile(fieldUserKind)
	s.fieldRegisterProfile(fieldOrganizationKind)

	s.Handle("GET /api/v2/ticket_forms", s.fieldListForms)
	s.Handle("POST /api/v2/ticket_forms", s.fieldCreateForm)
	s.Handle("PUT /api/v2/ticket_forms/reorder", s.fieldReorderForms)
	s.Handle("GET /api/v2/ticket_forms/{id}", s.fieldGetForm)
	s.Handle("PUT /api/v2/ticket_forms/{id}", s.fieldUpdateForm)
	s.Handle("DELETE /api/v2/ticket_forms/{id}", s.fieldDeleteForm)
}

var fieldDCRE = regexp.MustCompile(`\{\{dc\.([A-Za-z0-9_]+)\}\}`)

// fieldSetRaw sets key and raw_key: raw_key keeps a dynamic content
// placeholder as sent, key holds the rendered text.
func fieldSetRaw(o Object, key string, v any) {
	if v == nil {
		o[key], o["raw_"+key] = nil, nil
		return
	}
	str := Str(v)
	o["raw_"+key] = str
	o[key] = fieldDCRE.ReplaceAllString(str, "dc:$1")
}

// fieldTag normalizes a tag as Zendesk does.
func (s *Server) fieldTag(v string) string {
	v = strings.TrimSpace(v)
	if s.Quirks.Fields.KeepTagCase {
		return v
	}
	return strings.ToLower(v)
}

// fieldObjects returns the objects of an array, stored or decoded.
func fieldObjects(v any) ([]Object, bool) {
	switch t := v.(type) {
	case []Object:
		return t, true
	case []any:
		out := make([]Object, 0, len(t))
		for _, el := range t {
			o, ok := el.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, o)
		}
		return out, true
	case nil:
		return nil, true
	}
	return nil, false
}

func fieldAnyList(objs []Object) []any {
	out := make([]any, len(objs))
	for i, o := range objs {
		out[i] = o
	}
	return out
}

func fieldContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// fieldApplyOptions replaces the options of o with in, as Zendesk does: an
// option sent with the ID of an existing option is updated in place, any
// other option is new, and options left out are deleted along with their
// values. ticket adds default and allow_solving. It returns an error, or "".
func (s *Server) fieldApplyOptions(o Object, in any, ticket bool) string {
	list, ok := fieldObjects(in)
	if !ok {
		return "Custom field options: must be an array of options"
	}
	if len(list) == 0 {
		return "Custom field options: at least one option is required"
	}
	existing := map[string]Object{}
	cur, _ := fieldObjects(o["custom_field_options"])
	for _, opt := range cur {
		existing[IDString(opt["id"])] = opt
	}
	seen := map[string]bool{}
	out := make([]Object, 0, len(list))
	for _, item := range list {
		name := strings.TrimSpace(Str(item["name"]))
		value := s.fieldTag(Str(item["value"]))
		if name == "" || value == "" {
			return "Custom field options: name and value can't be blank"
		}
		if seen[value] {
			return fmt.Sprintf("Custom field options: the value %q is used more than once", value)
		}
		seen[value] = true
		opt, ok := existing[IDString(item["id"])]
		if ok {
			opt = Clone(opt)
		} else {
			opt = Object{"id": s.NewID()}
			if ticket {
				opt["default"], opt["allow_solving"] = false, false
			}
		}
		fieldSetRaw(opt, "name", name)
		opt["value"] = value
		if ticket {
			for _, k := range []string{"default", "allow_solving"} {
				if b, ok := item[k].(bool); ok {
					opt[k] = b
				}
			}
		}
		out = append(out, opt)
	}
	o["custom_field_options"] = fieldAnyList(out)
	return ""
}

// fieldApplyFilter sets relationship_filter. It returns an error, or "".
func (s *Server) fieldApplyFilter(o Object, v any) string {
	if v == nil {
		o["relationship_filter"] = nil
		return ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "Relationship filter: must be an object"
	}
	if len(m) == 0 {
		if !s.Quirks.Fields.EmptyFilterKept {
			o["relationship_filter"] = nil
		}
		return ""
	}
	o["relationship_filter"] = m
	return ""
}
