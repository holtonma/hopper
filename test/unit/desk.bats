#!/usr/bin/env bats
# hopper desk note and cursor: what a desk session keeps on disk for the next one.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  DESK="$XDG_STATE_HOME/hopper/desk"
  cd "$HOME" || return 1
}

desk() { run --separate-stderr "$HOPPER" desk "$@"; }
texts() { jq -c '[.notes[] | [.n, .text]]' "$DESK/notes.json"; }
events() { # COUNT
  local i
  mkdir -p "$XDG_STATE_HOME/hopper"
  for ((i = 0; i < $1; i++)); do printf '{"kind":"parked"}\n'; done >"$XDG_STATE_HOME/hopper/events.jsonl"
}

@test "desk note: numbers each note, --done drops one, and a number is never used again" {
  desk note 'ship #5 before #6'
  assert_success
  assert_output 'note 1: ship #5 before #6'
  desk note second
  desk note --done 2
  assert_success
  assert_output 'dropped note 2'
  desk note third
  assert_equal "$(texts)" '[[1,"ship #5 before #6"],[3,"third"]]'
  jq -e '.notes[0].at | fromdateiso8601' "$DESK/notes.json"
  desk note --done 2
  assert_failure 3
  assert_equal "$(texts)" '[[1,"ship #5 before #6"],[3,"third"]]'
}

@test "desk note: one line, 500 characters at most, never empty" {
  desk note $'two\nlines\tand\e[31m color '
  assert_success
  assert_equal "$(texts)" '[[1,"two lines and [31m color"]]'
  desk note "$(printf 'é%.0s' {1..500})"
  assert_success
  desk note "$(printf 'x%.0s' {1..501})"
  assert_failure 2
  desk note $' \n '
  assert_failure 2
  desk note
  assert_failure 2
  desk note two texts
  assert_failure 2
  desk note --done 0
  assert_failure 2
  assert_equal "$(jq '.notes | length' "$DESK/notes.json")" 2
}

@test "desk note: a text that says --help or starts with - is a note; note --help is help" {
  desk note 'see hopper desk --help for it'
  assert_success
  desk note -- -h
  assert_success
  desk note -- --done
  assert_success
  assert_equal "$(texts)" '[[1,"see hopper desk --help for it"],[2,"-h"],[3,"--done"]]'
  desk note -x
  assert_failure 2
  [[ "$stderr" == *'put -- before'* ]] || false
  desk note --help
  assert_success
  assert_output --partial 'hopper desk note "TEXT"'
  assert_equal "$(jq '.notes | length' "$DESK/notes.json")" 3
}

@test "desk note: a damaged file is named and left as it is" {
  mkdir -p "$DESK"
  printf '{"next": 2, "notes": [{"n": "1"}]}\n' >"$DESK/notes.json"
  desk note more
  assert_failure 1
  [[ "$stderr" == *"$DESK/notes.json are damaged"* ]] || false
  assert_equal "$(cat "$DESK/notes.json")" '{"next": 2, "notes": [{"n": "1"}]}'
}

@test "desk note: a number used twice, or a next number that is in use, is damage, and nothing is written (#154)" {
  local bad a='"at":"x","text":"a"'
  mkdir -p "$DESK"
  for bad in "{\"next\":2,\"notes\":[{\"n\":1,$a},{\"n\":1,$a}]}" "{\"next\":1,\"notes\":[{\"n\":1,$a}]}" \
    "{\"next\":2,\"notes\":[{\"n\":1,$a},{\"n\":3,$a}]}" "{\"next\":2,\"notes\":[{\"n\":0,$a},{\"n\":1,$a}]}" \
    "{\"next\":3,\"notes\":[{\"n\":1,$a},{\"n\":1.5,$a}]}" "{\"next\":2,\"notes\":[{\"n\":-1,$a},{\"n\":1,$a}]}" \
    "{\"next\":2.5,\"notes\":[{\"n\":1,$a}]}" '{"next":0,"notes":[]}' \
    "{\"next\":2,\"notes\":[{\"n\":1,$a}]} {\"next\":2,\"notes\":[{\"n\":1,$a}]}"; do
    printf '%s\n' "$bad" >"$DESK/notes.json"
    desk note more
    assert_failure 1
    [[ "$stderr" == *"$DESK/notes.json are damaged"* ]] || {
      echo "taken as good: $bad"; return 1
    }
    desk note --done 1
    assert_failure 1
    [[ "$stderr" == *"$DESK/notes.json are damaged"* ]] || {
      echo "taken as good: $bad"; return 1
    }
    assert_equal "$(cat "$DESK/notes.json")" "$bad"
  done
}

@test "desk note: after the last number no note is added, and the last one can still be dropped (#154)" {
  mkdir -p "$DESK"
  printf '{"next":999999999,"notes":[]}\n' >"$DESK/notes.json"
  desk note last
  assert_success
  assert_output 'note 999999999: last'
  desk note more
  assert_failure 1
  [[ "$stderr" == *'have used every number'* ]] || false
  desk note --done 999999999
  assert_success
  assert_equal "$(texts)" '[]'
}

@test "desk note: notes written at the same time are all kept" {
  local i pids=()
  for i in 1 2 3 4; do
    "$HOPPER" desk note "note $i" >/dev/null 3>&- &
    pids+=("$!")
  done
  for i in "${pids[@]}"; do wait "$i"; done
  assert_equal "$(jq -c '[(.notes | map(.n) | sort), (.notes | map(.text) | sort), .next]' "$DESK/notes.json")" \
    '[[1,2,3,4],["note 1","note 2","note 3","note 4"],5]'
}

@test "desk cursor: saves and prints it, and refuses one past the log's end" {
  local bad
  events 3
  desk cursor
  assert_failure 3
  desk cursor 2
  assert_success
  desk cursor
  assert_success
  assert_output 2
  desk cursor 4
  assert_failure 1
  [[ "$stderr" == *'the events log ends at 3'* ]] || false
  for bad in 08 -1 x 1234567890123456789; do
    desk cursor "$bad"
    assert_failure 2
  done
  desk cursor
  assert_output 2
  printf 'junk\n' >"$DESK/cursor"
  desk cursor
  assert_failure 1
  [[ "$stderr" == *"$DESK/cursor is damaged"* ]] || false
  desk cursor 3
  assert_success
}

@test "desk: no subcommand prints its help, an unknown one is a usage error" {
  desk
  assert_success
  assert_output --partial 'hopper desk brief'
  desk nope
  assert_failure 2
}

# desk_machine_json with the functions around it replaced; BROKEN names the one that fails.
machine_json() { # BROKEN
  # shellcheck disable=SC2030,SC2031,SC2034,SC2317,SC2329 # a subshell of its own, whose functions desk_machine_json calls
  (
    . "$REPO_ROOT/lib/hopper/common.sh"
    . "$REPO_ROOT/lib/hopper/cmd_desk.sh"
    cli_ready() { CLI=fake_cli; }
    fake_cli() { printf '[]\n'; }
    enabled_repos() { printf 'o/app\n'; }
    desk_cursor_json() { printf '{}\n'; }
    desk_train_json() { printf '{"repo":"o/app","open_train":{"id":"20261211-1","phase":"ci"}}\n'; }
    desk_lane_records() { printf '[{"repo":"o/app","lane":"a","ref":"o/app#1","claimed_at":"x","block":null}]\n'; }
    desk_panes_json() { printf 'null\n'; }
    desk_reviews() { printf '{"full":false,"list":[]}\n'; }
    desk_item_runs() { printf 'hopper-app-1\n'; }
    state_read() { printf '{"review_id":"train-1"}\n'; }
    case "$1" in
      state_read) state_read() { return 1; } ;;
      desk_item_runs) desk_item_runs() { return 1; } ;;
      desk_lane_records) desk_lane_records() { return 1; } ;;
      enabled_repos) enabled_repos() { return 1; } ;;
      fake_cli) fake_cli() { return 1; } ;;
    esac
    desk_machine_json
  )
}

@test "desk brief: a review lookup that fails is a failure, not a missing review (#98)" {
  run machine_json ''
  assert_success
  assert_equal "$(jq -c '[.lanes[0].review, .conductors[0].review]' <<<"$output")" '[null,null]'
  local broken
  for broken in state_read desk_item_runs desk_lane_records enabled_repos fake_cli; do
    run machine_json "$broken"
    assert_failure 1
    assert_output ''
  done
}
