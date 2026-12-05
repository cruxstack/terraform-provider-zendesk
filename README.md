# terraform-provider-zendesk

A Terraform and OpenTofu provider for Zendesk Support configuration: groups,
brands, fields and forms, custom ticket statuses, webhooks, business rules
(triggers, automations, macros, views and SLA policies), schedules, dynamic
content, custom roles, support addresses and account settings, plus
read-only data sources for auditing admins, custom roles, security settings
and SSO.

Built on the Terraform Plugin Framework (protocol 6) with a small hand-written
Zendesk client. Works with Terraform and OpenTofu 1.11 and later.

## Features

- **OAuth only.** Use an admin's own access token, or a confidential OAuth
  client with the client credentials grant, which the provider renews. Zendesk
  is retiring API tokens, so the provider doesn't support them.
- **Rate limits handled for the whole account.** By default the provider
  spends at most a quarter of the account's rate limit and leaves the rest to
  the account's other clients. All of a run's requests share one budget. When
  Zendesk says to wait, they all wait together, and each endpoint's own limits
  are honoured. Refreshes read each object type with one list call instead of
  one call per object.
- **Omitted means unmanaged.** Optional attributes have no provider defaults.
  Leave one out and Zendesk's value stays, so adopting existing objects changes
  only what the configuration states.
- **Explicit values reach Zendesk.** `false`, `0` and `""` are sent, not
  dropped.
- **Safe with Zendesk's whole-array updates.** Rule conditions and actions
  are always sent together. Field options are matched by value and updated in
  place, and the plan warns before an option is removed.
- **Human-friendly imports.** By ID, or by a unique name, title, key or
  subdomain.
- **Ordering in separate resources.** The `zendesk_*_order` resources own
  positions, so object resources never fight over them.

| Area | Resources | Data sources |
| --- | --- | --- |
| Account | `zendesk_account_settings`, `zendesk_brand`, `zendesk_support_address`, `zendesk_custom_role` | `zendesk_account`, `zendesk_brand`, `zendesk_brands`, `zendesk_custom_roles`, `zendesk_users`, `zendesk_security_settings`, `zendesk_sso`, `zendesk_locales` |
| Groups | `zendesk_group` | `zendesk_group`, `zendesk_groups` |
| Fields and forms | `zendesk_ticket_field`, `zendesk_user_field`, `zendesk_organization_field`, `zendesk_ticket_field_order`, `zendesk_user_field_order`, `zendesk_organization_field_order`, `zendesk_ticket_form`, `zendesk_ticket_form_order`, `zendesk_custom_status` | `zendesk_ticket_field`, `zendesk_ticket_fields` |
| Business rules | `zendesk_trigger_category`, `zendesk_trigger`, `zendesk_trigger_order`, `zendesk_automation`, `zendesk_macro`, `zendesk_view`, `zendesk_view_order`, `zendesk_sla_policy`, `zendesk_sla_policy_order`, `zendesk_webhook` | `zendesk_macro`, `zendesk_macros`, `zendesk_view`, `zendesk_views` |
| Content and hours | `zendesk_dynamic_content_item`, `zendesk_schedule` | `zendesk_schedule`, `zendesk_schedules` |

## Install

```hcl
terraform {
  required_providers {
    zendesk = {
      source  = "cruxstack/zendesk"
      version = "~> 0.1"
    }
  }
}

provider "zendesk" {
  subdomain = "example" # or ZENDESK_SUBDOMAIN

  # an admin's own OAuth access token, or set ZENDESK_ACCESS_TOKEN
  access_token = var.zendesk_access_token
}
```

## Quickstart

```hcl
resource "zendesk_group" "tier2" {
  name        = "Tier 2"
  description = "Escalations from the front line"
}

resource "zendesk_ticket_field" "tier" {
  type  = "tagger"
  title = "Customer tier"

  custom_field_options = [
    { name = "Standard", value = "tier_standard" },
    { name = "VIP", value = "tier_vip" },
  ]
}

resource "zendesk_trigger" "vip" {
  title = "Route VIP tickets to tier 2"

  conditions = {
    all = [
      { field = "update_type", operator = "is", value = "Create" },
      { custom_field_id = zendesk_ticket_field.tier.id, operator = "is", value = "tier_vip" },
    ]
  }

  actions = [
    { field = "group_id", value = zendesk_group.tier2.id },
  ]
}

import {
  to = zendesk_group.support
  id = "Support"
}

resource "zendesk_group" "support" {
  name = "Support"
}
```

## Documentation

- Provider, authentication and rate limits: [docs/index.md](docs/index.md)
- Resources and data sources: [docs/resources](docs/resources),
  [docs/data-sources](docs/data-sources)

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MPL-2.0](LICENSE)
