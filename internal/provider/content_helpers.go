// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

const (
	contentMinutesPerDay  = 1440
	contentMinutesPerWeek = 7 * contentMinutesPerDay
)

var (
	contentDays    = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
	contentStartRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	contentEndRE   = regexp.MustCompile(`^(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)$`)
	contentDateRE  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

// contentAPIError adds an API error with a hint put first when the status
// matches one of hints' keys.
func contentAPIError(diags *diag.Diagnostics, summary string, err error, hints map[int]string) {
	if hint := hints[zendesk.StatusOf(err)]; hint != "" {
		diags.AddError(summary, hint+"\n\n"+explain(err))
		return
	}
	addAPIError(diags, summary, err)
}

// contentClock parses "HH:MM" into minutes since midnight.
func contentClock(s string) (int64, bool) {
	if !contentEndRE.MatchString(s) {
		return 0, false
	}
	h, _ := strconv.Atoi(s[:2])
	m, _ := strconv.Atoi(s[3:])
	return int64(h*60 + m), true
}

// contentFormatClock formats minutes since midnight as "HH:MM".
func contentFormatClock(n int64) string {
	return fmt.Sprintf("%02d:%02d", n/60, n%60)
}

// contentInterval is a weekly interval as configured: a day and clock
// times, the end exclusive and at most "24:00".
type contentInterval struct {
	Day, Start, End string
}

// contentDayIndex returns the index of a day name, or -1.
func contentDayIndex(day string) int {
	for i, d := range contentDays {
		if d == day {
			return i
		}
	}
	return -1
}

// toAPI converts an interval to minutes since Sunday at midnight.
func (iv contentInterval) toAPI() (zendesk.ScheduleInterval, error) {
	day := contentDayIndex(iv.Day)
	start, ok1 := contentClock(iv.Start)
	end, ok2 := contentClock(iv.End)
	switch {
	case day < 0:
		return zendesk.ScheduleInterval{}, fmt.Errorf("%q is not a day of the week", iv.Day)
	case !ok1 || !ok2 || start >= contentMinutesPerDay:
		return zendesk.ScheduleInterval{}, fmt.Errorf("%s to %s is not a valid time range", iv.Start, iv.End)
	case end <= start:
		return zendesk.ScheduleInterval{}, fmt.Errorf("the interval on %s ends (%s) before it starts (%s)", iv.Day, iv.End, iv.Start)
	}
	base := int64(day) * contentMinutesPerDay
	return zendesk.ScheduleInterval{StartTime: base + start, EndTime: base + end}, nil
}

// contentIntervalFromAPI converts minutes since Sunday at midnight to a day
// and clock times. Zendesk accepts 0 and 10080 for the midnight that ends
// the week.
func contentIntervalFromAPI(in zendesk.ScheduleInterval) contentInterval {
	start := in.StartTime % contentMinutesPerWeek
	end := in.EndTime
	if end <= start {
		end += contentMinutesPerWeek
	}
	day := start / contentMinutesPerDay
	base := day * contentMinutesPerDay
	return contentInterval{
		Day:   contentDays[day],
		Start: contentFormatClock(start - base),
		End:   contentFormatClock(end - base),
	}
}

// contentCanonicalIntervals sorts intervals and joins those that touch
// within a day, so two lists with the same business hours compare equal.
func contentCanonicalIntervals(in []zendesk.ScheduleInterval) []zendesk.ScheduleInterval {
	ivs := append([]zendesk.ScheduleInterval(nil), in...)
	for i := range ivs {
		ivs[i].StartTime %= contentMinutesPerWeek
		if ivs[i].EndTime <= ivs[i].StartTime {
			ivs[i].EndTime += contentMinutesPerWeek
		}
	}
	sort.Slice(ivs, func(i, j int) bool {
		if ivs[i].StartTime != ivs[j].StartTime {
			return ivs[i].StartTime < ivs[j].StartTime
		}
		return ivs[i].EndTime < ivs[j].EndTime
	})
	var out []zendesk.ScheduleInterval
	for _, iv := range ivs {
		if n := len(out); n > 0 && iv.StartTime <= out[n-1].EndTime &&
			iv.StartTime/contentMinutesPerDay == out[n-1].StartTime/contentMinutesPerDay {
			out[n-1].EndTime = max(out[n-1].EndTime, iv.EndTime)
			continue
		}
		out = append(out, iv)
	}
	return out
}

// contentSameHours reports whether two interval lists describe the same
// business hours.
func contentSameHours(a, b []zendesk.ScheduleInterval) bool {
	ca, cb := contentCanonicalIntervals(a), contentCanonicalIntervals(b)
	if len(ca) != len(cb) {
		return false
	}
	for i := range ca {
		if ca[i] != cb[i] {
			return false
		}
	}
	return true
}

// contentOverlaps returns a message for the first two configured intervals
// that overlap, or "".
func contentOverlaps(ivs []contentInterval) string {
	type span struct {
		iv  contentInterval
		api zendesk.ScheduleInterval
	}
	var spans []span
	for _, iv := range ivs {
		api, err := iv.toAPI()
		if err != nil {
			continue
		}
		spans = append(spans, span{iv, api})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].api.StartTime < spans[j].api.StartTime })
	for i := 1; i < len(spans); i++ {
		if spans[i].api.StartTime < spans[i-1].api.EndTime {
			a, b := spans[i-1].iv, spans[i].iv
			return fmt.Sprintf("%s %s-%s overlaps %s %s-%s", a.Day, a.Start, a.End, b.Day, b.Start, b.End)
		}
	}
	return ""
}

// contentHoliday is a holiday as configured.
type contentHoliday struct {
	Name, StartDate, EndDate string
}

// contentHolidayUpdate changes an existing holiday.
type contentHolidayUpdate struct {
	ID int64
	To contentHoliday
}

// contentHolidayChanges works out the holiday writes that turn current into
// desired: holidays that already match are left alone, a holiday whose name
// matches is updated in place, and the rest are deleted or created. Deletes
// come first, then updates, then creates, so a moved holiday never
// overlaps its old dates. Updates are ordered so none moves onto the dates
// of a holiday that hasn't moved yet; those that can't be (two holidays
// swapping dates) are deleted and created instead.
func contentHolidayChanges(current []zendesk.Holiday, desired []contentHoliday) ([]int64, []contentHolidayUpdate, []contentHoliday) {
	cur := append([]zendesk.Holiday(nil), current...)
	sort.SliceStable(cur, func(i, j int) bool { return cur[i].StartDate < cur[j].StartDate })
	want := append([]contentHoliday(nil), desired...)
	sort.SliceStable(want, func(i, j int) bool { return want[i].StartDate < want[j].StartDate })

	used := make([]bool, len(cur))
	matched := make([]bool, len(want))
	for i, w := range want {
		for j, c := range cur {
			if !used[j] && c.Name == w.Name && c.StartDate == w.StartDate && c.EndDate == w.EndDate {
				used[j], matched[i] = true, true
				break
			}
		}
	}
	var updates []contentHolidayUpdate
	var creates []contentHoliday
	for i, w := range want {
		if matched[i] {
			continue
		}
		found := false
		for j, c := range cur {
			if !used[j] && c.Name == w.Name {
				used[j], found = true, true
				updates = append(updates, contentHolidayUpdate{ID: c.ID, To: w})
				break
			}
		}
		if !found {
			creates = append(creates, w)
		}
	}
	var deletes []int64
	at := map[int64][2]string{}
	for j, c := range cur {
		if used[j] {
			at[c.ID] = [2]string{c.StartDate, c.EndDate}
		} else {
			deletes = append(deletes, c.ID)
		}
	}
	var ordered []contentHolidayUpdate
	pending := updates
	for len(pending) > 0 {
		next := -1
		for i, u := range pending {
			if !contentHolidayBlocked(at, u) {
				next = i
				break
			}
		}
		if next < 0 {
			break
		}
		u := pending[next]
		at[u.ID] = [2]string{u.To.StartDate, u.To.EndDate}
		ordered = append(ordered, u)
		pending = append(pending[:next:next], pending[next+1:]...)
	}
	for _, u := range pending {
		deletes = append(deletes, u.ID)
		creates = append(creates, u.To)
	}
	return deletes, ordered, creates
}

// contentHolidayBlocked reports whether u's new dates overlap another
// holiday where it is now.
func contentHolidayBlocked(at map[int64][2]string, u contentHolidayUpdate) bool {
	for id, d := range at {
		if id != u.ID && u.To.StartDate <= d[1] && d[0] <= u.To.EndDate {
			return true
		}
	}
	return false
}

// contentValidDate reports whether s is a calendar date as YYYY-MM-DD.
func contentValidDate(s string) bool {
	if !contentDateRE.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// contentVariant is a dynamic content variant as configured. Active is nil
// when it's left to Zendesk.
type contentVariant struct {
	LocaleID int64
	Content  string
	Active   *bool
}

// contentVariantStep is one variant write. Steps for a variant created by
// an earlier step name it by locale.
type contentVariantStep struct {
	Op       string // "create", "update" or "delete"
	LocaleID int64
	Body     map[string]any
}

// contentVariantSteps works out the variant writes that turn current into
// desired with defaultLocale as the default: create the missing variants,
// make the new default the default (Zendesk won't unset or deactivate the
// default variant directly), update the others, then delete the variants
// left out, none of which is the default by then.
func contentVariantSteps(current []zendesk.DynamicContentVariant, desired []contentVariant, defaultLocale int64) []contentVariantStep {
	byLocale := make(map[int64]zendesk.DynamicContentVariant, len(current))
	var curDefault int64
	for _, v := range current {
		byLocale[v.LocaleID] = v
		if v.Default {
			curDefault = v.LocaleID
		}
	}
	wanted := make(map[int64]bool, len(desired))
	switchDefault := curDefault != defaultLocale
	var creates, switches, updates, deletes []contentVariantStep
	for _, d := range desired {
		wanted[d.LocaleID] = true
		cur, exists := byLocale[d.LocaleID]
		if !exists {
			body := map[string]any{"locale_id": d.LocaleID, "content": d.Content, "default": false}
			if d.Active != nil {
				body["active"] = *d.Active
			}
			creates = append(creates, contentVariantStep{Op: "create", LocaleID: d.LocaleID, Body: body})
		}
		body := map[string]any{}
		if exists && cur.Content != d.Content {
			body["content"] = d.Content
		}
		if d.LocaleID == defaultLocale && switchDefault {
			body["default"] = true
			if exists && !cur.Active {
				body["active"] = true
			}
			switches = append(switches, contentVariantStep{Op: "update", LocaleID: d.LocaleID, Body: body})
			continue
		}
		if exists && d.Active != nil && *d.Active != cur.Active {
			body["active"] = *d.Active
		}
		if len(body) > 0 {
			updates = append(updates, contentVariantStep{Op: "update", LocaleID: d.LocaleID, Body: body})
		}
	}
	for _, v := range current {
		if !wanted[v.LocaleID] {
			deletes = append(deletes, contentVariantStep{Op: "delete", LocaleID: v.LocaleID})
		}
	}
	steps := append(creates, switches...)
	steps = append(steps, updates...)
	return append(steps, deletes...)
}

// contentNewOrder returns listed first, then the IDs of current that
// aren't listed, in their current order.
func contentNewOrder(current, listed []int64) []int64 {
	in := make(map[int64]bool, len(listed))
	out := append([]int64(nil), listed...)
	for _, id := range listed {
		in[id] = true
	}
	for _, id := range current {
		if !in[id] {
			out = append(out, id)
		}
	}
	return out
}

// contentHasPrefix reports whether ids starts with prefix.
func contentHasPrefix(ids, prefix []int64) bool {
	if len(prefix) > len(ids) {
		return false
	}
	for i := range prefix {
		if ids[i] != prefix[i] {
			return false
		}
	}
	return true
}

// contentJoinIDs formats IDs for messages.
func contentJoinIDs(ids []int64) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = zendesk.ID(id)
	}
	return strings.Join(out, ", ")
}
