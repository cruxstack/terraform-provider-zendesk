data "zendesk_security_settings" "current" {}

check "team_member_sign_in" {
  assert {
    condition     = data.zendesk_security_settings.current.agent_authentication.enforce_sso == true
    error_message = "Team members should only sign in through SSO."
  }
}
