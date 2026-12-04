resource "zendesk_trigger_category" "routing" {
  name = "Routing"
}

resource "zendesk_trigger" "urgent_to_tier_2" {
  title       = "Route urgent tickets to tier 2"
  description = "Escalates new urgent tickets and tells the tooling service."
  category_id = zendesk_trigger_category.routing.id

  conditions = {
    all = [
      { field = "update_type", value = "Create" },
      { field = "priority", operator = "is", value = "urgent" },
      { custom_field_id = "360000000001", operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "current_tags", operator = "includes", value = "vip escalate" },
      { field = "custom_status_id", operator = "includes", values = ["1001", "1002"] },
    ]
  }

  actions = [
    { field = "group_id", value = "360000000010" },
    { field = "current_tags", value = "tier_2" },
    {
      field  = "notification_user"
      values = ["requester_id", "We're on it: {{ticket.title}}", "Your request #{{ticket.id}} has been escalated."]
    },
    {
      field      = "notification_webhook"
      webhook_id = zendesk_webhook.ticket_events.id
      body       = jsonencode({ ticket_id = "{{ticket.id}}", priority = "{{ticket.priority}}" })
    },
  ]
}

resource "zendesk_webhook" "ticket_events" {
  name           = "Ticket events"
  endpoint       = "https://hooks.example.com/zendesk/tickets"
  http_method    = "POST"
  request_format = "json"
  status         = "active"
  subscriptions  = ["conditional_ticket_events"]
}
