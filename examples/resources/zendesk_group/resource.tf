resource "zendesk_group" "tier2" {
  name        = "Tier 2"
  description = "Escalations from the front line"
}

resource "zendesk_group" "billing" {
  name      = "Billing"
  is_public = false
}
