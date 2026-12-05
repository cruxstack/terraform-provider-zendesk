// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package fake

// ViewQuirks switches on view and SLA policy behaviours the provider must
// cope with.
type ViewQuirks struct{}

// viewsState holds view and SLA policy data that doesn't fit a Store.
type viewsState struct{}

func (s *Server) registerViews() {}
