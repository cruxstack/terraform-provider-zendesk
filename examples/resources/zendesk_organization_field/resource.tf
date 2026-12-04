resource "zendesk_organization_field" "region" {
  key   = "region"
  type  = "dropdown"
  title = "Region"

  custom_field_options = [
    { name = "Americas", value = "region_americas" },
    { name = "Europe, Middle East and Africa", value = "region_emea" },
    { name = "Asia Pacific", value = "region_apac" },
  ]
}

resource "zendesk_organization_field" "contract_end" {
  key         = "contract_end"
  type        = "date"
  title       = "Contract end"
  description = "When the current contract ends."
}
