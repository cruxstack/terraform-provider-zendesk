resource "zendesk_custom_status" "awaiting_vendor" {
  status_category      = "pending"
  agent_label          = "Awaiting vendor"
  end_user_label       = "In progress"
  description          = "Waiting on a reply from a third-party vendor."
  end_user_description = "We're working with a partner on your request."
}
