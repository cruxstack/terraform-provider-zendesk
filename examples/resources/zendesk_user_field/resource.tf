resource "zendesk_user_field" "support_plan" {
  key         = "support_plan"
  type        = "dropdown"
  title       = "Support plan"
  description = "The support plan the user is entitled to."

  custom_field_options = [
    { name = "Standard", value = "plan_standard" },
    { name = "Premium", value = "plan_premium" },
  ]
}

resource "zendesk_user_field" "vip" {
  key   = "vip"
  type  = "checkbox"
  title = "VIP"
  tag   = "vip_user"
}
