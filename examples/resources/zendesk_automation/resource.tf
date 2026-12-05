# Reminds requesters once about tickets pending for two days. The tag the
# first action adds makes the not_includes condition false, so the
# automation acts on each ticket only once.
resource "zendesk_automation" "pending_reminder" {
  title = "Remind requesters after 48 hours pending"

  conditions = {
    all = [
      { field = "status", operator = "is", value = "pending" },
      { field = "PENDING", operator = "greater_than", value = "48" },
      { field = "current_tags", operator = "not_includes", value = "pending_reminded" },
    ]
  }

  actions = [
    { field = "current_tags", value = "pending_reminded" },
    {
      field  = "notification_user"
      values = ["requester_id", "Still need help with {{ticket.title}}?", "We're waiting for your reply on request #{{ticket.id}}."]
    },
  ]
}

# Created inactive, to turn on later.
resource "zendesk_automation" "escalate_stale_urgent" {
  title  = "Escalate urgent tickets open for 4 business hours"
  active = false

  conditions = {
    all = [
      { field = "priority", operator = "is", value = "urgent" },
      { field = "status", operator = "less_than", value = "solved" },
      { field = "OPEN", operator = "greater_than_business_hours", value = "4" },
      { field = "group_id", operator = "is_not", value = "360000000010" },
    ]
  }

  actions = [
    { field = "group_id", value = "360000000010" },
  ]
}
