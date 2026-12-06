BINARY  := showsql
CMD     := ./cmd/showsql
BIN_DIR := bin
COVER   := coverage.out

.DEFAULT_GOAL := help

.PHONY: help build install test test-short test-update cover fmt vet lint tidy check clean

help: ## show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}'

build: ## build the binary into bin/
	go build -o $(BIN_DIR)/$(BINARY) $(CMD)

install: ## install the binary into $GOBIN
	go install $(CMD)

test: ## run all tests (including end-to-end golden tests)
	go test -count=1 ./...

test-short: ## run only fast unit tests
	go test -count=1 -short ./...

test-update: ## regenerate golden files (check "git diff testdata/golden" after it)
	go test -count=1 -run TestHandle ./ -update

cover: ## run tests with coverage and show the summary
	go test -count=1 -coverprofile=$(COVER) .
	go tool cover -func=$(COVER) | tail -1

fmt: ## format the code
	gofmt -w .

vet: ## run go vet
	go vet ./...

lint: ## run golangci-lint
	golangci-lint run ./...

tidy: ## tidy go.mod and go.sum
	go mod tidy

check: vet test ## run checks before a commit
	@test -z "$$(gofmt -l .)" || (echo "not formatted:"; gofmt -l .; exit 1)

clean: ## remove build artifacts
	rm -rf $(BIN_DIR) $(COVER)
