data "zendesk_custom_roles" "all" {}

# Roles that may delete tickets.
output "ticket_deletion_roles" {
  value = [
    for r in data.zendesk_custom_roles.all.custom_roles : r.name
    if try(jsondecode(r.configuration).ticket_deletion, false)
  ]
}
