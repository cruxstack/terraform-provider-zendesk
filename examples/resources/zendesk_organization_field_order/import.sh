# The ID is always organization_field_order. The import reads the account's
# whole order; the next apply narrows state to the configured fields.
terraform import zendesk_organization_field_order.this organization_field_order
