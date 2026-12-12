#!/usr/bin/env bats
# `make test-map`: the Go checks for map/, skipped when Go isn't installed.
# PATH is one temp folder, so these tests never use the machine's own Go.

load '../helpers'

setup() {
  use_temp_home
  MAKE_BIN="$(command -v make)"
  BIN="$BATS_TEST_TMPDIR/bin"
  GO_LOG="$BATS_TEST_TMPDIR/go.log"
  mkdir -p "$BIN"
  : >"$GO_LOG"
}

fake_go() { # FAILING_SUBCOMMAND (or none)
  cat >"$BIN/go" <<GO
#!/bin/bash
printf '%s|%s\n' "\$(pwd -P)" "\$*" >>"$GO_LOG"
[ "\$1" != "$1" ]
GO
  chmod +x "$BIN/go"
}

make_map() { PATH="$BIN" "$MAKE_BIN" --no-print-directory -C "$REPO_ROOT" "$@"; }

@test "test-map: without Go it says it skipped, and succeeds" {
  run make_map test-map
  assert_success
  assert_output 'test-map: Go is not installed; skipping the checks in map/ (CI runs them).'
}

@test "test-map: with Go it vets, then tests, in map/" {
  fake_go none
  run make_map test-map
  assert_success
  assert_equal "$(cat "$GO_LOG")" "$REPO_ROOT/map|vet ./...
$REPO_ROOT/map|test ./..."
}

@test "test-map: a go vet failure fails make, before the tests" {
  fake_go vet
  run make_map test-map
  assert_failure
  assert_equal "$(cat "$GO_LOG")" "$REPO_ROOT/map|vet ./..."
}

@test "test-map: a go test failure fails make" {
  fake_go test
  run make_map test-map
  assert_failure
  assert_equal "$(grep -c '|test ' "$GO_LOG")" 1
}

@test "make check runs the map checks" {
  run make_map -n check
  assert_success
  assert_output --partial 'go test ./...'
}
