# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Resources: `zendesk_automation`, `zendesk_macro`, `zendesk_view`,
  `zendesk_view_order`, `zendesk_sla_policy`, `zendesk_sla_policy_order`,
  `zendesk_schedule` (with holidays), `zendesk_dynamic_content_item` (with
  variants), `zendesk_ticket_field_order`, `zendesk_user_field_order`,
  `zendesk_organization_field_order`, `zendesk_custom_role`,
  `zendesk_support_address` and `zendesk_account_settings`.
- Data sources: `zendesk_macro`, `zendesk_macros`, `zendesk_view`,
  `zendesk_views`, `zendesk_schedule` and `zendesk_schedules`.
- `scope` provider attribute: the OAuth scopes requested with client
  credentials (default `read write`).
- Unit and acceptance tests for every resource and data source, against a
  local mock of the Zendesk API, on Terraform and OpenTofu.

### Fixed

- `zendesk_brand`: a credential that isn't an admin's no longer clears the
  brand's host mapping on update. Brands with an all-digit subdomain can be
  imported by subdomain.
- `zendesk_brands` is sorted by name, as documented.
- `zendesk_custom_status`: creating a status without `end_user_label` no
  longer fails; it defaults to the agent label. Import by a dynamic content
  placeholder works.
- `zendesk_ticket_field`, `zendesk_user_field`, `zendesk_organization_field`:
  option values and checkbox tags must be lowercase, as Zendesk stores them,
  instead of failing after apply. `relationship_filter = "{}"` clears the
  filter. `title_in_portal` is planned as unknown when it followed a changed
  `title`. System user and organization fields refuse changes other than
  `active` at plan time.
- `zendesk_ticket_form`: no diff when Zendesk returns conditions in another
  order, or every brand for a form in all brands; `restricted_brand_ids`
  with `in_all_brands = true` fails validation.
- `zendesk_webhook`: `custom_headers = {}` clears the headers.
- `zendesk_trigger`, `zendesk_webhook`: values unknown at plan time no
  longer fail validation as conflicting.
- `zendesk_group` and `zendesk_ticket_field` data sources: a deleted group
  is no longer returned by ID, and an all-digit title is a title.
- `zendesk_users` filters by custom role even if Zendesk ignores the
  filter.
- The request budget's deadline check used the limiter's clock instead of
  the real time.

## [0.1.0] - 2026-12-04

### Added

- Provider with OAuth authentication only: a caller-supplied access token
  (`access_token` / `ZENDESK_ACCESS_TOKEN`), or the client credentials grant
  (`client_id` and `client_secret`), with tokens minted for `token_lifetime`
  seconds and renewed by the provider.
- Account-wide rate-limit handling: a request budget shared by every resource
  of a provider configuration (a quarter of the account's limit by default,
  `max_requests_per_minute` to change it), a shared pause on `429`,
  per-endpoint limits from `Zendesk-RateLimit-*` headers, backing off when
  other clients use most of the limit, and retries bounded by resource
  timeouts.
- List snapshots, so a refresh reads each object type with one list call.
- Resources: `zendesk_group`, `zendesk_brand`, `zendesk_ticket_field`,
  `zendesk_user_field`, `zendesk_organization_field`, `zendesk_ticket_form`,
  `zendesk_ticket_form_order`, `zendesk_custom_status`, `zendesk_webhook`,
  `zendesk_trigger_category`, `zendesk_trigger` and `zendesk_trigger_order`.
- Data sources: `zendesk_account`, `zendesk_group`, `zendesk_groups`,
  `zendesk_brand`, `zendesk_brands`, `zendesk_ticket_field`,
  `zendesk_ticket_fields`, `zendesk_custom_roles`, `zendesk_users`,
  `zendesk_security_settings`, `zendesk_sso` and `zendesk_locales`.
- Imports by ID or by a unique name, title, key or subdomain.

### Notes

- This first release has not been tested against a Zendesk account or a mock
  of the API. Acceptance tests against a local mock of the Zendesk API follow
  in the next release.

[unreleased]: https://github.com/cruxstack/terraform-provider-zendesk/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/cruxstack/terraform-provider-zendesk/releases/tag/v0.1.0
