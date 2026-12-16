# hopper developer tasks. Run `make help` for the list.
SHELL := /bin/bash
.DEFAULT_GOAL := help

BATS := .deps/bats-core/bin/bats
BATS_FLAGS ?= --print-output-on-failure

.PHONY: help deps hooks lint test test-unit test-integration test-map check changelog clean

help: ## Show this help.
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

deps: ## Fetch pinned test dependencies (bats) into .deps/.
	@scripts/deps

hooks: ## Run lint and unit tests on every commit (sets core.hooksPath).
	@git config core.hooksPath scripts/git-hooks
	@echo "git hooks: scripts/git-hooks (pre-commit runs lint + unit tests)"

lint: ## shellcheck, shfmt, home-path, secret, changelog and no-new-shell checks.
	@scripts/lint

$(BATS):
	@scripts/deps

test-unit: $(BATS) ## Fast unit tests.
	@scripts/test test/unit $(BATS_FLAGS)

test-integration: $(BATS) ## Integration tests (mock gh).
	@scripts/test test/integration $(BATS_FLAGS)

test: $(BATS) ## All tests, several at a time (JOBS=N sets how many; JOBS=1 is one by one).
	@scripts/test test $(BATS_FLAGS)

test-map: ## gofmt, vet, race tests, coverage, staticcheck and govulncheck in map/ and cli/ (skipped without Go).
	@scripts/go-checks

check: lint test test-map ## Everything CI runs, locally.

# As typed, so that make doesn't run what is in it before the script checks it.
ifneq ($(origin VERSION),undefined)
override VERSION := $(value VERSION)
export VERSION
endif
changelog: ## Gather changes/ into CHANGELOG.md for a release (VERSION=X.Y.Z).
	@scripts/changelog release "$${VERSION:-}"

clean: ## Remove fetched dependencies and scratch output.
	@rm -rf .deps .tmp .build .cover.*
