GO ?= go
BUF ?= buf
# An application: what is left uncovered is mostly process-level failure paths.
COVER_MIN ?= 82

# Inside the Luminyra workspace, build against the local libraries in
# ../go.work; a standalone checkout, such as CI, uses published versions.
WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check tidy vet fix caskvet lint test test-modules cover check integration dev dev-check run build image

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate the Go bindings of the API
	sh scripts/generate.sh "$(GO)" "$(BUF)"

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)" || exit 1; \
	test -z "$$files" || { echo "Run gofmt on:"; echo "$$files"; exit 1; }

tidy: ## Verify module metadata against the selected dependencies
	@status=0; for dir in . api event sdk/go; do \
		(cd "$$dir" && GOWORK=off $(GO) mod tidy -diff) || status=1; \
	done; exit $$status

vet: ## Run Go static analysis, the integration tests included
	$(GO) vet -tags=integration ./...
	cd api && $(GO) vet ./...
	cd event && $(GO) vet ./...
	cd sdk/go && $(GO) vet ./...

fix: ## Fail if go fix would change a file in any module (the CI gate)
	@status=0; for dir in . api event sdk/go; do \
		out=$$(cd "$$dir" && $(GO) fix -diff ./...) || status=1; \
		if [ -n "$$out" ]; then printf '%s\n' "$$out"; status=1; fi; \
	done; exit $$status

caskvet: ## Check transaction context propagation, the integration tests included
	$(GO) tool caskvet -tags=integration ./...

lint: ## Run golangci-lint with .golangci.yml (not part of check)
	golangci-lint run ./...

test: test-modules ## Run unit tests, the event and sdk modules' with the race detector
	$(GO) test -count=1 ./...

# check leaves the other unit tests to the cover targets, which run them with
# the race detector.
test-modules: ## Run the unit tests that no cover target runs
	cd event && $(GO) test -race -shuffle=on -count=1 ./...
	cd sdk/go && $(GO) test -race -shuffle=on -count=1 -cover ./...

cover: ## Check unit, integration and end-to-end statement coverage with the race detector
	@set -eu; tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	./deploy/integration.sh "$(GO)" -shuffle=on -coverpkg=./... -coverprofile="$$tmp/cover"; \
	awk '!/\.pb\.go:/' "$$tmp/cover" > "$$tmp/source"; \
	$(GO) tool cover -func="$$tmp/source" > "$$tmp/report"; \
	awk -v min="$(COVER_MIN)" '/^total:/ { print "source coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }' "$$tmp/report"

check: fmt-check tidy vet fix caskvet test-modules cover ## Run the repository checks

integration: ## Run integration and end-to-end tests against a disposable PostgreSQL
	./deploy/integration.sh "$(GO)"

dev: ## Run bell, PostgreSQL, NATS and Mailpit with Compose, with local secrets from deploy/dev.sh
	./deploy/dev.sh
	docker compose --file deploy/compose.yaml up --build --wait

dev-check: ## Validate deploy/bell.local.toml in the Compose image
	docker compose --file deploy/compose.yaml run --build --rm --no-deps bell check -config /etc/bell/bell.toml

run: ## Run bell with the configuration file CONFIG, deploy/bell.local.toml by default
	$(GO) run ./cmd/bell -config $(or $(CONFIG),deploy/bell.local.toml)

build: ## Build bin/bell
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/bell ./cmd/bell

image: ## Build the bell image from the workspace root, using go.work
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t bell:dev ..
