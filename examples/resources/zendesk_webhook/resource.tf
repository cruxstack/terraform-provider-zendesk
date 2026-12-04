variable "ticket_events_token" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Called by triggers and automations.
resource "zendesk_webhook" "ticket_events" {
  name           = "Ticket events"
  description    = "Sends ticket updates to the support tooling service."
  endpoint       = "https://hooks.example.com/zendesk/tickets"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["conditional_ticket_events"]

  custom_headers = {
    "X-Source" = "zendesk"
  }

  authentication = {
    type         = "bearer_token"
    add_position = "header"
    token        = var.ticket_events_token
  }

  # Change this whenever the token changes, so the new token is sent.
  authentication_version = 1
}

# Sends Zendesk user events.
resource "zendesk_webhook" "user_events" {
  name           = "User events"
  endpoint       = "https://hooks.example.com/zendesk/users"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["zen:event-type:user.deleted", "zen:event-type:user.created"]
}
