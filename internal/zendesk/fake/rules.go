// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package fake

// RuleQuirks switches on rules behaviours the provider must cope with.
type RuleQuirks struct{}

// rulesState holds rules data that doesn't fit a Store.
type rulesState struct{}

func (s *Server) registerRules() {}
