GOLANGCI_LINT_VERSION := v2.16.0
# go run builds the pinned version into the Go cache, so nothing is installed.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

.PHONY: check fmt-check lint build test up down

check: fmt-check lint build test

# Variables that change the project name and the ports are listed in
# deploy/compose.yaml.
COMPOSE := docker compose -f deploy/compose.yaml

# Returns only when every service is healthy and the migrations have run.
up:
	$(COMPOSE) up --build --detach --wait --wait-timeout 300

# Keeps the data volumes.
down:
	$(COMPOSE) down

fmt-check:
	@files="$$(gofmt -l server)" || exit 1; \
	if [ -n "$$files" ]; then echo "Not formatted, run gofmt -w:"; echo "$$files"; exit 1; fi

lint:
	cd server && $(GOLANGCI_LINT) run ./...

build:
	cd server && go build ./...

test:
	cd server && go test -race ./...
