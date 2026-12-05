data "zendesk_view" "unsolved" {
  title = "Your unsolved tickets"
}

data "zendesk_view" "by_id" {
  id = "360001234567"
}

output "unsolved_view_columns" {
  value = data.zendesk_view.unsolved.execution.columns
}
