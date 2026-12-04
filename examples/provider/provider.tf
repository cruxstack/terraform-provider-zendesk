# An admin's own OAuth access token, minted outside Terraform.
# Leave access_token out to read ZENDESK_ACCESS_TOKEN instead.
provider "zendesk" {
  subdomain    = "example"
  access_token = var.zendesk_access_token
}

variable "zendesk_access_token" {
  type      = string
  sensitive = true
}

# Or a confidential OAuth client, with tokens minted and renewed by the provider:
#
# provider "zendesk" {
#   subdomain     = "example"
#   client_id     = "terraform"
#   client_secret = var.zendesk_client_secret
# }
