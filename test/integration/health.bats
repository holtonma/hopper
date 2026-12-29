#!/usr/bin/env bats
# hopper health: measures the machine, says what is open, and records one event when a problem starts and one
# when it ends (#360).

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  mkdir -p "$XDG_CONFIG_HOME/hopper"
}

limits() { printf '%s\n' "$@" >"$XDG_CONFIG_HOME/hopper/config"; }

@test "hopper health --json measures this machine and writes nothing" {
  run --separate-stderr "$HOPPER" health --json
  assert_success
  assert_equal "$stderr" ''
  assert_equal "$(jq -c '[(.machine | length > 0), (.disks | length > 0), .limits.load, .limits.io_minutes, .slots.limit, .checked]' <<<"$output")" \
    '[true,true,2,5,3,null]'
  [ ! -e "$XDG_STATE_HOME/hopper" ] || false
  run "$HOPPER" health
  assert_success
  assert_output --partial "The health check has never run here"
  assert_output --partial "Build slots: 0 of 3 in use, 0 waiting."
}

@test "hopper health check records a problem once, and when it ends" {
  limits health.disk_warn=100 health.disk_urgent=0 # every disk with any space used is short of it
  run --separate-stderr "$HOPPER" health check
  assert_success
  assert_output --partial "free on the disk of $HOME"
  run --separate-stderr "$HOPPER" health check
  assert_success
  assert_output ''
  limits health.disk_warn=0.001 health.disk_urgent=0
  run --separate-stderr "$HOPPER" health check
  assert_success
  assert_output --partial "free again on the disk of $HOME"
  assert_equal "$(jq -r '[.kind, .measure, .path] | join(" ")' "$XDG_STATE_HOME/hopper/events.jsonl")" \
    "health disk $HOME
health-cleared disk $HOME"
  # Only its own state and the events log are written.
  assert_equal "$(cd "$XDG_STATE_HOME/hopper" && find . -type f | sort)" './events.jsonl
./health/state.json'
  run "$HOPPER" health --json
  assert_success
  assert_equal "$(jq '.checked != null and (.problems | length) == 0' <<<"$output")" true
}

@test "a bad limit names its key and the file" {
  limits health.io=abc
  run --separate-stderr "$HOPPER" health check
  assert_failure 1
  assert_equal "$stderr" "hopper: health.io=abc in $XDG_CONFIG_HOME/hopper/config must be a percentage above 0 and at most 100; fix it there."
  run --separate-stderr "$HOPPER" health
  assert_failure 1
}

@test "hopper health install prints a systemd timer on Linux and a plist on macOS" {
  local fakes="$BATS_TEST_TMPDIR/fakes"
  mkdir -p "$fakes"
  printf '#!/bin/bash\necho Linux\n' >"$fakes/uname"
  chmod +x "$fakes/uname"
  PATH="$fakes:$PATH" run "$HOPPER" health install
  assert_success
  assert_output --partial "ExecStart=\"$REPO_ROOT/bin/hopper\" health check"
  assert_output --partial 'OnCalendar=*:*:00'
  PATH="$fakes:$PATH" run --separate-stderr "$HOPPER" health uninstall
  assert_failure 3
  printf '#!/bin/bash\necho Darwin\n' >"$fakes/uname"
  PATH="$fakes:$PATH" run "$HOPPER" health install --dry-run
  assert_success
  assert_output --partial '<key>StartInterval</key><integer>60</integer>'
  assert_output --partial "<key>XDG_STATE_HOME</key><string>$XDG_STATE_HOME</string>"
}

@test "hopper health --help and a wrong command" {
  run "$HOPPER" health --help
  assert_success
  assert_line '  hopper health check                           measure once, and record an event when a problem'
  run --separate-stderr "$HOPPER" health now
  assert_failure 2
  assert_equal "$stderr" 'hopper: unknown health command: now (usage: hopper health [--json] | hopper health check | hopper health install [--dry-run] | hopper health uninstall)'
}
