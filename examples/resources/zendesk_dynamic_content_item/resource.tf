data "zendesk_locales" "available" {}

locals {
  locale_ids = { for l in data.zendesk_locales.available.locales : l.locale => l.id }
}

resource "zendesk_dynamic_content_item" "order_status" {
  name              = "Order status"
  default_locale_id = local.locale_ids["en-US"]

  variants = [
    { locale_id = local.locale_ids["en-US"], content = "Your order is on its way." },
    { locale_id = local.locale_ids["de"], content = "Ihre Bestellung ist unterwegs." },
    { locale_id = local.locale_ids["fr"], content = "Votre commande est en route.", active = false },
  ]
}

# Use the placeholder wherever dynamic content is accepted.
resource "zendesk_ticket_field" "order_status" {
  type  = "text"
  title = zendesk_dynamic_content_item.order_status.placeholder
}
