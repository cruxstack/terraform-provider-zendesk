resource "zendesk_view" "urgent" {
  title = "Urgent tickets"

  conditions = {
    all = [
      { field = "status", operator = "less_than", value = "solved" },
      { field = "priority", operator = "is", value = "urgent" },
    ]
  }
}

resource "zendesk_view" "new" {
  title = "New tickets"

  conditions = {
    all = [{ field = "status", operator = "is", value = "new" }]
  }
}

# The urgent view is listed first, then the new one, then every other
# shared view in its current order. Personal views keep their own order.
resource "zendesk_view_order" "this" {
  view_ids = [
    zendesk_view.urgent.id,
    zendesk_view.new.id,
  ]
}
