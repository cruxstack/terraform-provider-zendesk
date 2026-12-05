resource "zendesk_custom_role" "tier1" {
  name        = "Tier 1"
  description = "Answers tickets in their groups"

  configuration = {
    ticket_access         = "within-groups"
    ticket_comment_access = "public"
    ticket_deletion       = false
    macro_access          = "manage-personal"
    view_access           = "manage-personal"
    report_access         = "readonly"

    custom_objects = {
      shipment = ["read", "update"]
    }
  }
}
