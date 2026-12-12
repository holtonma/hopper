# hopper developer tasks. Run `make help` for the list.
SHELL := /bin/bash
.DEFAULT_GOAL := help

BATS := .deps/bats-core/bin/bats
BATS_FLAGS ?= --print-output-on-failure

.PHONY: help deps hooks lint test test-unit test-integration test-map check clean

help: ## Show this help.
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

deps: ## Fetch pinned test dependencies (bats) into .deps/.
	@scripts/deps

hooks: ## Run lint and unit tests on every commit (sets core.hooksPath).
	@git config core.hooksPath scripts/git-hooks
	@echo "git hooks: scripts/git-hooks (pre-commit runs lint + unit tests)"

lint: ## shellcheck, shfmt, home-path and secret checks.
	@scripts/lint

$(BATS):
	@scripts/deps

test-unit: $(BATS) ## Fast unit tests.
	@$(BATS) $(BATS_FLAGS) -r test/unit

test-integration: $(BATS) ## Integration tests (mock gh).
	@if [ -d test/integration ]; then $(BATS) $(BATS_FLAGS) -r test/integration; fi

test: $(BATS) ## All tests.
	@$(BATS) $(BATS_FLAGS) -r test

test-map: ## go vet and go test in map/ (skipped without Go).
	@if command -v go >/dev/null 2>&1; then \
	  cd map && go vet ./... && go test ./...; \
	else \
	  echo 'test-map: Go is not installed; skipping the checks in map/ (CI runs them).'; \
	fi

check: lint test test-map ## Everything CI runs, locally.

clean: ## Remove fetched dependencies and scratch output.
	@rm -rf .deps .tmp
