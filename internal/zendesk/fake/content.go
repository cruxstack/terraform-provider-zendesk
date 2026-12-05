// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package fake

// ContentQuirks switches on schedule, dynamic content and field order
// behaviours the provider must cope with.
type ContentQuirks struct{}

// contentState holds schedule, dynamic content and field order data that
// doesn't fit a Store.
type contentState struct{}

func (s *Server) registerContent() {}
