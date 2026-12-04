resource "zendesk_brand" "example" {
  name         = "Example Hardware"
  subdomain    = "example-hardware"
  host_mapping = "help.hardware.example.com"
}
