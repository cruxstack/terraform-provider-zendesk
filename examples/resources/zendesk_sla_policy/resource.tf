resource "zendesk_sla_policy" "enterprise" {
  title       = "Enterprise support"
  description = "Response targets for enterprise customers."

  filter = {
    all = [
      { custom_field_id = "360000000001", operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "current_tags", operator = "includes", value = "vip" },
      { field = "priority", operator = "is", value = "urgent" },
    ]
  }

  policy_metrics = [
    { priority = "urgent", metric = "first_reply_time", target = 15, business_hours = false },
    { priority = "urgent", metric = "requester_wait_time", target = 240, business_hours = false },
    { priority = "high", metric = "first_reply_time", target = 60, business_hours = true },
    { priority = "normal", metric = "first_reply_time", target = 240, business_hours = true },
  ]
}
