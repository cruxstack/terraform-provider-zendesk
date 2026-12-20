// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// Schedules are business hours schedules. The list endpoint documents no
// pagination, so next_page is followed when present.
var Schedules = Collection{
	Kind:     "schedules",
	ListPath: "/api/v2/business_hours/schedules",
	ListKey:  "schedules",
	ItemKey:  "schedule",
	ItemPath: func(id string) string { return "/api/v2/business_hours/schedules/" + url.PathEscape(id) },
}

// scheduleHolidaysKind serializes holiday writes; holidays have no snapshot.
const scheduleHolidaysKind = "schedule_holidays"

// Schedule is a business hours schedule. Holidays are read separately.
type Schedule struct {
	ID        int64              `json:"id"`
	Name      string             `json:"name"`
	TimeZone  string             `json:"time_zone"`
	Intervals []ScheduleInterval `json:"intervals"`
	CreatedAt string             `json:"created_at"`
	UpdatedAt string             `json:"updated_at"`
}

// ScheduleInterval is a period of business hours in minutes since Sunday
// at midnight. It never spans calendar days.
type ScheduleInterval struct {
	StartTime int64 `json:"start_time"`
	EndTime   int64 `json:"end_time"`
}

// Holiday is a schedule holiday. Dates are ISO 8601 dates.
type Holiday struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
}

func holidaysPath(scheduleID string) string {
	return Schedules.ItemPath(scheduleID) + "/holidays"
}

// UpdateScheduleIntervals replaces a schedule's weekly intervals and
// returns them as Zendesk stored them.
func UpdateScheduleIntervals(ctx context.Context, c *Client, scheduleID string, intervals []ScheduleInterval) ([]ScheduleInterval, error) {
	if intervals == nil {
		intervals = []ScheduleInterval{}
	}
	var out struct {
		Workweek *struct {
			Intervals []ScheduleInterval `json:"intervals"`
		} `json:"workweek"`
	}
	body := map[string]any{"workweek": map[string]any{"intervals": intervals}}
	if err := c.Write(ctx, Schedules.Kind, http.MethodPut, Schedules.ItemPath(scheduleID)+"/workweek", body, &out); err != nil {
		return nil, err
	}
	if out.Workweek == nil {
		s, err := Read[Schedule](ctx, c, Schedules, scheduleID)
		if err != nil {
			return nil, err
		}
		return s.Intervals, nil
	}
	return out.Workweek.Intervals, nil
}

// ListHolidays returns every holiday of a schedule, in Zendesk's order.
func ListHolidays(ctx context.Context, c *Client, scheduleID string) ([]Holiday, error) {
	raw, err := c.ListAll(ctx, holidaysPath(scheduleID), nil, "holidays", false)
	if err != nil {
		return nil, err
	}
	out := make([]Holiday, 0, len(raw))
	for _, r := range raw {
		var h Holiday
		if err := json.Unmarshal(r, &h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// CreateHoliday adds a holiday to a schedule.
func CreateHoliday(ctx context.Context, c *Client, scheduleID string, body map[string]any) (*Holiday, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Write(ctx, scheduleHolidaysKind, http.MethodPost, holidaysPath(scheduleID), map[string]any{"holiday": body}, &wrapper); err != nil {
		return nil, err
	}
	return unwrap[Holiday](wrapper, "holiday")
}

// UpdateHoliday changes a holiday.
func UpdateHoliday(ctx context.Context, c *Client, scheduleID, holidayID string, body map[string]any) (*Holiday, error) {
	var wrapper map[string]json.RawMessage
	if err := c.Write(ctx, scheduleHolidaysKind, http.MethodPut, holidaysPath(scheduleID)+"/"+url.PathEscape(holidayID), map[string]any{"holiday": body}, &wrapper); err != nil {
		return nil, err
	}
	if len(wrapper) == 0 {
		return nil, nil
	}
	return unwrap[Holiday](wrapper, "holiday")
}

// DeleteHoliday deletes a holiday. A 404 counts as success.
func DeleteHoliday(ctx context.Context, c *Client, scheduleID, holidayID string) error {
	err := c.Write(ctx, scheduleHolidaysKind, http.MethodDelete, holidaysPath(scheduleID)+"/"+url.PathEscape(holidayID), nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}
