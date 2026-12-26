GO ?= go
BUF ?= buf
# An application: what is left uncovered is mostly process-level failure paths.
COVER_MIN ?= 90

# Inside the Luminyra workspace, build against the local libraries in
# ../go.work; a standalone checkout, such as CI, uses published versions.
WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check tidy vet fix caskvet lint test sdk-cover cover check integration dev run build image web web-check

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate the Go bindings of the API
	sh scripts/generate.sh "$(GO)" "$(BUF)"

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

tidy: ## Verify module metadata against the selected dependencies
	GOWORK=off $(GO) mod tidy -diff
	cd api && GOWORK=off $(GO) mod tidy -diff
	cd event && GOWORK=off $(GO) mod tidy -diff
	cd sdk && GOWORK=off $(GO) mod tidy -diff

vet: ## Run Go static analysis, the integration tests included
	$(GO) vet -tags=integration ./...
	cd api && $(GO) vet ./...
	cd event && $(GO) vet ./...
	cd sdk && $(GO) vet ./...

fix: ## Fail if go fix would change a file in any module (the CI gate)
	@status=0; for dir in . api event sdk; do \
		out=$$(cd "$$dir" && $(GO) fix -diff ./...); \
		if [ -n "$$out" ]; then printf '%s\n' "$$out"; status=1; fi; \
	done; exit $$status

caskvet: ## Check transaction context propagation, the integration tests included
	$(GO) tool caskvet -tags=integration ./...

lint: ## Run golangci-lint with .golangci.yml (not part of check)
	golangci-lint run ./...

test: ## Run unit tests, the event module's with the race detector and full coverage
	$(GO) test -count=1 ./...
	@set -eu; out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
	cd event; $(GO) test -race -shuffle=on -count=1 -coverprofile="$$out" ./...; \
	$(GO) tool cover -func="$$out" | awk '/^total:/ { print "event coverage: " $$NF; found = 1; pass = $$NF+0 >= 100 } END { exit !(found && pass) }'

sdk-cover: ## Test the SDK module with the race detector and check its coverage
	@set -eu; out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
	cd sdk; $(GO) test -race -shuffle=on -count=1 -coverprofile="$$out" ./...; \
	$(GO) tool cover -func="$$out" | awk -v min="$(COVER_MIN)" '/^total:/ { print "sdk coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'

cover: ## Check unit, integration and end-to-end statement coverage with the race detector
	@set -eu; out=$$(mktemp); source=$$(mktemp); trap 'rm -f "$$out" "$$source"' EXIT; \
	./deploy/integration.sh "$(GO)" -shuffle=on -coverpkg=./... -coverprofile="$$out"; \
	awk '!/\.pb\.go:/' "$$out" > "$$source"; \
	$(GO) tool cover -func="$$source" | awk -v min="$(COVER_MIN)" '/^total:/ { print "source coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'

check: fmt-check tidy vet fix caskvet test sdk-cover cover ## Run the repository checks

integration: ## Run integration and end-to-end tests against a disposable PostgreSQL
	./deploy/integration.sh "$(GO)"

dev: ## Run lark, PostgreSQL and NATS with Compose, with local secrets from deploy/dev.sh
	./deploy/dev.sh
	docker compose --file deploy/compose.yaml up --build --wait

run: ## Run lark with the configuration file CONFIG, deploy/lark.local.toml by default
	$(GO) run ./cmd/lark -config $(or $(CONFIG),deploy/lark.local.toml)

build: ## Build bin/lark
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/lark ./cmd/lark

image: ## Build the lark image from the workspace root, using go.work
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t lark:dev ..

web: ## Build the web console into web/dist, a static site deployed apart from lark
	cd web && pnpm install --frozen-lockfile && pnpm build

web-check: ## Lint, type check, test and build the web console
	cd web && pnpm install --frozen-lockfile && pnpm lint && pnpm types:check && pnpm test && pnpm build
