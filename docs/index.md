---
page_title: "zendesk Provider"
description: |-
  Manage Zendesk Support configuration: groups, brands, fields, forms, statuses, webhooks, business rules, schedules and more.
---

# zendesk Provider

Manages Zendesk Support configuration: agent groups, brands, ticket, user and organization fields and their order,
ticket forms and their order, custom ticket statuses, webhooks, trigger categories, triggers, automations, macros, views
and SLA policies (with the order of triggers, views and SLA policies), schedules and holidays, dynamic content, custom
roles, support addresses and account settings. Data sources read the account, admins and agents, custom roles, security
settings, SSO, locales, macros, views and schedules.

Works with Terraform and OpenTofu 1.11 and later.

Three rules hold for every resource:

- **An optional attribute left out of the configuration is left as Zendesk has it.** Nothing is reset to a provider
  default. To clear a string, set it to `""`.
- **Arrays are sent whole.** Zendesk replaces arrays on update, so trigger conditions and actions, field options and
  form field lists are always sent complete.
- **Order is managed separately.** Object resources never set positions; the `zendesk_*_order` resources do.

## Example Usage

```terraform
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
```

## Authentication

The provider uses OAuth only. Zendesk is retiring API tokens (new tokens can no longer be created, and existing ones
stop working on April 30, 2027), so they aren't supported.

| Mode | Configure | Acts as | Notes |
| --- | --- | --- | --- |
| Access token | `access_token` or `ZENDESK_ACCESS_TOKEN` | The user who authorized the token | Typically an admin's own token from the authorization code flow with PKCE. Used as is and never refreshed, so mint it with a lifetime longer than the run. |
| Client credentials | `client_id` and `client_secret`, or `ZENDESK_CLIENT_ID` and `ZENDESK_CLIENT_SECRET` | The OAuth client's owner | Needs a confidential OAuth client. The provider mints tokens with `expires_in` set to `token_lifetime` (1800 seconds by default) and mints a new one when a token expires or is rejected. |

`access_token` takes precedence over client credentials. Configuration attributes take precedence over environment
variables.

Most resources need the credential to act as an admin, or as an agent whose custom role allows managing the objects.
Tokens need the `read` scope for plans and the `write` scope for changes. Client credentials request `read write`
unless `scope` says otherwise; the security settings and SSO data sources may also need `security:read`. Some objects
need a higher Zendesk plan (for example, custom roles need Enterprise). When a call is refused, the error says which of
these applies.

## Rate limits

A Zendesk account's rate limit (200 to 2,500 requests a minute, by plan) is shared by everything that calls the API:
agents' apps, identity provisioning, integrations and this provider. When it runs out, Zendesk refuses requests from
all of them. The provider is built to be a good neighbour:

- **A budget, not the whole limit.** By default the provider sends at most a quarter of the account's limit, which it
  learns from the first response. `max_requests_per_minute` (or `ZENDESK_MAX_REQUESTS_PER_MINUTE`) sets a different
  budget. The budget applies to one provider configuration and is shared by every resource in the run.
- **Backing off when others are busy.** When less than a fifth of the account's limit is left in the current minute,
  the provider waits for the minute to reset.
- **One pause for everyone.** When Zendesk answers `429 Too Many Requests`, every request of the run waits for
  `Retry-After`, rather than each retrying on its own. Endpoints with their own limits (reported in
  `Zendesk-RateLimit-*` headers) are paused on their own.
- **Retries within the timeout.** `503` answers with `Retry-After`, other server errors and network errors on reads,
  updates and deletes, and `409` conflicts are retried with backoff, within the resource's `timeouts`. If Zendesk asks
  for a longer wait than the time left, the call fails at once and says so.
- **No duplicate creates.** When a create fails without saying whether it was saved, the provider looks for the object
  before trying again, and adopts it if it was created.
- **Fewer requests.** A refresh reads each object type with one list call, shared by all its resources, instead of one
  call per object.

Run with `TF_LOG=INFO` to see every wait, with the limit that caused it.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `access_token` (String, Sensitive) An OAuth access token, used as is and never refreshed. Typically an admin's own token from the authorization code flow. Read from `ZENDESK_ACCESS_TOKEN` when unset. Takes precedence over `client_id` and `client_secret`.
- `client_id` (String) Identifier of a confidential OAuth client, for the client credentials grant. The provider mints tokens as the client's owner and renews them. Read from `ZENDESK_CLIENT_ID` when unset.
- `client_secret` (String, Sensitive) Secret of the OAuth client. Read from `ZENDESK_CLIENT_SECRET` when unset.
- `max_requests_per_minute` (Number) Most requests a minute this provider configuration sends. Defaults to a quarter of the account's rate limit, which Zendesk reports on the first request, leaving the rest to the account's other clients. Read from `ZENDESK_MAX_REQUESTS_PER_MINUTE` when unset.
- `scope` (String) Space-separated OAuth scopes requested for tokens minted with client credentials. Defaults to `read write`. Add `security:read` for the `zendesk_security_settings` and `zendesk_sso` data sources if `read` doesn't cover them. Not used with `access_token`.
- `subdomain` (String) The account's subdomain: `example` for `example.zendesk.com`. Read from `ZENDESK_SUBDOMAIN` when unset. Required in one of the two places.
- `token_lifetime` (Number) Lifetime in seconds of tokens minted with client credentials, sent as `expires_in`. Between 300 and 172800. Defaults to 1800. Always sent, because older OAuth clients otherwise mint tokens that never expire.
