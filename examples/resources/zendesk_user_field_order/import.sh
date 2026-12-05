# The ID is always user_field_order. The import reads the account's whole
# order; the next apply narrows state to the configured fields.
terraform import zendesk_user_field_order.this user_field_order
