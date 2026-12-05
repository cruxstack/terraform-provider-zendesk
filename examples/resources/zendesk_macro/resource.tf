resource "zendesk_group" "tier_1" {
  name = "Tier 1"
}

resource "zendesk_macro" "ask_for_screenshot" {
  title       = "Ask for a screenshot"
  description = "Sets the ticket to pending and asks the requester for a screenshot."
  restriction = { group_ids = [zendesk_group.tier_1.id] }

  actions = [
    { field = "status", value = "pending" },
    { field = "comment_mode_is_public", value = "true" },
    { field = "comment_value", values = ["channel:all", "Could you send us a screenshot of the error?"] },
    { field = "current_tags", value = "awaiting_screenshot" },
  ]
}

# A personal macro, for one agent only.
resource "zendesk_macro" "my_triage" {
  title       = "Triage to tier 1"
  restriction = { user_id = "360000000123" }

  actions = [
    { field = "group_id", value = zendesk_group.tier_1.id },
    { field = "priority", value = "normal" },
  ]
}
