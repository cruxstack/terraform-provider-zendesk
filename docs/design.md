# Design

This document records how the provider is built and why. The user-facing
reference is generated from the schema into `docs/index.md`,
`docs/resources` and `docs/data-sources`.

## 1. Goals

- Manage Zendesk Support configuration that other configuration points at
  (groups, brands, fields, forms, custom statuses, webhooks, trigger
  categories and triggers) with Terraform and OpenTofu 1.11 and later.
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
   `https://<subdomain>.zendesk.com/oauth/tokens`, requesting `read write`.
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
  marked ambiguous (see 5).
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
  two minutes' allowance for clock skew): one is adopted and updated to the
  desired state, several fail with their IDs, none means the create is sent
  once more.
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
- Order is never managed on object resources. `zendesk_trigger_order` and
  `zendesk_ticket_form_order` list IDs to put first, in order; other objects
  keep their relative order after them.
- Destroy deletes, except where Zendesk can't: default and system objects are
  removed from state with a warning, and custom statuses are deactivated.
- Import by ID, or by a unique natural key (name, title, key, subdomain or
  label). A key matching several objects fails with their IDs.

## 8. Testing

v0.1.0 shipped before the test suite so the registry submissions could
start. Next:

- A local mock of the Zendesk API (`httptest`) that reproduces the behaviour
  above: whole-array replacement, field option deletion, cursor and offset
  pagination, system fields injected into forms, string and integer IDs,
  rate-limit headers with default, sandbox and trial endpoint limits, and
  injected 429, 503 and 409 responses and dropped connections.
- Unit tests for the limiter and retry policy on an injectable clock: the
  budget holds across concurrent operations, one 429 pauses every request, an
  ambiguous create adopts rather than duplicates, and deadline errors are
  clear.
- Acceptance tests with `terraform-plugin-testing` against the mock, on
  Terraform and OpenTofu: create, update, import, a no-op re-plan, and drift
  after an out-of-band change, for every resource.

No test ever runs against a real Zendesk account.

## 9. Behaviour to confirm in the mock tests

Choices made from Zendesk's documentation where it is silent. Each needs a
test, and the mock needs to follow whatever the API does.

- Fields: whether Zendesk keeps the order of options, conditions and child
  fields; whether it lowercases option values; whether changing `title`
  changes `title_in_portal`; whether `{}` clears `relationship_filter`.
- Ticket forms: what `restricted_brand_ids` holds when `in_all_brands` is
  true; system fields injected into `ticket_field_ids`; offset pagination of
  the list.
- Custom statuses: whether `end_user_label` is required on create and agent
  labels are unique. Destroy deactivates, and creating a status that matches
  an inactive one reactivates it.
- Brands: removing a host mapping sends `null`; an all-digit subdomain is
  imported as an ID.
- Webhooks: PUT replaces the webhook and returns 204, so credentials are
  re-sent only on create, when the authentication type changes, or when
  `authentication_version` changes; whether `custom_headers: null` clears the
  headers; whether `subscriptions` can change after creation; whether Zendesk
  rewrites bodies; whether deleting a webhook a trigger uses fails.
- Triggers: whether positions are per category and whether `update_many`
  sets them literally; what happens to inactive triggers when their category
  is deleted (active ones make the delete fail with
  `TriggerCategoryNotEmpty`).
- `zendesk_trigger_order` reads and then writes positions; the two steps
  aren't atomic against concurrent trigger writes in the same run.
- Security settings and SSO are documented under the `security:read` scope,
  which `read` may not cover.
