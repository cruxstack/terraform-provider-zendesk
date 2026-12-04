resource "zendesk_ticket_field" "product" {
  type  = "tagger"
  title = "Product"

  custom_field_options = [
    { name = "Mobile app", value = "product_mobile_app" },
    { name = "Web app", value = "product_web_app" },
  ]
}

resource "zendesk_ticket_field" "app_version" {
  type  = "text"
  title = "App version"
}

resource "zendesk_ticket_form" "technical_issue" {
  name             = "Technical issue"
  display_name     = "Report a technical issue"
  end_user_visible = true

  # System fields such as subject and description can be left out.
  ticket_field_ids = [
    zendesk_ticket_field.product.id,
    zendesk_ticket_field.app_version.id,
  ]

  agent_conditions = [
    {
      parent_field_id = zendesk_ticket_field.product.id
      value           = "product_mobile_app"
      child_fields = [
        {
          id          = zendesk_ticket_field.app_version.id
          is_required = true
          required_on_statuses = {
            type     = "SOME_STATUSES"
            statuses = ["solved"]
          }
        },
      ]
    },
  ]

  end_user_conditions = [
    {
      parent_field_id = zendesk_ticket_field.product.id
      value           = "product_mobile_app"
      child_fields = [
        { id = zendesk_ticket_field.app_version.id, is_required = false },
      ]
    },
  ]
}
