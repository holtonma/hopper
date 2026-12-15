#!/usr/bin/env bats
# The lane lock and the board lock in one process (#179). What each guards is tested with the
# commands that take it, in test/integration/lane.bats and edit.bats.

# The commands are single-quoted on purpose.
# shellcheck disable=SC2016

load '../helpers'

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  export LANE OLD BOARD
  LANE="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  OLD="$XDG_STATE_HOME/hopper/lanes/o/app.lock" # where the lane lock was before
  BOARD="$XDG_STATE_HOME/hopper/board.lock"
}

# Run COMMANDS in a process of their own that has the locks. held prints how many of the three
# folders have its mark.
with_locks() { # COMMANDS
  run /bin/bash -uc '
    . "$REPO_ROOT/lib/hopper/common.sh"
    . "$REPO_ROOT/lib/hopper/cmd_lane.sh"
    held() { ls "$LANE" "$OLD" "$BOARD" 2>/dev/null | grep -cx "pid.$$"; }
    '"$1"
}

none_left() {
  [ ! -e "$LANE" ] && [ ! -e "$OLD" ] && [ ! -e "$BOARD" ]
}

@test "locks: the lane lock, then the board lock; the exit lets go of both" {
  with_locks 'lane_lock O/App; board_lock; held; exit 7'
  assert_failure 7
  assert_output 3
  none_left
}

@test "locks: a signal lets go of both" {
  with_locks 'lane_lock o/app; board_lock; held; kill -TERM $$; sleep 5'
  assert_failure 143
  assert_output 3
  none_left
}

@test "locks: the board lock first is refused, so two commands can't wait for each other" {
  with_locks 'board_lock; lane_lock o/app; echo went on'
  assert_failure 1
  assert_output --partial 'took the board lock before the lane lock'
  refute_output --partial 'went on'
  none_left
  with_locks 'board_lock; board_unlock; lane_lock o/app; echo went on'
  assert_success
  assert_output 'went on'
}

@test "locks: letting go of a lock never asked for does nothing" {
  with_locks 'locks_release; echo fine'
  assert_success
  assert_output fine
}

# A train changes statuses in subshells, where $$ is the train's pid.
@test "locks: a subshell that outlives its hopper keeps its lock until it ends" {
  local train
  export AT="$BATS_TEST_TMPDIR/at"
  mkdir "$AT"
  /bin/bash -uc '
    . "$REPO_ROOT/lib/hopper/common.sh"
    . "$REPO_ROOT/lib/hopper/cmd_lane.sh"
    (
      lane_lock o/app
      : >"$AT/locked"
      for _ in {1..300}; do
        [ ! -e "$AT/go" ] || break
        sleep 0.1
      done
      lane_unlock
      : >"$AT/ended"
    )
    echo not reached' 3>&- &
  train=$!
  wait_for_file "$AT/locked"
  kill -KILL "$train"
  wait "$train" || true
  HOPPER_LANE_LOCK_WAIT=0 with_locks 'lane_lock o/app; echo went on'
  assert_failure 1
  assert_output --partial 'another hopper command is holding the lock for o/app'
  : >"$AT/go"
  wait_for_file "$AT/ended"
  none_left
  with_locks 'lane_lock o/app; echo went on'
  assert_success
}

# ---- the lane lock's old folder: for a hopper started before the lock moved ----------------

@test "locks: the lane lock waits for a holder in the old folder, with a repo's records there or not" {
  local rec
  export HOPPER_LANE_TRACE="$BATS_TEST_TMPDIR/trace"
  export HOPPER_LANE_LOCK_WAIT=0
  dead_pid
  for rec in "" 7.json; do
    mkdir -p "$OLD"
    : >"$OLD/pid.$$"
    [ -z "$rec" ] || echo '{}' >"$OLD/$rec"
    : >"$HOPPER_LANE_TRACE"
    with_locks 'lane_lock o/app; echo went on'
    assert_failure 1
    assert_output --partial 'another hopper command is holding the lock for o/app'
    refute_output --partial 'went on'
    [ ! -e "$LANE" ]
    [ -e "$OLD/pid.$$" ]
    # It never had the whole lock, so it traces no release.
    assert_equal "$(cut -d ' ' -f 3- "$HOPPER_LANE_TRACE")" gave-up
    # A dead holder's mark is cleared, and nothing else.
    mv "$OLD/pid.$$" "$OLD/pid.$DEAD_PID"
    with_locks 'lane_lock o/app; held'
    assert_success
    assert_output 2
    assert_equal "$(ls "$OLD" 2>/dev/null)" "$rec"
  done
}

@test "locks: a hopper from before the lock moved can't take it while another has it" {
  with_locks 'lane_lock o/app
    /bin/bash -uc ". \"\$REPO_ROOT/lib/hopper/common.sh\"; lock_take \"\$OLD\" 1; echo \$?"
    held'
  assert_success
  assert_output '1
2'
}

@test "locks: the old folder going away before the mark is written is tried again" {
  local bin="$BATS_TEST_TMPDIR/vanishing"
  export GONE="$BATS_TEST_TMPDIR/gone"
  REAL_MKDIR="$(command -v mkdir)"
  export REAL_MKDIR
  mkdir -p "$bin"
  : >"$GONE"
  # Six times: more than the failures that count as a folder nobody can write in.
  printf '%s\n' '#!/bin/bash' '"$REAL_MKDIR" "$@" || exit' \
    '[ "${!#}" = "$OLD" ] && [ "$(wc -l <"$GONE")" -lt 6 ] || exit 0' \
    'echo >>"$GONE"; rmdir "$OLD"' >"$bin/mkdir"
  chmod +x "$bin/mkdir"
  PATH="$bin:$PATH" with_locks 'lane_lock o/app; held'
  assert_success
  assert_output 2
  assert_equal "$(wc -l <"$GONE" | tr -d ' ')" 6
}

@test "locks: an old folder that can't be made is an error, not a lock that is held" {
  mkdir -p "$(dirname "$OLD")"
  : >"$OLD"
  with_locks 'lane_lock o/app; echo went on'
  assert_failure 1
  assert_output "hopper: can't write in $OLD"
  [ ! -e "$LANE" ]
}
