resource "zendesk_account_settings" "this" {
  api = {
    api_token_access              = false
    api_password_access_end_users = false
  }

  tickets = {
    comments_public_by_default = false
    agent_ticket_deletion      = false
    private_attachments        = true
  }

  localization = {
    time_zone = "Eastern Time (US & Canada)"
  }

  branding = {
    header_color = "1F73B7"
    text_color   = "FFFFFF"
  }
}
