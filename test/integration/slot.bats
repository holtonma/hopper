#!/usr/bin/env bats
# hopper slot: heavy runs take one of the machine's build slots, wait in line when none is free, and a holder
# that dies frees its slot.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
}

teardown() {
  local pid
  for pid in ${KILL_AFTER:-}; do
    kill -9 "$pid" 2>/dev/null || true
  done
}

# Waits up to 30 s until hopper slot status --json says that N wait in line.
wait_for_waiting() { # N
  for _ in {1..300}; do
    [ "$("$HOPPER" slot status --json | jq '.waiting | length')" != "$1" ] || return 0
    sleep 0.1
  done
  printf 'not %s waiting after 30 s\n' "$1" >&2
  return 1
}

@test "slot run runs the command and ends as it did" {
  # shellcheck disable=SC2016 # for the command's shell to expand
  run "$HOPPER" slot run -- sh -c 'echo "out $HOPPER_BUILD_SLOT"; exit 7'
  assert_failure 7
  assert_output "out 1"
  run "$HOPPER" slot run -- echo -h --help
  assert_success
  assert_output "-h --help"
  run "$HOPPER" slot status --json
  assert_success
  assert_equal "$(jq -c '[.limit, .in_use, (.slots | map(.free)), .waiting]' <<<"$output")" '[3,0,[true,true,true],[]]'
}

@test "slot run needs -- and a command" {
  run "$HOPPER" slot run make test
  assert_failure 2
  assert_output --partial "put -- before the command"
  run "$HOPPER" slot run --
  assert_failure 2
  run "$HOPPER" slot
  assert_failure 2
  run "$HOPPER" slot --help
  assert_success
  assert_output --partial "hopper slot run -- COMMAND [ARG...]"
  assert_output --partial "hopper slot status [--json]"
}

@test "with every slot held, the next waits in line, and gets the slot when its holder dies" {
  write_config slots=1
  # shellcheck disable=SC2016 # for the command's shell to expand
  "$HOPPER" slot run -- sh -c 'echo $$ >"$0/a.pid"; exec sleep 300' "$BATS_TEST_TMPDIR" >"$BATS_TEST_TMPDIR/a.out" 2>&1 3>&- &
  local holder=$!
  KILL_AFTER="$holder"
  wait_for_file "$BATS_TEST_TMPDIR/a.pid"
  KILL_AFTER="$holder $(cat "$BATS_TEST_TMPDIR/a.pid")"
  HOPPER_LANE=lane-b "$HOPPER" slot run -- touch "$BATS_TEST_TMPDIR/b.ran" >"$BATS_TEST_TMPDIR/b.out" 2>&1 3>&- &
  local waiter=$!
  KILL_AFTER="$KILL_AFTER $waiter"
  wait_for_waiting 1
  run "$HOPPER" slot status --json
  assert_equal "$(jq -c '[.in_use, (.slots[0].command | startswith("sh -c")), .waiting[0].who, .waiting[0].command]' <<<"$output")" \
    "[1,true,\"lane-b\",\"touch $BATS_TEST_TMPDIR/b.ran\"]"
  run "$HOPPER" slot status
  assert_output --partial "Build slots: 1 of 1 in use, 1 waiting."
  assert_output --partial "  1. lane-b  "
  [ ! -e "$BATS_TEST_TMPDIR/b.ran" ]
  kill -9 "$holder"
  wait "$waiter"
  [ -e "$BATS_TEST_TMPDIR/b.ran" ]
  run cat "$BATS_TEST_TMPDIR/b.out"
  assert_output "hopper: waiting for a build slot: 1 of 1 in use, 0 ahead of you (hopper slot status shows who).
hopper: got build slot 1."
}

@test "a slots setting that isn't a number names the key" {
  write_config slots=abc
  run "$HOPPER" slot status
  assert_failure 1
  assert_output "hopper: slots=abc in $XDG_CONFIG_HOME/hopper/config must be a whole number from 1 to 64; fix it there."
  run "$HOPPER" slot run -- true
  assert_failure 1
}
