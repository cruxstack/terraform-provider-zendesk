# The ID is always ticket_form_order. The import reads the account's whole
# order; the next apply narrows state to the configured forms.
terraform import zendesk_ticket_form_order.example ticket_form_order
