data "zendesk_macros" "all" {}

output "inactive_macros" {
  value = [for m in data.zendesk_macros.all.macros : m.title if !m.active]
}
