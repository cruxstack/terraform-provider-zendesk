resource "zendesk_schedule" "support_hours" {
  name      = "Support hours"
  time_zone = "Eastern Time (US & Canada)"

  # Monday to Friday, with a lunch break on Friday.
  intervals = concat(
    [for day in ["monday", "tuesday", "wednesday", "thursday"] :
      { day = day, start_time = "08:00", end_time = "18:00" }
    ],
    [
      { day = "friday", start_time = "08:00", end_time = "12:00" },
      { day = "friday", start_time = "13:00", end_time = "17:00" },
    ],
  )

  holidays = [
    { name = "New Year's Day", start_date = "2027-01-01", end_date = "2027-01-01" },
    { name = "Winter break", start_date = "2027-12-24", end_date = "2027-12-26" },
  ]
}
