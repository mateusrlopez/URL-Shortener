GOLANGCI_LINT_VERSION := v2.16.0
# go run builds the pinned version into the Go cache, so nothing is installed.
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

.PHONY: check fmt-check lint build test

check: fmt-check lint build test

fmt-check:
	@files="$$(gofmt -l server)" || exit 1; \
	if [ -n "$$files" ]; then echo "Not formatted, run gofmt -w:"; echo "$$files"; exit 1; fi

lint:
	cd server && $(GOLANGCI_LINT) run ./...

build:
	cd server && go build ./...

test:
	cd server && go test -race ./...
