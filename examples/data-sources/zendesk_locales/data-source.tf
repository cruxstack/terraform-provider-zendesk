data "zendesk_locales" "available" {}

locals {
  locale_ids = { for l in data.zendesk_locales.available.locales : l.locale => l.id }
}

output "german_locale_id" {
  value = lookup(local.locale_ids, "de", null)
}
