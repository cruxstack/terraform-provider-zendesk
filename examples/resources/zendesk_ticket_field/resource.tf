resource "zendesk_ticket_field" "product" {
  type               = "tagger"
  title              = "Product"
  description        = "The product the request is about."
  required           = false
  visible_in_portal  = true
  editable_in_portal = true

  custom_field_options = [
    { name = "Mobile app", value = "product_mobile_app" },
    { name = "Web app", value = "product_web_app", default = true },
    { name = "Public API", value = "product_public_api" },
  ]
}

resource "zendesk_ticket_field" "order_number" {
  type                  = "regexp"
  title                 = "Order number"
  agent_description     = "Ten digits, from the order confirmation email."
  regexp_for_validation = "^[0-9]{10}$"
}

resource "zendesk_ticket_field" "account_manager" {
  type                     = "lookup"
  title                    = "Account manager"
  relationship_target_type = "zen:user"
  relationship_filter = jsonencode({
    all = [{ field = "role", operator = "is", value = "Agent" }]
  })
}
