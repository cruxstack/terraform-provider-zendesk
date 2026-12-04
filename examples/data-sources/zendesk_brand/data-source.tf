data "zendesk_brand" "hardware" {
  subdomain = "example-hardware"
}

output "hardware_brand_url" {
  value = data.zendesk_brand.hardware.brand_url
}
