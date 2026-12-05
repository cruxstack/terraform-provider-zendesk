resource "zendesk_group" "tier_2" {
  name = "Tier 2"
}

resource "zendesk_view" "urgent_enterprise" {
  title       = "Urgent enterprise tickets"
  description = "Unsolved urgent tickets from enterprise customers."

  conditions = {
    all = [
      { field = "status", operator = "less_than", value = "solved" },
      { field = "priority", operator = "is", value = "urgent" },
      { custom_field_id = "360000000001", operator = "is", value = "enterprise" },
    ]
    any = [
      { field = "current_tags", operator = "includes", value = "vip escalate" },
      { field = "group_id", operator = "is", value = zendesk_group.tier_2.id },
    ]
  }

  execution = {
    columns     = ["nice_id", "description", "requester", "360000000001", "updated"]
    group_by    = "assignee"
    group_order = "asc"
    sort_by     = "updated"
    sort_order  = "desc"
  }

  restriction = {
    type = "Group"
    ids  = [zendesk_group.tier_2.id]
  }
}
