# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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
