# The ID is always ticket_field_order. The import reads the account's whole
# order; the next apply narrows state to the configured fields.
terraform import zendesk_ticket_field_order.this ticket_field_order
