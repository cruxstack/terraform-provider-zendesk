resource "zendesk_organization_field_order" "this" {
  # These fields come first, in this order; every other field follows.
  organization_field_ids = [
    zendesk_organization_field.account_tier.id,
    zendesk_organization_field.region.id,
  ]
}
