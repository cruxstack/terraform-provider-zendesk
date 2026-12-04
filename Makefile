BINARY  := terraform-provider-zendesk
VERSION ?= dev

default: build

.PHONY: build
build:
	go build -o $(BINARY) -ldflags "-X main.version=$(VERSION)" .

.PHONY: install
install:
	go install -ldflags "-X main.version=$(VERSION)" .

.PHONY: fmt
fmt:
	gofmt -s -w .

.PHONY: vet
vet:
	go vet ./...

.PHONY: lint
lint:
	golangci-lint run

.PHONY: tidy
tidy:
	go mod tidy

# unit tests only; acceptance tests skip without TF_ACC.
.PHONY: test
test:
	go test -race -cover ./...

# acceptance tests against the local mock of the Zendesk API. set
# TF_ACC_TERRAFORM_PATH to run them with a specific terraform or tofu binary.
.PHONY: testacc
testacc:
	TF_ACC=1 go test -cover -timeout 30m ./...

# generate provider docs into docs/ using terraform-plugin-docs.
.PHONY: docs
docs:
	go generate ./...

.PHONY: clean
clean:
	rm -f $(BINARY)
