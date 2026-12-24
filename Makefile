SHELL := /bin/bash
.DEFAULT_GOAL := help

.PHONY: help check check-host check-capture check-modules vet-vm test-vm-all test-vm-deterministic test-vm-wire \
	check-frontend check-scripts check-docs cross-host cross-vm diff-check

help: ## List the checks; `make check` runs the local full suite.
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-24s\033[0m %s\n", $$1, $$2}'

check-host: ## vet + race tests of the desktop module
	cd desktop && go vet ./... && go test -race -count=1 ./...

check-capture: ## vet + race tests of the shared capture module
	cd docker/capture && go vet ./... && go test -race -count=1 ./...

check-modules: ## module-mode builds, as in the VM image's ./docker context
	@# `go work sync` drops local `require`s; without this check the Docker
	@# image build (which has no go.work) is the first thing to notice.
	cd docker/capture && GOWORK=off go build ./...
	cd docker && GOWORK=off go build ./...
	cd desktop && GOWORK=off CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /tmp/kiri-link-modules .

vet-vm: ## vet the VM module
	cd docker && go vet ./...

test-vm-all: ## all VM race tests (the gateway wire suite is stable on macOS)
	cd docker && go test -race -count=1 ./...

test-vm-deterministic: ## deterministic VM packages (Linux CI)
	cd docker && go test -race -count=1 . ./internal/dockerapi ./internal/infra ./internal/tunnel

test-vm-wire: ## gateway wire suite (environment-sensitive on Linux)
	cd docker && go test -race -count=1 ./internal/dataplane

check-frontend: ## dashboard ES module syntax
	@for f in desktop/dashboard/*.js; do node --check "$$f"; done

check-scripts: ## deployment script syntax
	@for f in deploy/*.sh; do bash -n "$$f"; done

check-docs: ## public docs contain no local paths or secrets
	@! grep -RIl -E '/Users/|~/.codebuddy|[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}|Bearer [A-Za-z0-9]|password *=|token *=|api[_-]?key *=' *.md docs/*.md

cross-host: ## darwin/arm64 + windows/amd64 cross builds
	cd desktop && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /tmp/kiri-link .
	cd desktop && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/kiri-link.exe .

cross-vm: ## linux/arm64 cross build
	cd docker && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/kiri-link-vm .

diff-check: ## whitespace errors in the working tree
	git diff --check

# The one entry point for local work: everything CI checks, plus the diff.
check: check-host check-capture check-modules vet-vm test-vm-all check-frontend check-scripts check-docs cross-host cross-vm diff-check ## Local full suite: every CI check plus git diff --check
