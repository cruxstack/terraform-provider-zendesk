data "zendesk_sso" "current" {}

output "active_team_member_sso" {
  value = [
    for c in data.zendesk_sso.current.configurations : "${c.name} (${c.auth_mode_name})"
    if c.is_active && c.agent
  ]
}
