resource "zendesk_user_field_order" "this" {
  # These fields come first, in this order; every other field follows.
  user_field_ids = [
    zendesk_user_field.employee_id.id,
    zendesk_user_field.department.id,
  ]
}
