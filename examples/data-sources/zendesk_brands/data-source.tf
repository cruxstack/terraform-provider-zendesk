data "zendesk_brands" "all" {}

output "active_brand_subdomains" {
  value = [for b in data.zendesk_brands.all.brands : b.subdomain if b.active]
}
