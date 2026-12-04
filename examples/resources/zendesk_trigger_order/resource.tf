resource "zendesk_trigger_category" "routing" {
  name = "Routing"
}

resource "zendesk_trigger" "urgent" {
  title       = "Tag urgent tickets"
  category_id = zendesk_trigger_category.routing.id

  conditions = {
    all = [{ field = "priority", operator = "is", value = "urgent" }]
  }
  actions = [{ field = "current_tags", value = "urgent" }]
}

resource "zendesk_trigger" "vip" {
  title       = "Tag VIP tickets"
  category_id = zendesk_trigger_category.routing.id

  conditions = {
    all = [{ field = "current_tags", operator = "includes", value = "vip" }]
  }
  actions = [{ field = "priority", value = "high" }]
}

# The VIP trigger fires first, then the urgent one, then any other trigger in
# the category.
resource "zendesk_trigger_order" "routing" {
  category_id = zendesk_trigger_category.routing.id
  trigger_ids = [
    zendesk_trigger.vip.id,
    zendesk_trigger.urgent.id,
  ]
}
