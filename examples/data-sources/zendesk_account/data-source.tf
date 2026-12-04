data "zendesk_account" "current" {}

check "credential_is_admin" {
  assert {
    condition     = data.zendesk_account.current.user.role == "admin"
    error_message = "The Zendesk credential should act as an admin."
  }
}

output "request_budget" {
  value = "${data.zendesk_account.current.request_budget} of ${coalesce(data.zendesk_account.current.rate_limit, 0)} requests a minute"
}
