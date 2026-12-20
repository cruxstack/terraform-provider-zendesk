// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk"
)

func TestContentIntervalRoundTrip(t *testing.T) {
	for day := 0; day < 7; day++ {
		for start := 0; start < contentMinutesPerDay; start++ {
			for _, end := range []int{start + 1, start + 61, contentMinutesPerDay} {
				if end > contentMinutesPerDay {
					continue
				}
				iv := contentInterval{Day: contentDays[day], Start: contentFormatClock(int64(start)), End: contentFormatClock(int64(end))}
				api, err := iv.toAPI()
				if err != nil {
					t.Fatalf("%v: %v", iv, err)
				}
				if got := contentIntervalFromAPI(api); got != iv {
					t.Fatalf("%v became %v (minutes %v)", iv, got, api)
				}
			}
		}
	}
}

func TestContentIntervalFromAPIEdges(t *testing.T) {
	cases := map[zendesk.ScheduleInterval]contentInterval{
		{StartTime: 1980, EndTime: 2460}:  {"monday", "09:00", "17:00"},
		{StartTime: 9840, EndTime: 10080}: {"saturday", "20:00", "24:00"},
		// Zendesk accepts 0 for the midnight that ends the week.
		{StartTime: 9840, EndTime: 0}: {"saturday", "20:00", "24:00"},
		{StartTime: 0, EndTime: 60}:   {"sunday", "00:00", "01:00"},
	}
	for in, want := range cases {
		if got := contentIntervalFromAPI(in); got != want {
			t.Errorf("%v: got %v, want %v", in, got, want)
		}
	}
}

func TestContentIntervalToAPIErrors(t *testing.T) {
	for _, iv := range []contentInterval{
		{"funday", "09:00", "10:00"},
		{"monday", "10:00", "09:00"},
		{"monday", "10:00", "10:00"},
		{"monday", "24:00", "24:00"},
		{"monday", "9:00", "10:00"},
	} {
		if _, err := iv.toAPI(); err == nil {
			t.Errorf("%v: no error", iv)
		}
	}
}

func TestContentSameHours(t *testing.T) {
	iv := func(pairs ...int64) []zendesk.ScheduleInterval {
		var out []zendesk.ScheduleInterval
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, zendesk.ScheduleInterval{StartTime: pairs[i], EndTime: pairs[i+1]})
		}
		return out
	}
	cases := []struct {
		a, b []zendesk.ScheduleInterval
		same bool
	}{
		{iv(1980, 2160, 2160, 2460), iv(1980, 2460), true},
		{iv(3420, 3900, 1980, 2460), iv(1980, 2460, 3420, 3900), true},
		{iv(1980, 2460), iv(1980, 2400), false},
		{nil, iv(), true},
		{iv(1980, 2460), nil, false},
		// Midnight separates days: these aren't joined.
		{iv(2400, 2880, 2880, 2940), iv(2400, 2880, 2880, 2940), true},
		{iv(9840, 0), iv(9840, 10080), true},
	}
	for _, c := range cases {
		if got := contentSameHours(c.a, c.b); got != c.same {
			t.Errorf("contentSameHours(%v, %v) = %v", c.a, c.b, got)
		}
	}
	if got := contentCanonicalIntervals(iv(2400, 2880, 2880, 2940)); len(got) != 2 {
		t.Errorf("intervals were joined across midnight: %v", got)
	}
}

func TestContentOverlaps(t *testing.T) {
	ok := []contentInterval{{"monday", "09:00", "12:00"}, {"monday", "12:00", "17:00"}, {"tuesday", "09:00", "17:00"}}
	if msg := contentOverlaps(ok); msg != "" {
		t.Errorf("adjacent intervals overlap: %s", msg)
	}
	bad := append(ok, contentInterval{"monday", "16:00", "18:00"})
	if msg := contentOverlaps(bad); !strings.Contains(msg, "monday 12:00-17:00 overlaps monday 16:00-18:00") {
		t.Errorf("overlap message: %q", msg)
	}
}

func TestContentHolidayChanges(t *testing.T) {
	cur := []zendesk.Holiday{
		{ID: 1, Name: "New Year", StartDate: "2027-01-01", EndDate: "2027-01-01"},
		{ID: 2, Name: "Summer", StartDate: "2027-08-01", EndDate: "2027-08-05"},
		{ID: 3, Name: "Gone", StartDate: "2027-09-01", EndDate: "2027-09-01"},
		{ID: 4, Name: "Twice", StartDate: "2027-03-01", EndDate: "2027-03-01"},
		{ID: 5, Name: "Twice", StartDate: "2027-04-01", EndDate: "2027-04-01"},
	}
	want := []contentHoliday{
		{"New Year", "2027-01-01", "2027-01-01"},
		{"Summer", "2027-07-01", "2027-07-05"},
		{"Twice", "2027-04-01", "2027-04-01"},
		{"Twice", "2027-05-01", "2027-05-01"},
		{"Winter", "2027-12-24", "2027-12-26"},
	}
	deletes, updates, creates := contentHolidayChanges(cur, want)
	if !reflect.DeepEqual(deletes, []int64{3}) {
		t.Errorf("deletes: %v", deletes)
	}
	got := make([]string, len(updates))
	for i, u := range updates {
		got[i] = fmt.Sprintf("%d:%s:%s", u.ID, u.To.Name, u.To.StartDate)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "2:Summer:2027-07-01,4:Twice:2027-05-01" {
		t.Errorf("updates: %v", got)
	}
	if len(creates) != 1 || creates[0].Name != "Winter" {
		t.Errorf("creates: %v", creates)
	}
	if d, u, c := contentHolidayChanges(cur, []contentHoliday{
		{"New Year", "2027-01-01", "2027-01-01"}, {"Summer", "2027-08-01", "2027-08-05"},
		{"Gone", "2027-09-01", "2027-09-01"}, {"Twice", "2027-03-01", "2027-03-01"}, {"Twice", "2027-04-01", "2027-04-01"},
	}); len(d)+len(u)+len(c) != 0 {
		t.Errorf("unchanged holidays planned writes: %v %v %v", d, u, c)
	}
}

func TestContentHolidayChangesNeverOverlap(t *testing.T) {
	cur := []zendesk.Holiday{
		{ID: 1, Name: "Thanksgiving", StartDate: "2027-11-25", EndDate: "2027-11-25"},
		{ID: 2, Name: "Day after", StartDate: "2027-11-26", EndDate: "2027-11-26"},
	}
	// Both move a day later: the later holiday has to move first.
	d, u, c := contentHolidayChanges(cur, []contentHoliday{
		{"Thanksgiving", "2027-11-26", "2027-11-26"}, {"Day after", "2027-11-27", "2027-11-27"},
	})
	if len(d)+len(c) != 0 || len(u) != 2 || u[0].ID != 2 || u[1].ID != 1 {
		t.Errorf("shift: deletes %v, updates %v, creates %v; want holiday 2 updated, then 1", d, u, c)
	}
	// Swapped dates can't be ordered, so both are deleted and created.
	d, u, c = contentHolidayChanges(cur, []contentHoliday{
		{"Thanksgiving", "2027-11-26", "2027-11-26"}, {"Day after", "2027-11-25", "2027-11-25"},
	})
	if len(u) != 0 || !reflect.DeepEqual(d, []int64{2, 1}) && !reflect.DeepEqual(d, []int64{1, 2}) || len(c) != 2 {
		t.Errorf("swap: deletes %v, updates %v, creates %v; want both deleted and created", d, u, c)
	}
}

func contentDescribeSteps(steps []contentVariantStep) string {
	out := make([]string, len(steps))
	for i, s := range steps {
		keys := make([]string, 0, len(s.Body))
		for k, v := range s.Body {
			if k != "locale_id" {
				keys = append(keys, fmt.Sprintf("%s=%v", k, v))
			}
		}
		sort.Strings(keys)
		out[i] = fmt.Sprintf("%s %d %s", s.Op, s.LocaleID, strings.Join(keys, " "))
	}
	return strings.Join(out, "; ")
}

func TestContentVariantSteps(t *testing.T) {
	yes, no := true, false
	cur := []zendesk.DynamicContentVariant{
		{ID: 11, LocaleID: 1, Content: "Hi", Active: true, Default: true},
		{ID: 12, LocaleID: 8, Content: "Hallo", Active: false},
	}
	cases := []struct {
		name    string
		desired []contentVariant
		def     int64
		want    string
	}{
		{"unchanged", []contentVariant{{1, "Hi", nil}, {8, "Hallo", nil}}, 1, ""},
		{"active known and equal", []contentVariant{{1, "Hi", &yes}, {8, "Hallo", &no}}, 1, ""},
		{"content and active", []contentVariant{{1, "Hello", nil}, {8, "Hallo", &yes}}, 1,
			"update 1 content=Hello; update 8 active=true"},
		{"default moves to an inactive variant, old default dropped", []contentVariant{{8, "Hallo", nil}, {16, "Salut", nil}}, 8,
			"create 16 content=Salut default=false; update 8 active=true default=true; delete 1 "},
		{"new variant becomes the default, old one deactivated", []contentVariant{{1, "Hi", &no}, {16, "Salut", nil}, {8, "Hallo", nil}}, 16,
			"create 16 content=Salut default=false; update 16 default=true; update 1 active=false"},
	}
	for _, c := range cases {
		if got := contentDescribeSteps(contentVariantSteps(cur, c.desired, c.def)); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.name, got, c.want)
		}
	}
}

func TestContentNewOrder(t *testing.T) {
	if got := contentNewOrder([]int64{1, 2, 3, 4}, []int64{3, 1}); !reflect.DeepEqual(got, []int64{3, 1, 2, 4}) {
		t.Errorf("order: %v", got)
	}
	if !contentHasPrefix([]int64{3, 1, 2}, []int64{3, 1}) || contentHasPrefix([]int64{3}, []int64{3, 1}) ||
		contentHasPrefix([]int64{1, 3}, []int64{3}) {
		t.Error("contentHasPrefix")
	}
}

func TestContentValidDate(t *testing.T) {
	for d, want := range map[string]bool{
		"2027-01-01": true, "2028-02-29": true, "2027-02-29": false, "2027-1-01": false, "01/01/2027": false,
	} {
		if got := contentValidDate(d); got != want {
			t.Errorf("contentValidDate(%q) = %v", d, got)
		}
	}
}
