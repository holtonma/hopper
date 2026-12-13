#!/usr/bin/env bats
# Pure helpers from common.sh: refs, config, review IDs.

load '../helpers'

setup() {
  use_temp_home
  # shellcheck source=../../lib/hopper/common.sh
  . "$REPO_ROOT/lib/hopper/common.sh"
  # shellcheck disable=SC2329 # called by parse_ref
  current_repo() { printf 'o/app'; }
}

@test "parse_ref: bare number, #number and owner/repo#number" {
  parse_ref 12
  assert_equal "$REF" "o/app#12"
  parse_ref '#7'
  assert_equal "$REF" "o/app#7"
  parse_ref 'Other-Org/some.repo#3'
  assert_equal "$REF_REPO" "Other-Org/some.repo"
  assert_equal "$REF_NUM" "3"
}

@test "parse_ref: asks for the current repo only once" {
  # shellcheck disable=SC2329 # called by parse_ref
  current_repo() {
    printf 'x\n' >>"$BATS_TEST_TMPDIR/calls"
    printf 'o/app'
  }
  parse_ref 1
  parse_ref 2
  assert_equal "$(wc -l <"$BATS_TEST_TMPDIR/calls" | tr -d ' ')" 1
}

@test "resolve_current_repo and parse_ref share one gh call; none outside a repo" {
  # shellcheck disable=SC2329 # called by resolve_current_repo
  current_repo() {
    printf 'x\n' >>"$BATS_TEST_TMPDIR/calls"
    printf 'o/app'
  }
  resolve_current_repo
  assert_equal "$CURRENT_REPO" o/app
  parse_ref 7
  assert_equal "$REF" o/app#7
  assert_equal "$(wc -l <"$BATS_TEST_TMPDIR/calls" | tr -d ' ')" 1
  # shellcheck disable=SC2329
  current_repo() { return 1; }
  CURRENT_REPO=""
  run resolve_current_repo
  assert_failure 1
}

@test "parse_ref: rejects anything else with exit 2" {
  for bad in '' abc '#' '#0' '012' 'o/app#x' 'o#3' 'o/a/b#3' '/x#3' 'o/app#3#4' 'o/a b#1'; do
    run parse_ref "$bad"
    assert_failure 2
    assert_output --partial 'use 12, #12 or owner/repo#12'
  done
}

@test "parse_ref: a bare number outside a repo says to use owner/repo#N" {
  # shellcheck disable=SC2329 # called by parse_ref
  current_repo() { return 1; }
  run parse_ref 5
  assert_failure 2
  assert_output --partial 'use owner/repo#5'
}

@test "config: get, roots default and list, tilde" {
  run config_get owner
  assert_failure
  run config_roots
  assert_output "$HOME/git"
  write_config 'owner=o' '# comment' 'project=4' 'root=~/src' 'root=/abs/dir' 'owner=o2'
  run config_get owner
  assert_output o2
  run config_roots
  assert_output "$HOME/src
/abs/dir"
}

@test "config_write_project keeps other lines and replaces owner/project" {
  write_config 'owner=old' 'root=~/src' 'project=1' 'checkout.o/app=/x'
  config_write_project new 9
  run cat "$XDG_CONFIG_HOME/hopper/config"
  assert_output 'root=~/src
checkout.o/app=/x
owner=new
project=9'
}

@test "load_project_config: env wins; missing config says run init" {
  run load_project_config
  assert_failure 1
  assert_output --partial 'hopper init'
  write_config owner=o project=3
  HOPPER_PROJECT=8 load_project_config
  assert_equal "$CFG_OWNER" o
  assert_equal "$CFG_PROJECT" 8
}

@test "load_project_config: a non-number project is an error" {
  write_config owner=o project=x
  run load_project_config
  assert_failure 1
  assert_output --partial 'not a number'
}

valid_id() { [[ "$1" =~ ^[a-z0-9-]{8,64}$ ]]; }

@test "review_id: short and odd names" {
  run review_id o/hopper 12
  assert_output hopper-hopper-12
  run review_id o/a 1
  assert_output hopper-a-1
  run review_id O/Some_Weird..Repo- 3 2
  assert_output hopper-some-weird-repo-3-2
  run review_id o/___ 4
  assert_output hopper-repo-4
}

@test "review_id: at the 64-char cap, every K gives a distinct valid ID" {
  long="o/$(printf 'abcdefghij%.0s' 1 2 3 4 5 6 7 8)"
  seen=""
  for n in 1 12345; do
    for k in 1 2 10 20; do
      id="$(review_id "$long" "$n" "$k")"
      valid_id "$id" || fail "invalid: $id (${#id} chars)"
      case " $seen " in *" $id "*) fail "duplicate: $id" ;; esac
      seen="$seen $id"
    done
  done
  run review_id "$long" 7 20
  assert_output --regexp '-7-20$'
}

@test "review_id: a truncation that lands on a dash drops it" {
  # 55 a's then '-b': the cut at 55 chars (64 - 7 - 2) would end in '-'.
  repo="o/$(printf 'a%.0s' $(seq 1 55))-bbbb"
  id="$(review_id "$repo" 1)"
  valid_id "$id" || fail "invalid: $id"
  [[ "$id" != *--* ]] || fail "double dash: $id"
}

@test "review_id: N and K must be positive numbers" {
  run review_id o/a 0
  assert_failure 2
  run review_id o/a 3 x
  assert_failure 2
}

# ---- locks -------------------------------------------------------------------------------

# In its own process, as every contender must be: marks are named by $$.
take() { # DIR TRIES; prints LOCK_HOW
  bash -c '. "$1/lib/hopper/common.sh"; lock_take "$2" "$3" || exit; printf "%s\n" "$LOCK_HOW"; lock_drop "$2"' \
    _ "$REPO_ROOT" "$1" "$2"
}

@test "lock: one at a time when mkdir reports success to everyone (#51)" {
  use_lying_mkdir
  local d="$BATS_TEST_TMPDIR" p pids=()
  for p in 1 2 3 4; do
    bash -c '. "$1/lib/hopper/common.sh"
      for _ in {1..10}; do
        lock_take "$2/l" 300 || exit 1
        (set -C; : >"$2/inside") 2>/dev/null || { echo overlap; exit 1; }
        sleep 0.02
        rm "$2/inside"
        echo round
        lock_drop "$2/l"
      done' _ "$REPO_ROOT" "$d" >"$d/out$p" &
    pids+=($!)
  done
  for p in "${pids[@]}"; do wait "$p"; done
  assert_equal "$(cat "$d"/out* | sort | uniq -c | tr -s ' ')" ' 40 round'
  [ ! -e "$d/l" ]
}

@test "lock: a folder cleared before the mark is written is made again" {
  local l="$BATS_TEST_TMPDIR/l"
  use_pausing_mkdir "$l"
  take "$l" 10 >"$BATS_TEST_TMPDIR/out" &
  local taker=$!
  wait_for_file "$GATE/made"
  rmdir "$l"
  : >"$GATE/go"
  wait "$taker"
  assert_equal "$(cat "$BATS_TEST_TMPDIR/out")" fresh
  [ ! -e "$l" ]
}

@test "lock: a mark left by a dead process with our pid doesn't block us" {
  mkdir "$BATS_TEST_TMPDIR/l"
  run bash -c '. "$1/lib/hopper/common.sh"; : >"$2/pid.$$"; lock_take "$2" 40 && echo "$LOCK_HOW"' \
    _ "$REPO_ROOT" "$BATS_TEST_TMPDIR/l"
  assert_success
  assert_output abandoned
}

@test "lock: a folder that can't be made or written in is 2, not a lock that is held" {
  [ "$(id -u)" -ne 0 ] || skip "root can write anywhere"
  local d="$BATS_TEST_TMPDIR/d" rc=0
  mkdir "$d"
  chmod 500 "$d"
  take "$d/l" 300 || rc=$?
  assert_equal "$rc" 2
  # Also with a lock folder left in it.
  chmod 700 "$d"
  mkdir "$d/l"
  chmod 500 "$d"
  rc=0
  take "$d/l" 300 || rc=$?
  chmod 700 "$d"
  assert_equal "$rc" 2
  # A dead holder's mark that can't be cleared.
  bash -c 'touch "$1/pid.$$"' _ "$d/l"
  chmod 500 "$d/l"
  rc=0
  take "$d/l" 300 || rc=$?
  chmod 700 "$d/l"
  assert_equal "$rc" 2
  # mkdir fails for another reason, such as a full disk.
  mkdir "$BATS_TEST_TMPDIR/bin"
  printf '%s\n' '#!/bin/sh' 'exit 1' >"$BATS_TEST_TMPDIR/bin/mkdir"
  chmod +x "$BATS_TEST_TMPDIR/bin/mkdir"
  rc=0
  PATH="$BATS_TEST_TMPDIR/bin:$PATH" take "$BATS_TEST_TMPDIR/new" 300 || rc=$?
  assert_equal "$rc" 2
}

@test "lock: letting go of a lock we don't have leaves an empty folder alone" {
  mkdir "$BATS_TEST_TMPDIR/l"
  lock_drop "$BATS_TEST_TMPDIR/l"
  [ -d "$BATS_TEST_TMPDIR/l" ]
}
