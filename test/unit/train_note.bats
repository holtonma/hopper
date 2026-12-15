#!/usr/bin/env bats
# What a conductor's fresh context needs (#281): hopper train note, the train lock in train status, and
# the skill.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  APP="$XDG_STATE_HOME/hopper/trains/o/app"
  cd "$HOME" || return 1
}

teardown() {
  [ -z "${HOLDER:-}" ] || kill "$HOLDER" 2>/dev/null || true
}

note() { run --separate-stderr "$HOPPER" train note "$@"; }
working() { "$HOPPER" train status o/app --json | jq -c '.[0] | [has("working"), .working]'; }

@test "train note: adds, lists and drops a repo's notes, apart from the desk's (#281)" {
  mkdir -p "$APP"
  note o/app
  assert_failure 3
  note O/App 'keep #12 with #14'
  assert_success
  assert_output 'note 1: keep #12 with #14'
  note o/app 'say --help first'
  assert_output 'note 2: say --help first'
  # As a fresh context reads them.
  note o/app
  assert_success
  [[ "$output" == '1. keep #12 with #14 (20'*'2. say --help first (20'* ]] || false
  [ ! -e "$XDG_STATE_HOME/hopper/desk/notes.json" ] || false
  note o/app --done 1
  assert_output 'dropped note 1'
  note o/app
  [[ "$output" == '2. say --help first (20'* && "$output" != *'keep #12'* ]] || false
  note o/app --done 1
  assert_failure 3
  [[ "$stderr" == *'hopper train note o/app lists them'* ]] || false
}

@test "train note: refuses no repo, one without trains, and damaged notes (#281)" {
  note
  assert_failure 2
  note 'a text'
  assert_failure 2
  note o/app x
  assert_failure 1
  [[ "$stderr" == *'o/app has no trains'* ]] || false
  [ ! -e "$APP" ] || false
  mkdir -p "$APP"
  note o/app --drop 1
  assert_failure 2
  [[ "$stderr" == *'unknown option for train note: --drop'* ]] || false
  printf '{' >"$APP/notes.json"
  note o/app
  assert_failure 1
  [[ "$stderr" == *'are damaged'* ]] || false
  note o/app x
  assert_failure 1
  assert_equal "$(cat "$APP/notes.json")" '{'
  note --help
  assert_success
  [[ "$output" == *'hopper train note OWNER/REPO'* ]] || false
}

@test "train status --json: working is who holds the train lock, also a live mark without a note (#281)" {
  local mark
  mkdir -p "$APP/train.lock"
  assert_equal "$(working)" '[true,null]'
  sleep 300 3>&- &
  HOLDER=$!
  mark="$APP/train.lock/pid.$HOLDER"
  : >"$mark"
  assert_equal "$(working)" "[true,{\"doing\":null,\"pid\":$HOLDER}]"
  # shellcheck disable=SC2016 # for the inner bash
  jq -cn --argjson pid "$HOLDER" \
    --arg proc "$(bash -c '. "$1/lib/hopper/cmd_depart.sh"; proc_id "$2"' _ "$REPO_ROOT" "$HOLDER")" \
    '{pid: $pid, proc: $proc, doing: "depart", train: "20261215-1", command: false}' >"$mark"
  assert_equal "$(working)" "[true,{\"doing\":\"depart\",\"pid\":$HOLDER}]"
  kill "$HOLDER"
  wait "$HOLDER" || true
  HOLDER=""
  assert_equal "$(working)" '[true,null]'
}

@test "skills: the conductor asks for a fresh context after each way a train ends, and starts from the notes (#281)" {
  local skill="$REPO_ROOT/plugin/skills/conductor/SKILL.md" start fresh wait
  start="$(sed -n '/^## Start/,/^## The loop/p' "$skill" | tr -s ' \n' ' ')"
  fresh="$(sed -n '/^## A fresh context/,/^## Telling the owner/p' "$skill" | tr -s ' \n' ' ')"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  wait="$(sed -n '/^- \*\*`wait`\*\*/,/^- \*\*`assemble`\*\*/p' "$skill" | tr -s ' \n' ' ')"
  # shellcheck disable=SC2016
  [[ "$start" == *'CURSOR is the number after `--since`'*'`hopper train note OWNER/REPO` lists'*'never overrules a HOLD'* ]] || false
  [[ "$fresh" == *'**shipped**'*'**abandoned**'*'**reverted**'* ]] || false
  [[ "$fresh" == *'hopper wake refresh --repo OWNER/REPO --since <CURSOR>'*'--trains <N>'*'**Exit 0**: end your turn'*'**Any other exit code**: go on'* ]] || false
  [[ "$fresh" == *'The owner writes before the clear'*'hopper wake refresh --cancel'*'save the note before anything else'* ]] || false
  [[ "$wait" == *'--if-large'* ]] || false
  # The line that hopper types has to be the one the skill knows.
  grep -q '"The refresh is off: ' "$REPO_ROOT/cli/internal/wake/refresh.go"
  [[ "$fresh" == *'The refresh is off: '* ]] || false
}
