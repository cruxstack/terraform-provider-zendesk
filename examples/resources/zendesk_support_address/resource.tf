resource "zendesk_brand" "hardware" {
  name      = "Example Hardware"
  subdomain = "example-hardware"
}

resource "zendesk_support_address" "hardware" {
  email    = "help@hardware.example.com"
  name     = "Example Hardware Support"
  brand_id = zendesk_brand.hardware.id
}

output "hardware_forwarding" {
  value = zendesk_support_address.hardware.forwarding_status
}
