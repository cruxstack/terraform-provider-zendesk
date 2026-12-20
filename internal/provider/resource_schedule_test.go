// Copyright (c) CruxStack
// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

// contentErr matches a phrase across line wraps.
func contentErr(phrase string) *regexp.Regexp {
	return regexp.MustCompile(strings.Join(strings.Fields(regexp.QuoteMeta(phrase)), `\s+`))
}

// contentYear is next year, so holidays fall within Zendesk's window.
func contentYear() int { return time.Now().Year() + 1 }

// contentFakeIntervals returns a faked schedule's intervals as
// "start-end" minutes, sorted.
func contentFakeIntervals(e *testEnv, id string) []string {
	o, ok := e.Fake.Object("schedules", id)
	if !ok {
		return nil
	}
	list, _ := o["intervals"].([]any)
	var out []string
	for _, el := range list {
		m, _ := el.(map[string]any)
		a, _ := fake.Int(m["start_time"])
		b, _ := fake.Int(m["end_time"])
		out = append(out, fmt.Sprintf("%d-%d", a, b))
	}
	sort.Strings(out)
	return out
}

func (e *testEnv) contentCheckIntervals(id *string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		sort.Strings(want)
		if got := contentFakeIntervals(e, *id); strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("schedule %s has intervals %v, want %v", *id, got, want)
		}
		return nil
	}
}

// contentFakeHolidays returns a faked schedule's holidays as
// "name:start:end", sorted, and their IDs by name.
func contentFakeHolidays(e *testEnv, id string) ([]string, map[string]string) {
	var out []string
	ids := map[string]string{}
	for _, h := range e.Fake.Objects("schedule_holidays") {
		if fake.IDString(h["schedule_id"]) != id {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%s:%s", h["name"], h["start_date"], h["end_date"]))
		ids[fmt.Sprint(h["name"])] = fake.IDString(h["id"])
	}
	sort.Strings(out)
	return out, ids
}

func (e *testEnv) contentCheckHolidays(id *string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		sort.Strings(want)
		if got, _ := contentFakeHolidays(e, *id); strings.Join(got, ",") != strings.Join(want, ",") {
			return fmt.Errorf("schedule %s has holidays %v, want %v", *id, got, want)
		}
		return nil
	}
}

func contentScheduleGone(e *testEnv, id *string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if _, ok := e.Fake.Object("schedules", *id); ok {
			return fmt.Errorf("schedule %s was not deleted", *id)
		}
		if got, _ := contentFakeHolidays(e, *id); len(got) > 0 {
			return fmt.Errorf("schedule %s still has holidays %v", *id, got)
		}
		return nil
	}
}

func TestAccSchedule_lifecycle(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("support-hours")
	y := contentYear()
	var id, newYearID string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Eastern Time (US & Canada)"
  intervals = [
    { day = "monday", start_time = "09:00", end_time = "12:00" },
    { day = "monday", start_time = "13:00", end_time = "17:00" },
    { day = "saturday", start_time = "20:00", end_time = "24:00" },
  ]
  holidays = [
    { name = "New Year", start_date = "%[2]d-01-01", end_date = "%[2]d-01-01" },
    { name = "Summer break", start_date = "%[2]d-08-01", end_date = "%[2]d-08-05" },
  ]
}`, name, y),
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_schedule.test", &id),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "name", name),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "time_zone", "Eastern Time (US & Canada)"),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "intervals.#", "3"),
					resource.TestCheckTypeSetElemNestedAttrs("zendesk_schedule.test", "intervals.*",
						map[string]string{"day": "saturday", "start_time": "20:00", "end_time": "24:00"}),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "holidays.#", "2"),
					e.contentCheckIntervals(&id, "1980-2160", "2220-2460", "9840-10080"),
					e.contentCheckHolidays(&id, fmt.Sprintf("New Year:%d-01-01:%d-01-01", y, y),
						fmt.Sprintf("Summer break:%d-08-01:%d-08-05", y, y)),
					func(*terraform.State) error {
						_, ids := contentFakeHolidays(e, id)
						newYearID = ids["New Year"]
						return nil
					},
				),
			},
			importStep("zendesk_schedule.test"),
			importByStep("zendesk_schedule.test", name),
			{
				// Omitted intervals and holidays keep Zendesk's.
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Eastern Time (US & Canada)"
}`, name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_schedule.test", "intervals.#", "3"),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "holidays.#", "2"),
					e.contentCheckIntervals(&id, "1980-2160", "2220-2460", "9840-10080"),
				),
			},
			{
				// A holiday matched by name is updated in place; others are
				// created and deleted.
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = "%[1]s-renamed"
  time_zone = "London"
  intervals = [
    { day = "sunday", start_time = "00:00", end_time = "06:30" },
  ]
  holidays = [
    { name = "New Year", start_date = "%[2]d-01-01", end_date = "%[2]d-01-02" },
    { name = "Winter break", start_date = "%[2]d-12-24", end_date = "%[2]d-12-26" },
  ]
}`, name, y),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_schedule.test", "name", name+"-renamed"),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "time_zone", "London"),
					e.fakeEquals("schedules", &id, "time_zone", "London"),
					e.contentCheckIntervals(&id, "0-390"),
					e.contentCheckHolidays(&id, fmt.Sprintf("New Year:%d-01-01:%d-01-02", y, y),
						fmt.Sprintf("Winter break:%d-12-24:%d-12-26", y, y)),
					func(*terraform.State) error {
						if _, ids := contentFakeHolidays(e, id); ids["New Year"] != newYearID {
							return fmt.Errorf("New Year was recreated (%s, was %s)", ids["New Year"], newYearID)
						}
						return nil
					},
				),
			},
			{
				// Empty sets reach Zendesk.
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = "%s-renamed"
  time_zone = "London"
  intervals = []
  holidays  = []
}`, name),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("zendesk_schedule.test", "intervals.#", "0"),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "holidays.#", "0"),
					e.contentCheckIntervals(&id),
					e.contentCheckHolidays(&id),
				),
			},
		},
		CheckDestroy: contentScheduleGone(e, &id),
	})
}

func TestAccSchedule_drift(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("drift")
	y := contentYear()
	var id string
	cfg := e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Berlin"
  intervals = [{ day = "friday", start_time = "08:00", end_time = "16:00" }]
  holidays  = [{ name = "Day off", start_date = "%[2]d-05-01", end_date = "%[2]d-05-01" }]
}`, name, y)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_schedule.test", &id),
					// A new schedule's default hours are replaced.
					e.contentCheckIntervals(&id, "7680-8160"),
				),
			},
			{
				PreConfig: func() {
					e.Fake.Mutate("schedules", id, func(o fake.Object) {
						o["name"] = "changed in the UI"
						o["intervals"] = []any{fake.Object{"start_time": int64(1980), "end_time": int64(2460)}}
					})
					for _, h := range e.Fake.Objects("schedule_holidays") {
						if fake.IDString(h["schedule_id"]) == id {
							e.Fake.Mutate("schedule_holidays", fake.IDString(h["id"]), func(o fake.Object) { o["end_date"] = fmt.Sprintf("%d-05-03", y) })
						}
					}
					e.Fake.Seed("schedule_holidays", fake.Object{"schedule_id": id, "name": "Extra", "start_date": fmt.Sprintf("%d-06-01", y), "end_date": fmt.Sprintf("%d-06-01", y)})
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_schedule.test", plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					e.fakeEquals("schedules", &id, "name", name),
					e.contentCheckIntervals(&id, "7680-8160"),
					e.contentCheckHolidays(&id, fmt.Sprintf("Day off:%d-05-01:%d-05-01", y, y)),
				),
			},
			{
				// A schedule deleted in the UI is recreated.
				PreConfig: func() { e.Fake.Remove("schedules", id) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_schedule.test", plancheck.ResourceActionCreate)},
				},
				Check: captureID("zendesk_schedule.test", &id),
			},
		},
		CheckDestroy: contentScheduleGone(e, &id),
	})
}

func TestAccSchedule_timeZoneAlias(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("alias")
	var id string
	cfg := e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "America/New_York"
}`, name)
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				// Zendesk only takes its own names by default.
				Config:      cfg,
				ExpectError: contentErr(`Time zone: "America/New_York" is not included in the list`),
			},
			{
				// With aliases accepted, the configured name stays in state.
				PreConfig: func() { e.Fake.Quirks.Content.ScheduleTimeZoneAliases = true },
				Config:    cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					captureID("zendesk_schedule.test", &id),
					resource.TestCheckResourceAttr("zendesk_schedule.test", "time_zone", "America/New_York"),
					e.fakeEquals("schedules", &id, "time_zone", "Eastern Time (US & Canada)"),
				),
			},
			importStep("zendesk_schedule.test", "time_zone"),
			{
				PreConfig: func() { e.Fake.Mutate("schedules", id, func(o fake.Object) { o["time_zone"] = "London" }) },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("zendesk_schedule.test", plancheck.ResourceActionUpdate)},
				},
				Check: e.fakeEquals("schedules", &id, "time_zone", "Eastern Time (US & Canada)"),
			},
		},
	})
}

func TestAccSchedule_mergedIntervals(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Content.ScheduleMergesIntervals = true
	var id string
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Tokyo"
  intervals = [
    { day = "monday", start_time = "09:00", end_time = "12:00" },
    { day = "monday", start_time = "12:00", end_time = "17:00" },
  ]
}`, e.name("merged")),
			Check: resource.ComposeAggregateTestCheckFunc(
				captureID("zendesk_schedule.test", &id),
				// Zendesk joins them; the configured pair stays in state.
				e.contentCheckIntervals(&id, "1980-2460"),
				resource.TestCheckResourceAttr("zendesk_schedule.test", "intervals.#", "2"),
			),
		}},
	})
}

func TestAccSchedule_holidayOrdering(t *testing.T) {
	e := newTestEnv(t)
	e.Fake.Quirks.Content.HolidayOverlapRejected = true
	name := e.name("overlap")
	y := contentYear()
	var id string
	hcl := func(holidays string) string {
		return e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Paris"
  holidays  = [%s]
}`, name, holidays)
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: hcl(fmt.Sprintf(`{ name = "A", start_date = "%[1]d-03-01", end_date = "%[1]d-03-03" }`, y)),
				Check:  captureID("zendesk_schedule.test", &id),
			},
			{
				// A moves away before B takes its dates.
				Config: hcl(fmt.Sprintf(`
    { name = "A", start_date = "%[1]d-03-05", end_date = "%[1]d-03-06" },
    { name = "B", start_date = "%[1]d-03-01", end_date = "%[1]d-03-02" },`, y)),
				Check: e.contentCheckHolidays(&id, fmt.Sprintf("A:%d-03-05:%d-03-06", y, y), fmt.Sprintf("B:%d-03-01:%d-03-02", y, y)),
			},
			{
				Config: hcl(fmt.Sprintf(`
    { name = "A", start_date = "%[1]d-03-05", end_date = "%[1]d-03-06" },
    { name = "B", start_date = "%[1]d-03-01", end_date = "%[1]d-03-02" },
    { name = "C", start_date = "%[1]d-03-02", end_date = "%[1]d-03-02" },`, y)),
				ExpectError: contentErr(`Holiday overlaps the holiday "B"`),
			},
			{
				// The step that failed left the schedule as Zendesk has it.
				Config: hcl(fmt.Sprintf(`
    { name = "A", start_date = "%[1]d-03-05", end_date = "%[1]d-03-06" },
    { name = "B", start_date = "%[1]d-03-01", end_date = "%[1]d-03-02" },`, y)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// Both move later: A has to move before B takes 03-05.
				Config: hcl(fmt.Sprintf(`
    { name = "A", start_date = "%[1]d-03-06", end_date = "%[1]d-03-07" },
    { name = "B", start_date = "%[1]d-03-03", end_date = "%[1]d-03-05" },`, y)),
				Check: e.contentCheckHolidays(&id, fmt.Sprintf("A:%d-03-06:%d-03-07", y, y), fmt.Sprintf("B:%d-03-03:%d-03-05", y, y)),
			},
			{
				// Swapped dates: neither can move first.
				Config: hcl(fmt.Sprintf(`
    { name = "A", start_date = "%[1]d-03-03", end_date = "%[1]d-03-05" },
    { name = "B", start_date = "%[1]d-03-06", end_date = "%[1]d-03-07" },`, y)),
				Check: e.contentCheckHolidays(&id, fmt.Sprintf("A:%d-03-03:%d-03-05", y, y), fmt.Sprintf("B:%d-03-06:%d-03-07", y, y)),
			},
		},
	})
}

func TestAccSchedule_errors(t *testing.T) {
	e := newTestEnv(t)
	y := contentYear()
	e.Fake.Seed("schedules", fake.Object{"name": "Existing", "time_zone": "UTC", "intervals": []any{}})
	e.Fake.Quirks.Content.ScheduleLimit = 1
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "UTC"
}`, e.name("second")),
				ExpectError: contentErr("Business hours schedules need the Professional plan"),
			},
			{
				PreConfig: func() { e.Fake.Quirks.Content.ScheduleLimit = 0 },
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "UTC"
  holidays  = [{ name = "Far", start_date = "%[2]d-01-01", end_date = "%[2]d-01-01" }]
}`, e.name("window"), y+3),
				ExpectError: contentErr("start no more than two years in the past"),
			},
		},
	})
}

func TestAccSchedule_validation(t *testing.T) {
	e := newTestEnv(t)
	cases := map[string]string{
		`intervals = [{ day = "funday", start_time = "09:00", end_time = "17:00" }]`:      `value must be one of`,
		`intervals = [{ day = "monday", start_time = "9:00", end_time = "17:00" }]`:       `must be HH:MM, from 00:00 to 23:59`,
		`intervals = [{ day = "monday", start_time = "09:00", end_time = "24:30" }]`:      `must be HH:MM, from 00:01 to 24:00`,
		`intervals = [{ day = "monday", start_time = "17:00", end_time = "09:00" }]`:      `ends (09:00) before it starts (17:00)`,
		`holidays = [{ name = "x", start_date = "2026-02-30", end_date = "2026-03-01" }]`: `2026-02-30 is not a calendar date`,
		`holidays = [{ name = "x", start_date = "2026-03-02", end_date = "2026-03-01" }]`: `end_date 2026-03-01 is before start_date 2026-03-02`,
		`holidays = [{ name = "x", start_date = "03/01/2026", end_date = "2026-03-01" }]`: `must be a date as YYYY-MM-DD`,
		`intervals = [
    { day = "monday", start_time = "09:00", end_time = "13:00" },
    { day = "monday", start_time = "12:00", end_time = "17:00" },
  ]`: `monday 09:00-13:00 overlaps monday 12:00-17:00`,
	}
	var steps []resource.TestStep
	for attr, want := range cases {
		steps = append(steps, resource.TestStep{
			Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = "x"
  time_zone = "UTC"
  %s
}`, attr),
			PlanOnly:    true,
			ExpectError: contentErr(want),
		})
	}
	e.test(resource.TestCase{Steps: steps})
}

func TestAccSchedule_ambiguousCreateAdopts(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("ambiguous")
	e.Fake.FailNext("POST /api/v2/business_hours/schedules", 1, fake.Failure{Status: http.StatusBadGateway, Commit: true})
	e.test(resource.TestCase{
		Steps: []resource.TestStep{{
			Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "UTC"
  intervals = [{ day = "tuesday", start_time = "10:00", end_time = "11:00" }]
}`, name),
			Check: func(s *terraform.State) error {
				n := 0
				for _, o := range e.Fake.Objects("schedules") {
					if o["name"] == name {
						n++
					}
				}
				if n != 1 {
					return fmt.Errorf("%d schedules named %q, want 1", n, name)
				}
				id, _ := idOf(s, "zendesk_schedule.test")
				if got := contentFakeIntervals(e, id); strings.Join(got, ",") != "3480-3540" {
					return fmt.Errorf("adopted schedule has intervals %v", got)
				}
				return nil
			},
		}},
	})
}
