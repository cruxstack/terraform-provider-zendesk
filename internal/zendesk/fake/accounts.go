// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package fake

// AccountQuirks switches on accounts behaviours the provider must cope with.
type AccountQuirks struct{}

// accountsState holds accounts data that doesn't fit a Store.
type accountsState struct{}

func (s *Server) registerAccounts() {}
