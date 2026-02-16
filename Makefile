# Heimdall — local development Makefile
# Run `make` or `make help` to see available targets.

VERSION ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)

HAS_GOTESTSUM := $(shell command -v gotestsum 2>/dev/null)
ifdef HAS_GOTESTSUM
    GO_TEST = gotestsum --format testname --
else
    GO_TEST = go test
endif

.PHONY: help build test test-integration test-integration-oracle test-all vet mod clean

help: ## Show available targets
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-30s\033[0m %s\n", $$1, $$2}'

build: ## Build the heimdall binary
	go build -ldflags="-X main.version=$(VERSION)" -o heimdall ./cmd/heimdall

test: ## Run unit tests (no Docker required)
	$(GO_TEST) ./...

test-integration: ## Run integration tests — Postgres, MySQL, MSSQL, SQLite (requires Docker)
	$(GO_TEST) -tags=integration -count=1 -p 1 ./integration/...

test-integration-oracle: ## Run integration tests including Oracle (requires Docker)
	$(GO_TEST) -tags="integration oracle" -count=1 -p 1 ./integration/...

test-all: test ## Run unit tests then integration tests
	$(GO_TEST) -tags=integration -count=1 -p 1 ./integration/...

vet: ## Run go vet static analysis
	go vet ./...

mod: ## Tidy and vendor Go modules
	go mod tidy
	go mod vendor

clean: ## Remove built binary
	rm -f heimdall
