// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

const (
	contentMinutesPerDay  = 1440
	contentMinutesPerWeek = 7 * contentMinutesPerDay
)

// contentTimeZones returns some of Zendesk's time zone names, and the IANA
// identifiers the ScheduleTimeZoneAliases quirk accepts for them.
func contentTimeZones() map[string]string {
	names := map[string]string{
		"Pacific Time (US & Canada)":  "America/Los_Angeles",
		"Mountain Time (US & Canada)": "America/Denver",
		"Central Time (US & Canada)":  "America/Chicago",
		"Eastern Time (US & Canada)":  "America/New_York",
		"Hawaii":                      "Pacific/Honolulu",
		"London":                      "Europe/London",
		"Dublin":                      "Europe/Dublin",
		"Berlin":                      "Europe/Berlin",
		"Paris":                       "Europe/Paris",
		"Madrid":                      "Europe/Madrid",
		"Brasilia":                    "America/Sao_Paulo",
		"Tokyo":                       "Asia/Tokyo",
		"Singapore":                   "Asia/Singapore",
		"Sydney":                      "Australia/Sydney",
		"UTC":                         "Etc/UTC",
	}
	out := map[string]string{}
	for name, iana := range names {
		out[name] = name
		out["iana:"+iana] = name
	}
	return out
}

// contentTimeZone returns the name Zendesk stores for v, or false.
func (s *Server) contentTimeZone(v string) (string, bool) {
	if name, ok := s.content.timeZones[v]; ok && !strings.HasPrefix(v, "iana:") {
		return name, true
	}
	if s.Quirks.Content.ScheduleTimeZoneAliases {
		if name, ok := s.content.timeZones["iana:"+v]; ok {
			return name, true
		}
	}
	return "", false
}

func (s *Server) contentRegisterSchedules() {
	s.Handle("GET /api/v2/business_hours/schedules", s.contentListSchedules)
	s.Handle("POST /api/v2/business_hours/schedules", s.contentCreateSchedule)
	s.Handle("GET /api/v2/business_hours/schedules/{id}", s.contentGetSchedule)
	s.Handle("PUT /api/v2/business_hours/schedules/{id}", s.contentUpdateSchedule)
	s.Handle("DELETE /api/v2/business_hours/schedules/{id}", s.contentDeleteSchedule)
	s.Handle("PUT /api/v2/business_hours/schedules/{id}/workweek", s.contentUpdateWorkweek)
	s.Handle("GET /api/v2/business_hours/schedules/{id}/holidays", s.contentListHolidays)
	s.Handle("POST /api/v2/business_hours/schedules/{id}/holidays", s.contentCreateHoliday)
	s.Handle("PUT /api/v2/business_hours/schedules/{id}/holidays/{holiday}", s.contentUpdateHoliday)
	s.Handle("DELETE /api/v2/business_hours/schedules/{id}/holidays/{holiday}", s.contentDeleteHoliday)
}

// contentDefaultIntervals are a new schedule's hours: Monday to Friday,
// 9:00 to 17:00, as Zendesk's create example shows.
func contentDefaultIntervals() []any {
	out := []any{}
	for day := int64(1); day <= 5; day++ {
		base := day * contentMinutesPerDay
		out = append(out, Object{"start_time": base + 540, "end_time": base + 1020})
	}
	return out
}

func (s *Server) contentListSchedules(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	s.WriteList(w, r, "schedules", s.Store("schedules").All())
}

// contentScheduleFields validates and applies name and time_zone.
func (s *Server) contentScheduleFields(o, in Object, create bool) map[string]string {
	errs := map[string]string{}
	if v, ok := in["name"]; ok || create {
		name := strings.TrimSpace(Str(v))
		if name == "" {
			errs["name"] = "Name: cannot be blank"
		} else {
			o["name"] = name
		}
	}
	if v, ok := in["time_zone"]; ok || create {
		tz, valid := s.contentTimeZone(Str(v))
		if !valid {
			errs["time_zone"] = fmt.Sprintf("Time zone: %q is not included in the list", Str(v))
		} else {
			o["time_zone"] = tz
		}
	}
	return errs
}

func (s *Server) contentCreateSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	in, ok := DecodeItem(w, r, "schedule")
	if !ok {
		return
	}
	if lim := s.Quirks.Content.ScheduleLimit; lim > 0 && s.Store("schedules").Len() >= lim {
		WriteError(w, http.StatusForbidden, "Forbidden", "Your plan doesn't allow more schedules.")
		return
	}
	now := s.stamp()
	o := Object{"id": s.NewID(), "intervals": contentDefaultIntervals(), "created_at": now, "updated_at": now}
	if errs := s.contentScheduleFields(o, in, true); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	s.Store("schedules").Put(IDString(o["id"]), o)
	WriteItem(w, http.StatusCreated, "schedule", o)
}

func (s *Server) contentGetSchedule(w http.ResponseWriter, r *http.Request) {
	o, ok := s.Store("schedules").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	WriteItem(w, http.StatusOK, "schedule", o)
}

// contentUpdateSchedule changes name and time_zone; intervals are read-only
// here.
func (s *Server) contentUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	o, ok := s.Store("schedules").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "schedule")
	if !ok {
		return
	}
	c := Clone(o)
	if errs := s.contentScheduleFields(c, in, false); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	c["updated_at"] = s.stamp()
	s.Store("schedules").Put(IDString(c["id"]), c)
	WriteItem(w, http.StatusOK, "schedule", c)
}

func (s *Server) contentDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if !s.Store("schedules").Delete(id) {
		WriteNotFound(w)
		return
	}
	hs := s.Store("schedule_holidays")
	for _, h := range hs.All() {
		if IDString(h["schedule_id"]) == id {
			hs.Delete(IDString(h["id"]))
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// contentIntervals validates a workweek's intervals and returns them sorted
// by start time.
func contentIntervals(v any) ([]Object, string) {
	list, ok := v.([]any)
	if !ok {
		return nil, "Intervals: must be an array"
	}
	out := make([]Object, 0, len(list))
	for _, el := range list {
		m, ok := el.(map[string]any)
		if !ok {
			return nil, "Intervals: each interval must be an object"
		}
		start, ok1 := Int(m["start_time"])
		end, ok2 := Int(m["end_time"])
		switch {
		case !ok1 || !ok2:
			return nil, "Intervals: start_time and end_time are required"
		case start < 0 || end > contentMinutesPerWeek || start >= end:
			return nil, fmt.Sprintf("Intervals: %d to %d is not a valid interval", start, end)
		case start/contentMinutesPerDay != (end-1)/contentMinutesPerDay:
			return nil, fmt.Sprintf("Intervals: %d to %d spans calendar days", start, end)
		}
		out = append(out, Object{"start_time": start, "end_time": end})
	}
	SortBy(out, "start_time")
	for i := 1; i < len(out); i++ {
		prevEnd, _ := Int(out[i-1]["end_time"])
		start, _ := Int(out[i]["start_time"])
		if start < prevEnd {
			return nil, "Intervals: intervals can't overlap"
		}
	}
	return out, ""
}

// contentMergeIntervals joins adjacent sorted intervals within a day.
func contentMergeIntervals(in []Object) []Object {
	var out []Object
	for _, iv := range in {
		if n := len(out); n > 0 {
			prevEnd, _ := Int(out[n-1]["end_time"])
			start, _ := Int(iv["start_time"])
			if prevEnd == start && start%contentMinutesPerDay != 0 {
				out[n-1]["end_time"] = iv["end_time"]
				continue
			}
		}
		out = append(out, Clone(iv))
	}
	return out
}

func (s *Server) contentUpdateWorkweek(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	o, ok := s.Store("schedules").Get(r.PathValue("id"))
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "workweek")
	if !ok {
		return
	}
	ivs, msg := contentIntervals(in["intervals"])
	if msg != "" {
		WriteInvalid(w, map[string]string{"intervals": msg})
		return
	}
	if s.Quirks.Content.ScheduleMergesIntervals {
		ivs = contentMergeIntervals(ivs)
	}
	list := make([]any, len(ivs))
	for i, iv := range ivs {
		list[i] = iv
	}
	o["intervals"] = list
	o["updated_at"] = s.stamp()
	WriteJSON(w, http.StatusOK, map[string]any{"workweek": map[string]any{"intervals": list}})
}

// contentHolidayView is a holiday as Zendesk returns it.
func contentHolidayView(h Object) Object {
	v := Clone(h)
	delete(v, "schedule_id")
	return v
}

func (s *Server) contentScheduleHolidays(scheduleID string) []Object {
	var out []Object
	for _, h := range s.Store("schedule_holidays").All() {
		if IDString(h["schedule_id"]) == scheduleID {
			out = append(out, h)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return Str(out[i]["start_date"]) < Str(out[j]["start_date"]) })
	return out
}

func (s *Server) contentListHolidays(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, ok := s.Store("schedules").Get(id); !ok {
		WriteNotFound(w)
		return
	}
	var items []Object
	for _, h := range s.contentScheduleHolidays(id) {
		items = append(items, contentHolidayView(h))
	}
	s.WriteList(w, r, "holidays", items)
}

// contentHolidayFields validates and applies a holiday body.
func (s *Server) contentHolidayFields(h, in Object, scheduleID string, create bool) map[string]string {
	errs := map[string]string{}
	if v, ok := in["name"]; ok || create {
		if strings.TrimSpace(Str(v)) == "" {
			errs["name"] = "Name: cannot be blank"
		} else {
			h["name"] = strings.TrimSpace(Str(v))
		}
	}
	for _, k := range []string{"start_date", "end_date"} {
		if v, ok := in[k]; ok || create {
			if _, err := time.Parse(time.DateOnly, Str(v)); err != nil {
				errs[k] = fmt.Sprintf("%s: %q is not an ISO 8601 date", k, Str(v))
			} else {
				h[k] = Str(v)
			}
		}
	}
	if len(errs) > 0 {
		return errs
	}
	start, _ := time.Parse(time.DateOnly, Str(h["start_date"]))
	end, _ := time.Parse(time.DateOnly, Str(h["end_date"]))
	now := s.Now().UTC()
	switch {
	case end.Before(start):
		errs["end_date"] = "End date: must be on or after the start date"
	case start.Before(now.AddDate(-2, 0, -1)):
		errs["start_date"] = "Start date: can't be more than two years in the past"
	case end.After(now.AddDate(2, 0, 1)):
		errs["end_date"] = "End date: can't be more than two years in the future"
	}
	if len(errs) == 0 && s.Quirks.Content.HolidayOverlapRejected {
		for _, o := range s.contentScheduleHolidays(scheduleID) {
			if IDString(o["id"]) == IDString(h["id"]) {
				continue
			}
			if Str(o["start_date"]) <= Str(h["end_date"]) && Str(h["start_date"]) <= Str(o["end_date"]) {
				errs["base"] = fmt.Sprintf("Holiday overlaps the holiday %q", Str(o["name"]))
				break
			}
		}
	}
	return errs
}

func (s *Server) contentCreateHoliday(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	if _, ok := s.Store("schedules").Get(id); !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "holiday")
	if !ok {
		return
	}
	h := Object{"id": s.NewID(), "schedule_id": id}
	if errs := s.contentHolidayFields(h, in, id, true); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	s.Store("schedule_holidays").Put(IDString(h["id"]), h)
	WriteItem(w, http.StatusCreated, "holiday", contentHolidayView(h))
}

// contentFindHoliday returns a holiday of the schedule in the path.
func (s *Server) contentFindHoliday(r *http.Request) (Object, bool) {
	h, ok := s.Store("schedule_holidays").Get(r.PathValue("holiday"))
	if !ok || IDString(h["schedule_id"]) != r.PathValue("id") {
		return nil, false
	}
	return h, true
}

func (s *Server) contentUpdateHoliday(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	h, ok := s.contentFindHoliday(r)
	if !ok {
		WriteNotFound(w)
		return
	}
	in, ok := DecodeItem(w, r, "holiday")
	if !ok {
		return
	}
	c := Clone(h)
	if errs := s.contentHolidayFields(c, in, r.PathValue("id"), false); len(errs) > 0 {
		WriteInvalid(w, errs)
		return
	}
	s.Store("schedule_holidays").Put(IDString(c["id"]), c)
	WriteItem(w, http.StatusOK, "holiday", contentHolidayView(c))
}

func (s *Server) contentDeleteHoliday(w http.ResponseWriter, r *http.Request) {
	if !s.contentRequireAdmin(w, r) {
		return
	}
	h, ok := s.contentFindHoliday(r)
	if !ok {
		WriteNotFound(w)
		return
	}
	s.Store("schedule_holidays").Delete(IDString(h["id"]))
	w.WriteHeader(http.StatusNoContent)
}
