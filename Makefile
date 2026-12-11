# hikube-cli: build, test and maintenance targets. Run `make help` for the list.

BINARY   := hikube
MODULE   := github.com/piellick/hikube-cli
VERSION  ?= $(shell git describe --tags --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null)
LDFLAGS  := -s -w \
	-X $(MODULE)/internal/version.Version=$(VERSION) \
	-X $(MODULE)/internal/version.Commit=$(COMMIT)

SPEC     := api/hikube-public.swagger.json
SPEC_URL ?= https://docs.hikube.cloud/en/openapi/hikube-public.swagger.json

.DEFAULT_GOAL := build

.PHONY: build
build: ## Build the binary into bin/
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/$(BINARY) ./cmd/hikube

.PHONY: install
install: ## Install the binary into $GOBIN
	CGO_ENABLED=0 go install -trimpath -ldflags '$(LDFLAGS)' ./cmd/hikube

.PHONY: test
test: ## Run the tests with the race detector
	go test -race ./...

.PHONY: cover
cover: ## Run the tests and print the coverage
	go test -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -n 1

.PHONY: fmt
fmt: ## Format the sources
	gofmt -w .

.PHONY: vet
vet: ## Run go vet
	go vet ./...

.PHONY: lint
lint: ## Run golangci-lint (must be installed)
	golangci-lint run ./...

.PHONY: check
check: vet test ## What the CI checks: formatting, vet, tests, generated files
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed on:"; gofmt -l .; exit 1; }
	go generate ./...
	git diff --exit-code -- internal/apimodel/spec

.PHONY: generate
generate: ## Rebuild the embedded API model from $(SPEC)
	go generate ./...

.PHONY: update-spec
update-spec: ## Download the latest Hikube API document and rebuild the model
	curl --fail --silent --show-error --location --output $(SPEC) $(SPEC_URL)
	go generate ./...
	go test ./...
	@git --no-pager diff --stat -- api internal/apimodel/spec

.PHONY: snapshot
snapshot: ## Build the release archives locally (needs goreleaser)
	goreleaser release --snapshot --clean

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist coverage.out

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  %-14s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
