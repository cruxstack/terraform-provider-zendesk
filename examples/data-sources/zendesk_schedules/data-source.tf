data "zendesk_schedules" "all" {}

output "schedule_ids" {
  value = { for s in data.zendesk_schedules.all.schedules : s.name => s.id }
}
