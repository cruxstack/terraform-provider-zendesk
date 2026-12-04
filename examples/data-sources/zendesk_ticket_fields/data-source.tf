data "zendesk_ticket_fields" "all" {}

output "custom_ticket_field_ids" {
  value = {
    for f in data.zendesk_ticket_fields.all.ticket_fields : f.title => f.id if f.removable
  }
}
