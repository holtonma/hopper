#!/usr/bin/env bats
# next_opening: the next time the deploy window opens, from its boundaries only.

load '../helpers'

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

opening() { # SETTINGS-EDIT LOCAL-TIME -> next opening, local
  bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; . "$1/lib/hopper/cmd_depart.sh"
    s="$(jq -c "$2" "$3")"
    at="$(epoch_at "$4" America/New_York)"
    o="$(next_opening "$s" "$at")"
    [ -z "$o" ] || date_at "$o" America/New_York "%a %Y-%m-%d %H:%M"' _ "$REPO_ROOT" "$1" "$EXAMPLE" "$2"
}

@test "next_opening: now when open; tomorrow morning; Monday after a weekend" {
  run opening '.windows.blackouts = []' '2026-12-09 10:00' # a Wednesday
  assert_output 'Wed 2026-12-09 10:00'
  run opening '.windows.blackouts = []' '2026-12-09 21:00'
  assert_output 'Thu 2026-12-10 08:00'
  run opening '.windows.blackouts = []' '2026-12-11 21:00'
  assert_output 'Mon 2026-12-14 08:00'
}

@test "next_opening: after a blackout, at its end when that is inside a window; quickly" {
  local s e
  s="$(date +%s)"
  run opening '.windows.blackouts = [{"from": "2026-12-09T00:00", "to": "2026-12-11T12:30"}]' '2026-12-09 10:00'
  assert_output 'Fri 2026-12-11 12:30'
  e="$(date +%s)"
  # Trying every minute of those two days would take minutes; a busy machine doesn't.
  [ $((e - s)) -le 30 ] || false
}

@test "next_opening: nothing within 8 days prints nothing" {
  run opening '.windows.blackouts = [{"from": "2026-12-01T00:00", "to": "2027-01-30T00:00"}]' '2026-12-09 10:00'
  assert_output ''
}

@test "epoch_at: whole minutes, the same every call (regression: BSD date filled in the seconds)" {
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; . "$1/lib/hopper/cmd_depart.sh"
    a="$(epoch_at "2026-12-11 15:00" America/New_York)"; sleep 1.1
    b="$(epoch_at "2026-12-11 15:00" America/New_York)"
    [ "$a" = "$b" ] && [ $((a % 60)) -eq 0 ] && echo "$a"' _ "$REPO_ROOT"
  assert_success
  assert_output 1797019200
}
