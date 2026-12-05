// Copyright (c) Cruxstack
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/cruxstack/terraform-provider-zendesk/internal/zendesk/fake"
)

func TestAccScheduleDataSources(t *testing.T) {
	e := newTestEnv(t)
	name := e.name("hours")
	y := contentYear()
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
resource "zendesk_schedule" "test" {
  name      = %q
  time_zone = "Sydney"
  intervals = [{ day = "wednesday", start_time = "07:15", end_time = "15:45" }]
  holidays  = [{ name = "Picnic", start_date = "%[2]d-02-02", end_date = "%[2]d-02-03" }]
}

data "zendesk_schedule" "by_name" {
  name = zendesk_schedule.test.name
}

data "zendesk_schedule" "by_id" {
  id = zendesk_schedule.test.id
}

data "zendesk_schedules" "all" {
  depends_on = [zendesk_schedule.test]
}`, name, y),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("data.zendesk_schedule.by_name", "id", "zendesk_schedule.test", "id"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "time_zone", "Sydney"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "intervals.#", "1"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "intervals.0.day", "wednesday"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "intervals.0.start_time", "07:15"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "intervals.0.end_time", "15:45"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "holidays.0.name", "Picnic"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_name", "holidays.0.end_date", fmt.Sprintf("%d-02-03", y)),
					resource.TestCheckResourceAttrSet("data.zendesk_schedule.by_name", "holidays.0.id"),
					resource.TestCheckResourceAttr("data.zendesk_schedule.by_id", "name", name),
					resource.TestCheckResourceAttr("data.zendesk_schedules.all", "schedules.#", "1"),
					resource.TestCheckResourceAttr("data.zendesk_schedules.all", "schedules.0.name", name),
					resource.TestCheckResourceAttr("data.zendesk_schedules.all", "schedules.0.intervals.0.start_time", "07:15"),
				),
			},
		},
	})
}

func TestAccScheduleDataSource_notFoundAndAmbiguous(t *testing.T) {
	e := newTestEnv(t)
	for i := 0; i < 2; i++ {
		e.Fake.Seed("schedules", fake.Object{"name": "Twin", "time_zone": "UTC", "intervals": []any{}})
	}
	e.test(resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: e.config(`
data "zendesk_schedule" "test" {
  name = "Nowhere"
}`),
				ExpectError: contentErr(`no zendesk_schedule has the ID or name "Nowhere"`),
			},
			{
				Config: e.config(`
data "zendesk_schedule" "test" {
  name = "Twin"
}`),
				ExpectError: contentErr(`2 objects of type zendesk_schedule are named "Twin"`),
			},
			{
				Config: e.config(`
data "zendesk_schedule" "test" {
  id = "123"
}`),
				ExpectError: contentErr("Reading schedule 123 failed"),
			},
		},
	})
}
