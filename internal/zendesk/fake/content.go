// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import "net/http"

// ContentQuirks switches on schedule, dynamic content and field order
// behaviours the provider must cope with.
type ContentQuirks struct {
	// ScheduleTimeZoneAliases accepts IANA time zone identifiers, such as
	// "America/New_York", and stores Zendesk's name for them instead. By
	// default only Zendesk's names are accepted.
	ScheduleTimeZoneAliases bool
	// ScheduleMergesIntervals joins adjacent intervals of a workweek update
	// into one. By default they are kept as sent.
	ScheduleMergesIntervals bool
	// ScheduleLimit is the plan's schedule limit; creating more returns 403.
	// Zero means no limit.
	ScheduleLimit int
	// HolidayOverlapRejected refuses a holiday that overlaps another
	// holiday of the schedule.
	HolidayOverlapRejected bool
	// NoDynamicContent is a plan without dynamic content: its endpoints
	// return 403.
	NoDynamicContent bool
	// DynamicContentScope makes dynamic content need the
	// dynamic_content:read and dynamic_content:write scopes, which read and
	// write don't include.
	DynamicContentScope bool
	// DynamicContentCreateIgnoresActive makes item creation ignore the
	// variants' active flag: every variant starts active.
	DynamicContentCreateIgnoresActive bool
	// DynamicContentPlaceholderFollowsName derives the placeholder from the
	// new name on rename. By default it keeps the one made on creation.
	DynamicContentPlaceholderFollowsName bool
	// ProfileReorderPartial makes the user and organization field reorder
	// endpoints move only the listed fields; the others keep their
	// positions.
	ProfileReorderPartial bool
}

// contentState holds schedule, dynamic content and field order data that
// doesn't fit a Store.
type contentState struct {
	// timeZones maps accepted time zone names to the name Zendesk stores:
	// Zendesk's own names map to themselves, IANA identifiers to Zendesk's
	// name for them.
	timeZones map[string]string
}

func (s *Server) registerContent() {
	s.content.timeZones = contentTimeZones()
	s.contentRegisterSchedules()
	s.contentRegisterDynamicContent()
	s.contentRegisterFieldOrder()
}

// contentRequireAdmin writes a 403 unless the request acts as an admin.
func (s *Server) contentRequireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.acctIsAdmin(r) {
		acctForbidden(w)
		return false
	}
	return true
}
