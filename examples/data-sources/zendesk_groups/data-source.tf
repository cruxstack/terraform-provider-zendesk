data "zendesk_groups" "all" {}

output "private_groups" {
  value = [for g in data.zendesk_groups.all.groups : g.name if !g.is_public]
}
