data "zendesk_ticket_field" "priority" {
  title = "Priority"
}

data "zendesk_ticket_field" "by_id" {
  id = "360001234567"
}

output "priority_field_id" {
  value = data.zendesk_ticket_field.priority.id
}
