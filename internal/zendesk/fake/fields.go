// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package fake

// FieldQuirks switches on fields behaviours the provider must cope with.
type FieldQuirks struct{}

// fieldsState holds fields data that doesn't fit a Store.
type fieldsState struct{}

func (s *Server) registerFields() {}
