resource "zendesk_sla_policy" "enterprise" {
  title  = "Enterprise support"
  filter = { all = [{ custom_field_id = "360000000001", operator = "is", value = "enterprise" }] }

  policy_metrics = [
    { priority = "urgent", metric = "first_reply_time", target = 15, business_hours = false },
  ]
}

resource "zendesk_sla_policy" "standard" {
  title  = "Standard support"
  filter = { all = [{ field = "status", operator = "less_than", value = "solved" }] }

  policy_metrics = [
    { priority = "urgent", metric = "first_reply_time", target = 60, business_hours = true },
  ]
}

# A ticket gets the first policy it matches: enterprise before standard, then
# every other policy in its current order.
resource "zendesk_sla_policy_order" "this" {
  sla_policy_ids = [
    zendesk_sla_policy.enterprise.id,
    zendesk_sla_policy.standard.id,
  ]
}
