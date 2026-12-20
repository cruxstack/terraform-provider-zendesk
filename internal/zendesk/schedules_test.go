// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package zendesk_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func contentClient(t *testing.T) (*fake.Server, *zendesk.Client) {
	t.Helper()
	srv := fake.New()
	t.Cleanup(srv.Close)
	c, err := zendesk.New(zendesk.Config{Subdomain: fake.Subdomain, AccessToken: fake.AdminToken},
		zendesk.WithBaseURL(srv.URL),
		zendesk.WithBackoff(zendesk.Backoff{Base: time.Millisecond, ServerMax: 10 * time.Millisecond, RateLimitMax: 10 * time.Millisecond}),
		zendesk.WithLimiter(zendesk.NewLimiter(1_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	return srv, c
}

func TestSchedulesAndHolidays(t *testing.T) {
	srv, c := contentClient(t)
	ctx := context.Background()
	s, err := zendesk.Create[zendesk.Schedule](ctx, c, zendesk.Schedules, map[string]any{"name": "Hours", "time_zone": "London"})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Intervals) != 5 || s.Intervals[0] != (zendesk.ScheduleInterval{StartTime: 1980, EndTime: 2460}) {
		t.Errorf("a new schedule's intervals: %v", s.Intervals)
	}
	id := zendesk.ID(s.ID)
	got, err := zendesk.UpdateScheduleIntervals(ctx, c, id, []zendesk.ScheduleInterval{{StartTime: 3420, EndTime: 3900}})
	if err != nil || len(got) != 1 || got[0].StartTime != 3420 {
		t.Fatalf("intervals: %v, %v", got, err)
	}
	if _, err := zendesk.UpdateScheduleIntervals(ctx, c, id, []zendesk.ScheduleInterval{{StartTime: 2400, EndTime: 2940}}); zendesk.KindOf(err) != zendesk.KindInvalid {
		t.Errorf("an interval across midnight: %v", err)
	}
	// The write dropped the snapshot.
	if s, err := zendesk.Find[zendesk.Schedule](ctx, c, zendesk.Schedules, id); err != nil || len(s.Intervals) != 1 {
		t.Errorf("schedule after the update: %v, %v", s, err)
	}

	srv.MaxPageSize = 1
	y := time.Now().Year() + 1
	var first *zendesk.Holiday
	for i := 3; i >= 1; i-- {
		d := fmt.Sprintf("%d-0%d-01", y, i)
		h, err := zendesk.CreateHoliday(ctx, c, id, map[string]any{"name": fmt.Sprintf("H%d", i), "start_date": d, "end_date": d})
		if err != nil {
			t.Fatal(err)
		}
		first = h
	}
	srv.ResetCalls()
	hs, err := zendesk.ListHolidays(ctx, c, id)
	if err != nil || len(hs) != 3 || hs[0].Name != "H1" {
		t.Fatalf("holidays: %v, %v", hs, err)
	}
	if n := srv.CallCount("GET /api/v2/business_hours/schedules/{id}/holidays"); n != 3 {
		t.Errorf("%d list calls, want one per page", n)
	}
	upd, err := zendesk.UpdateHoliday(ctx, c, id, zendesk.ID(first.ID), map[string]any{"end_date": fmt.Sprintf("%d-01-02", y)})
	if err != nil || upd.EndDate != fmt.Sprintf("%d-01-02", y) {
		t.Errorf("holiday update: %v, %v", upd, err)
	}
	if err := zendesk.DeleteHoliday(ctx, c, id, zendesk.ID(first.ID)); err != nil {
		t.Fatal(err)
	}
	if err := zendesk.DeleteHoliday(ctx, c, id, zendesk.ID(first.ID)); err != nil {
		t.Errorf("deleting a deleted holiday: %v", err)
	}
	if err := zendesk.Delete(ctx, c, zendesk.Schedules, id); err != nil {
		t.Fatal(err)
	}
	if _, err := zendesk.ListHolidays(ctx, c, id); !zendesk.IsNotFound(err) {
		t.Errorf("holidays of a deleted schedule: %v", err)
	}
}
