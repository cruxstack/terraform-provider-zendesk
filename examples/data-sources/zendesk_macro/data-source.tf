data "zendesk_macro" "take_it" {
  title = "Take it!"
}

output "take_it_actions" {
  value = data.zendesk_macro.take_it.actions
}
