# Contributing

Thanks for your interest in improving `terraform-provider-zendesk`.

## Development requirements

- Go (see `go.mod` for the version).
- Terraform or OpenTofu on `PATH` for acceptance tests.
- `golangci-lint` v2 built with the same Go version, for `make lint`.

## Common tasks

```sh
make build     # build the provider binary
make fmt       # gofmt -s -w .
make vet       # go vet ./...
make lint      # golangci-lint run
make test      # unit tests, with the race detector
make testacc   # acceptance tests against the local mock of the Zendesk API
make docs      # regenerate docs/ with tfplugindocs
```

## Tests

Acceptance tests use `terraform-plugin-testing`, run the real CLI, and run
against a local mock of the Zendesk API, so they need no Zendesk account or
credentials. Never point tests at a production account.

## Local install for manual testing

```sh
go build -o terraform-provider-zendesk .
sed "s#DEV_OVERRIDE_DIR#$PWD#" dev.tfrc > /tmp/zendesk-dev.tfrc
export TF_CLI_CONFIG_FILE=/tmp/zendesk-dev.tfrc
```

## Pull requests

- Run `make fmt vet lint test` before pushing.
- Regenerate docs (`make docs`) when schema descriptions or examples change.
- Add a `CHANGELOG.md` entry under `## [Unreleased]`.
- Sign your commits.

## Cutting a release (maintainers)

See [PUBLISHING.md](PUBLISHING.md).
