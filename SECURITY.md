# Security Policy

## Reporting a vulnerability

Please report security vulnerabilities privately rather than opening a public
issue. Use GitHub's private vulnerability reporting on this repository
(Security → Report a vulnerability), or contact the maintainers directly.

We will acknowledge receipt, investigate, and coordinate a fix and disclosure
timeline with you.

## Handling of credentials

- `access_token` and `client_secret` are marked sensitive. Provider
  configuration is never written to state.
- Tokens are sent only to the configured account's Zendesk host, and the
  client secret only to its `/oauth/tokens` endpoint.
- The provider logs only request metadata (method, URL with token and secret
  query parameters removed, status, duration and rate-limit headers) at DEBUG
  level. It never logs request or response bodies, and the `Authorization`
  header is added after logging.
- Webhook credentials are write-only attributes: they are sent to Zendesk and
  never stored in state or plans.

## Releases

Release artifacts are built by GoReleaser in GitHub Actions and their checksums
are GPG-signed. Both the Terraform Registry and the OpenTofu Registry verify
the signature. Commits and tags are signed.
