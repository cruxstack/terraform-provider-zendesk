resource "zendesk_ticket_field_order" "this" {
  # These fields come first, in this order; every other field follows.
  ticket_field_ids = [
    zendesk_ticket_field.order_number.id,
    zendesk_ticket_field.product.id,
  ]
}
