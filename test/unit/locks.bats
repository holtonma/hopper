#!/usr/bin/env bats
# The lane lock and the board lock in one process (#179). What each guards is tested with the
# commands that take it, in test/integration/lane.bats and edit.bats.

# The commands are single-quoted on purpose.
# shellcheck disable=SC2016

load '../helpers'

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  export LANE BOARD
  LANE="$XDG_STATE_HOME/hopper/lanes/o/app.lock"
  BOARD="$XDG_STATE_HOME/hopper/board.lock"
}

# Run COMMANDS in a process of their own that has the locks. held prints how many it has.
with_locks() { # COMMANDS
  run /bin/bash -uc '
    . "$REPO_ROOT/lib/hopper/common.sh"
    . "$REPO_ROOT/lib/hopper/cmd_lane.sh"
    held() { ls "$LANE" "$BOARD" | grep -cx "pid.$$"; }
    '"$1"
}

@test "locks: the lane lock, then the board lock; the exit lets go of both" {
  with_locks 'lane_lock O/App; board_lock; held; exit 7'
  assert_failure 7
  assert_output 2
  [ ! -e "$LANE" ]
  [ ! -e "$BOARD" ]
}

@test "locks: a signal lets go of both" {
  with_locks 'lane_lock o/app; board_lock; held; kill -TERM $$; sleep 5'
  assert_failure 143
  assert_output 2
  [ ! -e "$LANE" ]
  [ ! -e "$BOARD" ]
}

@test "locks: the board lock first is refused, so two commands can't wait for each other" {
  with_locks 'board_lock; lane_lock o/app; echo went on'
  assert_failure 1
  assert_output --partial 'took the board lock before the lane lock'
  refute_output --partial 'went on'
  [ ! -e "$LANE" ]
  [ ! -e "$BOARD" ]
  with_locks 'board_lock; board_unlock; lane_lock o/app; echo went on'
  assert_success
  assert_output 'went on'
}

@test "locks: letting go of a lock never asked for does nothing" {
  with_locks 'locks_release; echo fine'
  assert_success
  assert_output fine
}
