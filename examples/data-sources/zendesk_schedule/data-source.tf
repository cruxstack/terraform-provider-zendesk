data "zendesk_schedule" "support_hours" {
  name = "Support hours"
}

output "holiday_names" {
  value = [for h in data.zendesk_schedule.support_hours.holidays : h.name]
}
