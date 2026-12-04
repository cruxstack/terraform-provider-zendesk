resource "zendesk_ticket_form_order" "this" {
  # These forms come first, in this order; every other form follows.
  ticket_form_ids = [
    zendesk_ticket_form.technical_issue.id,
    zendesk_ticket_form.billing_question.id,
  ]
}
