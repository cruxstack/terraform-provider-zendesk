# terraform-provider-zendesk

A Terraform and OpenTofu provider for Zendesk Support configuration: groups,
brands, fields and forms, custom ticket statuses, webhooks, business rules,
schedules, dynamic content, custom roles, support addresses and account
settings. Read-only data sources cover admins, custom roles, security settings
and SSO for audits.

## Features

- OAuth only: an admin's own token, or an OAuth client the provider renews
- Uses at most a quarter of the account's rate limit, shared across a run
- Omitted attributes stay unmanaged, so adopting objects changes only what you
  set
- Explicit `false`, `0` and `""` reach Zendesk instead of being dropped
- Rule conditions and actions go together; field options update in place
- Imports by ID or by a unique name, title, key or subdomain
- Separate `zendesk_*_order` resources own positions, so objects never conflict

## Install

```hcl
terraform {
  required_providers {
    zendesk = {
      source  = "cruxstack/zendesk"
      version = "~> 0.2"
    }
  }
}

provider "zendesk" {
  subdomain = "example" # or ZENDESK_SUBDOMAIN

  # an admin's own OAuth access token, or set ZENDESK_ACCESS_TOKEN
  access_token = var.zendesk_access_token
}
```

Works with Terraform and OpenTofu 1.11 and later.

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

The [registry docs](https://registry.terraform.io/providers/cruxstack/zendesk/latest/docs) cover authentication, rate limits
and every resource and data source:

| Area | Resources | Data sources |
| --- | --- | --- |
| Account | `zendesk_account_settings`, `zendesk_brand`, `zendesk_support_address`, `zendesk_custom_role` | `zendesk_account`, `zendesk_brand`, `zendesk_brands`, `zendesk_custom_roles`, `zendesk_users`, `zendesk_security_settings`, `zendesk_sso`, `zendesk_locales` |
| Groups | `zendesk_group` | `zendesk_group`, `zendesk_groups` |
| Fields and forms | `zendesk_ticket_field`, `zendesk_user_field`, `zendesk_organization_field`, `zendesk_ticket_field_order`, `zendesk_user_field_order`, `zendesk_organization_field_order`, `zendesk_ticket_form`, `zendesk_ticket_form_order`, `zendesk_custom_status` | `zendesk_ticket_field`, `zendesk_ticket_fields` |
| Business rules | `zendesk_trigger_category`, `zendesk_trigger`, `zendesk_trigger_order`, `zendesk_automation`, `zendesk_macro`, `zendesk_view`, `zendesk_view_order`, `zendesk_sla_policy`, `zendesk_sla_policy_order`, `zendesk_webhook` | `zendesk_macro`, `zendesk_macros`, `zendesk_view`, `zendesk_views` |
| Content and hours | `zendesk_dynamic_content_item`, `zendesk_schedule` | `zendesk_schedule`, `zendesk_schedules` |

## Development

Requires Go (version in `go.mod`), Terraform or OpenTofu for acceptance tests,
and `golangci-lint` v2.

```sh
make build     # build the provider binary
make fmt       # gofmt -s -w .
make vet       # go vet ./...
make lint      # golangci-lint run
make test      # unit tests, with the race detector
make testacc   # acceptance tests against a local mock of the Zendesk API
make docs      # regenerate docs/ with tfplugindocs
```

Acceptance tests run the real CLI against a local mock of the Zendesk API, so
they need no account or credentials.

To try a local build:

```sh
go build -o terraform-provider-zendesk .
sed "s#DEV_OVERRIDE_DIR#$PWD#" dev.tfrc > /tmp/zendesk-dev.tfrc
export TF_CLI_CONFIG_FILE=/tmp/zendesk-dev.tfrc
```

## License

Apache-2.0. See [LICENSE](LICENSE).
