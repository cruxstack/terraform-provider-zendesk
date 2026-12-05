# Design

This document records how the provider is built and why. The user-facing
reference is generated from the schema into `docs/index.md`,
`docs/resources` and `docs/data-sources`.

## 1. Goals

- Manage Zendesk Support configuration that other configuration points at
  (groups, brands, fields, forms, custom statuses, webhooks, business rules,
  schedules, dynamic content, custom roles, support addresses and account
  settings) with Terraform and OpenTofu 1.11 and later.
- Be a good neighbour on a shared account: never starve the account's other
  API clients of rate limit.
- Never wipe data by accident: Zendesk replaces arrays on update, and some
  removals (field options) clear values from tickets.
- Adopt existing configuration without changing it: omitted attributes are
  left as Zendesk has them.

Out of scope: users and memberships, organizations and tickets (data, not
configuration), API tokens (being retired by Zendesk), Talk numbers, themes,
Sunshine Conversations, and settings that have no write API (security
settings, SSO, Web Widget, sandboxes).

## 2. Stack

- Terraform Plugin Framework, protocol 6. Write-only attributes (webhook
  credentials) need Terraform or OpenTofu 1.11.
- A hand-written client in `internal/zendesk`. Zendesk's OpenAPI specs omit
  request bodies for many writes and some APIs entirely (webhooks), so they
  are a reference only.
- Request bodies are built as maps, never `omitempty` structs, so `false`,
  `0` and `""` reach Zendesk.

## 3. Authentication

OAuth only, two modes in order of precedence:

1. `access_token`: used as is, never refreshed. Typically an admin's own
   token from the authorization code flow with PKCE, minted outside
   Terraform.
2. `client_id` and `client_secret`: the client credentials grant against
   `https://<subdomain>.zendesk.com/oauth/tokens`, requesting `read write`
   unless `scope` says otherwise.
   `expires_in` is always sent (`token_lifetime`, default 1800 seconds),
   because clients created before 2026-04-30 otherwise mint tokens that never
   expire. Tokens are minted lazily, renewed a minute before expiry, and
   re-minted once after a `401`.

`Configure` calls `GET /api/v2/users/me` to fail fast on bad credentials,
warn when the credential doesn't act as an admin, and learn the account's
rate limit.

## 4. Rate limits

One `Limiter` per provider configuration, shared by every operation of the
run (Terraform runs up to 10 at once).

- **Budget.** A token bucket at a quarter of the account's limit
  (`X-Rate-Limit` / `ratelimit-limit`, 200 assumed until the first response),
  or `max_requests_per_minute`. The burst is a twentieth of the budget, from
  1 to 10.
- **Headroom guard.** When `X-Rate-Limit-Remaining` falls below a fifth of
  the limit, all requests wait for `ratelimit-reset` (5 seconds when absent).
- **Endpoint limits.** Any `Zendesk-RateLimit-<name>: total=; remaining=;
  resets=` header with `remaining=0` pauses that route (method plus path with
  IDs replaced) for `resets` seconds.
- **429.** Every method is retried. An account-level 429 pauses all requests
  for `Retry-After` plus up to a second of jitter; an endpoint-level 429
  pauses only its route. Without `Retry-After`, exponential backoff with full
  jitter, 1 second base, 60 second cap.
- **503 with Retry-After** (a database timeout or deadlock, per Zendesk):
  retried after `Retry-After`.
- **Other 5xx and network errors:** GET, PUT, PATCH and DELETE are retried
  with backoff (30 second cap). A POST is not retried by the client: it is
  marked ambiguous (see 5), as is a POST cancelled or timed out in flight.
- **409:** retried with backoff, at most 5 times.
- **Deadlines.** All waiting is bounded by the operation's context deadline
  (resource `timeouts`, 10 minutes by default). A wait longer than the time
  left fails at once with an error naming the wait.

Waits of a second or more are logged at INFO; every response's limit headers
at DEBUG.

## 5. Writes

- Writes to one object type are serialized by the client (`Client.Write`), so
  the provider never races itself into a `409` or a position conflict.
- **Ambiguous creates.** Configuration objects have no idempotency keys.
  After an ambiguous POST, `createObject` lists the type and looks for objects
  matching the natural key that were created since the attempt began (with
  two minutes' allowance for clock skew), leaving out objects this provider
  process created or adopted for other resources: one is adopted and
  updated to the desired state, several fail with their IDs, none means the
  create is sent once more.
- Whole arrays are always sent: trigger conditions and actions together,
  every field option (with its ID when the value matches, so it is updated in
  place), form field lists and conditions.
- Write responses become state; there is no read after a write unless
  Zendesk returns no body.

## 6. Reads and list snapshots

`zendesk.Find` serves reads from a per-type list snapshot: the first read of
a type lists the collection once (cursor pagination with `page[size]=100`
where supported, offset pagination otherwise), concurrent reads share that
listing, and any write to the type drops it. A snapshot lives for one
provider process, so for one plan or apply. An object missing from the
snapshot is read directly, so a removal from state always follows a `404`
from Zendesk.

## 7. Resource conventions

- Optional attributes that Zendesk defaults are Optional + Computed with
  `UseStateForUnknown`, and have no provider default.
- IDs are strings in state, including integer IDs. References to other
  objects are string attributes.
- Create-only attributes (`type`, `key`, `status_category`, ...) force
  replacement.
- Order is never managed on object resources. The `zendesk_*_order`
  resources (triggers, views, SLA policies, ticket forms, and ticket, user
  and organization fields) list IDs to put first, in order; other objects
  keep their relative order after them.
- Destroy deletes, except where Zendesk can't: default and system objects are
  removed from state with a warning, and custom statuses are deactivated.
- Import by ID, or by a unique natural key (name, title, key, subdomain or
  label). A key matching several objects fails with their IDs.

## 8. Testing

No test ever runs against a real Zendesk account. Everything runs against
`internal/zendesk/fake`, an in-memory `httptest` fake of the endpoints the
provider calls, written from Zendesk's documentation:

- OAuth: bearer tokens with `read`, `write` and narrower scopes, and the
  client credentials grant, including `expires_in` validation, expiry and
  revocation.
- Rate limits with Zendesk's headers: the account limit, endpoint limits
  (`Zendesk-RateLimit-*`), and default, sandbox and trial profiles.
  `UseExternal` spends the limit as other clients would.
- Whole-array replacement, read-only fields, validation errors in each of
  Zendesk's error shapes, cursor and offset pagination, integer and string
  IDs, and seeded system objects (default group and brand, system fields
  and statuses, the default trigger category).
- Injected failures: `429`, `503`, `409` and server errors, with or without
  `Retry-After`, a write that lands before the error, and dropped
  connections.
- Quirks: where Zendesk's documentation is silent, the fake follows the
  most likely behaviour and a switch on `Quirks` turns on the alternative,
  so tests cover both (section 9).

Tests:

- Unit tests of the limiter and retry policy on an injectable clock, the
  client against the fake (pauses, retries, token renewal, pagination,
  snapshots, ambiguous creates), and pure conversion and validation logic.
- Acceptance tests with `terraform-plugin-testing`, on Terraform and
  OpenTofu, for every resource and data source: create, import by ID and
  natural key, update, omitted attributes kept, `""` and `false` sent,
  drift, recreate after an out-of-band delete, destroy strategies,
  replacement and validation errors. Every step is followed by a re-plan
  that must be empty.

`make test` runs the unit tests; `make testacc` adds the acceptance tests
(`TF_ACC=1`; `TF_ACC_TERRAFORM_PATH` picks the CLI).

## 9. Behaviour chosen where Zendesk is silent

The default each resource is built for, and the quirk that tests the
alternative.

- Brands: deleted brands disappear (`BrandSoftDelete`: kept with
  `is_deleted`); no host mapping is `null` (`BrandHostMappingEmpty`: `""`);
  non-admins don't see `host_mapping`, so the known value is kept; a host
  mapping Zendesk lowercases or trims keeps its configured form.
- Custom statuses: `end_user_label` is required on create, so it defaults
  to the agent label (`StatusEndUserLabelOptional`); agent labels are
  unique among active statuses (`StatusUniqueAgentLabels`: all statuses).
  Destroy deactivates; creating a status that matches an inactive one
  reactivates it. A new category replaces the status, and the plan warns
  that the old one keeps its label.
- Security settings and SSO: `read` is enough (`SecurityScope`: they need
  `security:read`, which `scope` can request with client credentials).
- Users: `permission_set` filters by custom role; the provider filters
  again in case Zendesk ignores it (`UsersIgnorePermissionSet`).
- Fields: tags and option values are stored lowercase, so the provider
  requires lowercase (`KeepTagCase`); `title_in_portal` follows `title`
  until set on its own (`TitleInPortalIndependent`), so it is sent with
  every new title when known; a configured option `default` clears the
  others'; `{}` is sent as
  `null` to clear `relationship_filter` (`EmptyFilterKept`); user fields
  of type `tagger` read back as `dropdown` (`KeepTaggerType`). Option order
  is the display order, so a reorder outside Terraform is drift.
- Ticket forms: `restricted_brand_ids` is empty while `in_all_brands` is
  true (`AllBrandsListsBrands`), and configuring brands without
  `in_all_brands` plans it `false`; a child field's unconfigured
  `is_required` or `required_on_statuses` is left to Zendesk when the other
  changes; subject and description are prepended to
  `ticket_field_ids` (`InjectAllSystemFields`, `AppendSystemFields`);
  conditions come back in the order sent (`SortFormConditions`: sorted,
  and the provider keeps the configured order when the set is unchanged).
- Webhooks: PUT replaces the webhook and returns `204`, so credentials are
  re-sent only on create, a type change or an `authentication_version`
  change; `custom_headers` is sent as `{}` to clear it
  (`WebhookNullHeadersIgnored`); subscriptions can change
  (`WebhookSubscriptionsFixed`); deleting a webhook a trigger uses fails
  (`WebhookDeleteInUseAllowed`).
- Trigger categories: deleting one with active triggers fails with
  `TriggerCategoryNotEmpty`, and its inactive triggers are deleted with it
  (`CategoryDeleteMovesInactive`); categories may be off for the account
  (`CategoriesDisabled`) or limited (`CategoryLimit`).
- Triggers: positions are per category and `update_many` sets them
  literally (`TriggerPositionsGlobal`, `TriggerPositionsInserted`); values
  come back as sent (`TriggerNumericValues`, `TriggerArraysUnwrapped`,
  `TriggerWebhookBodyRewritten`, `TriggerListOmitsCategoryID`).
- `zendesk_trigger_order` and `zendesk_view_order` send every object from
  the first one out of place, in order, since a move may renumber the rest.
- `zendesk_trigger_order` reads and then writes positions; the two steps
  aren't atomic against concurrent trigger writes in the same run. A
  trigger created meanwhile lands after the listed ones; a collision is
  reported and the next apply fixes it.
- Automations: conditions are sent as top-level `all` and `any`, as
  Zendesk documents for automation writes; the plan checks for a
  time-based condition and a ticket condition, and Zendesk's own
  "nullifying" rule is reported with a hint. Values come back as sent
  (`AutomationNumericValues`); default automations can't be deleted
  (`AutomationDefaultsLocked`), so destroy only leaves state.
- Macros: no restriction is `null`; `restriction = {}` asks for that
  (`MacroRestrictionEmptyObject`: Zendesk returns `{}`); group
  restrictions carry `ids` (`MacroRestrictionSingleID`: only `id`); lists
  include actions (`MacroListOmitsActions`: the macro is read directly);
  `MacroEmptyDescriptionNull` and `MacroBooleanValues` cover other
  response forms.
- Views: written as `all`, `any` and `output`, read as `conditions` and
  `execution`. Write responses and lists are complete
  (`ViewWriteResponseMinimal`, `ViewListOmitsDetails`: the view is read
  again); conditions are always sent whole and `null` only clears a
  restriction (`ViewAllClearsAny`, `ViewRestrictionOmittedClears`,
  `ViewOutputReplaced`); `ViewColumnAliases`, `ViewExecutionObjectsOnly`
  and `ConditionNumericValues` cover other response forms.
  `zendesk_view_order` moves shared views only, within the positions they
  hold (`ViewPositionsInserted`).
- SLA policies: available on every plan (`SLAPlanGated`: 403 or 404);
  metrics come back in the order sent (`SLAMetricsSorted`);
  `zendesk_sla_policy_order` always sends every policy, in case Zendesk
  requires it (`SLAReorderRequiresAll`).
- Schedules: intervals are day and `HH:MM` times, stored as minutes from
  Sunday midnight; time zones come back as sent (`ScheduleTimeZoneAliases`:
  aliases, kept in private state); touching intervals are compared merged
  (`ScheduleMergesIntervals`); holidays are synced through their own
  endpoints (`HolidayOverlapRejected`, `ScheduleLimit`), ordered so no
  update overlaps a holiday that hasn't moved yet; holidays swapping dates
  are deleted and created.
- Dynamic content: variants are synced through their own endpoints; a new
  variant is active (`DynamicContentCreateIgnoresActive`); the placeholder
  follows the name (`DynamicContentPlaceholderFollowsName`); the feature
  may be missing from the plan (`NoDynamicContent`) or need a narrower
  scope (`DynamicContentScope`).
- Field order: the reorder endpoints get every field, the listed ones
  first; user and organization field reorders may move only the listed
  IDs (`ProfileReorderPartial`).
- Custom roles: an update sends the whole configuration, the current one
  with configured permissions laid over it, which is right whether Zendesk
  merges or replaces it (`RoleConfigurationReplaced`); system roles
  (`role_type` other than 0) can't change; `RoleDuplicateNames` and
  `RoleDeleteWithMembers` cover the other rules.
- Support addresses: email is create-only and compared without case
  (`AddressEmailCaseKept`); a new address gets the default brand
  (`AddressNoBrandDefault`); the default address can't be deleted, which
  destroy checks in Zendesk, not state. An unconfigured `default` that is
  true is planned unknown and not sent, since another address may take the
  default in the same apply.
- Account settings: create adopts the account's settings and destroy only
  leaves state. A setting Zendesk doesn't apply (for example outside the
  plan) fails the update; `SettingsStringBooleans`,
  `SettingsTimeZoneIANA` and `SettingsColorsUppercased` cover response
  forms.
