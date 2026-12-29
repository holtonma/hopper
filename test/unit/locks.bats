#!/usr/bin/env bats
# The lane lock between hopper's Go program, which takes it for lane next, claim and the status commands,
# and shell code with lock_take (common.sh): an older hopper that still runs, and the trains' own locks,
# which work the same way. The locks themselves are tested in cli/internal/lock and cli/internal/lanes.

# The commands are single-quoted on purpose.
# shellcheck disable=SC2016

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  export LANE OLD AT
  LANE="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  OLD="$XDG_STATE_HOME/hopper/lanes/o/app.lock" # where the lane lock was before
  AT="$BATS_TEST_TMPDIR/at"
  mkdir "$AT"
  answer HopperLaneItems '{"data":{"nodes":[]}}'
  with_project '[{"id": "I1", "ref": "o/app#1", "priority": "P1"}, {"id": "I2", "ref": "o/app#2", "priority": "P2"}]'
}

# Run COMMANDS in a shell of their own that has lock_take.
in_shell() { # COMMANDS
  /bin/bash -uc '. "$REPO_ROOT/lib/hopper/common.sh"; '"$1"
}
lane_next() { run --separate-stderr "$HOPPER" lane next o/app --claim --lane lane-1 --json; }
wait_for_go='for _ in {1..300}; do [ ! -e "$AT/go" ] || break; sleep 0.1; done'

@test "locks: a lane waits for a shell hopper that has the lane lock, in the new folder or the old one" {
  local dir shell
  for dir in "$LANE" "$OLD"; do
    rm -f "$AT"/*
    mkdir -p "${dir%/*}"
    DIR="$dir" in_shell 'lock_take "$DIR" 0 && : >"$AT/locked"; '"$wait_for_go"'; lock_drop "$DIR"' 3>&- &
    shell=$!
    wait_for_file "$AT/locked"
    : >"$MOCK_GH_LOG"
    HOPPER_LANE_LOCK_WAIT=0 lane_next
    assert_failure 4
    assert_output ''
    assert_equal "$stderr" 'hopper: another hopper command is holding the lock for o/app; try again in a minute.'
    assert_equal "$(calls)" ''
    : >"$AT/go"
    lane_next
    assert_success
    assert_equal "$(jq -r .ref <<<"$output")" 'o/app#1'
    wait "$shell"
    [ ! -e "$LANE" ] && [ ! -e "$OLD" ]
  done
}

@test "locks: a shell hopper can't take the lane lock, in the new folder or the old one, while a lane has it" {
  local lane
  cp "$MOCK_GH_DIR/HopperProject.out" "$AT/page"
  # The board is read under the lock.
  echo ': >"$AT/reading"; '"$wait_for_go"'; cat "$AT/page"' >"$MOCK_GH_DIR/HopperProject.sh"
  "$HOPPER" lane next o/app --claim >"$AT/out" 3>&- &
  lane=$!
  wait_for_file "$AT/reading"
  run in_shell 'for dir in "$LANE" "$OLD"; do lock_take "$dir" 0; echo "$?"; done'
  assert_output '1
1'
  : >"$AT/go"
  wait "$lane"
  run in_shell 'for dir in "$LANE" "$OLD"; do lock_take "$dir" 0; echo "$?"; done'
  assert_output '0
0'
}

@test "locks: an item that another lane claims while this one waits for the lock isn't claimed again" {
  local shell lane
  mkdir -p "${LANE%/*}"
  in_shell 'lock_take "$LANE" 0 && : >"$AT/locked"; '"$wait_for_go"'; lock_drop "$LANE"' 3>&- &
  shell=$!
  wait_for_file "$AT/locked"
  # It is the first that a lane would take, as anyone who lists them now sees.
  run "$HOPPER" lane next o/app
  assert_output --partial 'o/app#1'
  export HOPPER_LANE_TRACE="$AT/trace"
  "$HOPPER" lane next o/app --claim --json >"$AT/out" 3>&- &
  lane=$!
  sleep 0.5 # it may wait by now; if not, the test passes all the same
  with_project '[{"id": "I1", "ref": "o/app#1", "priority": "P1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2", "priority": "P2"}]'
  : >"$AT/go"
  wait "$shell"
  wait "$lane"
  assert_equal "$(jq -r .ref "$AT/out")" 'o/app#2'
  assert_equal "$(cut -d ' ' -f 3- "$AT/trace" | sed 's/^lock .*/lock/' | paste -sd ' ' -)" 'lock board-read board-loaded claimed release'
  run ! grep -qx 'arg=item=I1' "$MOCK_GH_LOG"
}

# A train changes statuses in subshells, where $$ is the train's pid.
@test "locks: a subshell that outlives its hopper keeps its lock until it ends" {
  local train
  mkdir -p "${LANE%/*}"
  in_shell '
    (
      lock_take "$LANE" 0
      : >"$AT/locked"
      '"$wait_for_go"'
      lock_drop "$LANE"
      : >"$AT/ended"
    )
    echo not reached' 3>&- &
  train=$!
  wait_for_file "$AT/locked"
  kill -KILL "$train"
  wait "$train" || true
  run in_shell 'lock_take "$LANE" 0; echo "$?"'
  assert_output 1
  HOPPER_LANE_LOCK_WAIT=0 lane_next
  assert_failure 4
  : >"$AT/go"
  wait_for_file "$AT/ended"
  [ ! -e "$LANE" ]
  lane_next
  assert_success
}

@test "no train state edit is given a process substitution: bash 3.2 closes it before the jq runs (#110)" {
  run awk '/^[[:space:]]*#/ { next }
    { line = line $0 }
    /\\$/ { sub(/\\$/, "", line); next }
    { if (line ~ /state_edit/ && index(line, "<(")) print FILENAME ": " line; line = "" }' "$REPO_ROOT"/lib/hopper/*.sh
  assert_success
  assert_output ''
}
