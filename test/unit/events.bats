#!/usr/bin/env bats
# hopper events: the log the conductor and the desk read and push.

load '../helpers'

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  LOG="$XDG_STATE_HOME/hopper/events.jsonl"
}

append() { # KIND REPO REF TEXT [TRAIN] [NOTIFY]
  bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/events.sh"; shift; events_append "$@"' _ "$REPO_ROOT" "$@"
}

@test "events: append, read since a cursor, and the end cursor" {
  run "$HOPPER" events --end
  assert_output 0
  append shipped o/app o/app#900 "train 1 shipped" 20261210-1 true
  append parked o/web o/web#3 "needs a key"
  run "$HOPPER" events --end
  assert_output 2
  run "$HOPPER" events --json
  assert_success
  assert_equal "$(jq -c '[.end, (.events | map([.kind, .repo, .ref, .train, .notify]))]' <<<"$output")" \
    '[2,[["shipped","o/app","o/app#900","20261210-1",true],["parked","o/web","o/web#3",null,null]]]'
  run "$HOPPER" events --since 1 --json
  assert_equal "$(jq -c '[.events[].kind]' <<<"$output")" '["parked"]'
  run "$HOPPER" events --since 2
  assert_failure 3
  run "$HOPPER" events
  assert_line --partial 'shipped  o/app  o/app#900  train 1 shipped'
}

@test "events: --repo and --kind filter; notify false is carried" {
  append shipped o/app "" "a" "" false
  append bumped o/app o/app#2 "b"
  append shipped o/web "" "c"
  run "$HOPPER" events --repo o/app --kind shipped,reverted --json
  assert_equal "$(jq -c '[.events[] | [.text, .notify]]' <<<"$output")" '[["a",false]]'
}

@test "events: further fields come after the standard ones; bad ones are left out with a note (#256)" {
  append bumped o/app o/app#2 b 1 true '{"reason":"conflict","kind":"x","notify":false,"conflict":{"paths":["a b"]}}'
  append parked o/app o/app#2 b "" "" 'not json' 2>/dev/null
  run --separate-stderr append stopped o/app "" c "" "" '[1]'
  assert_success
  assert_equal "$stderr" "hopper: the stopped event is recorded without its further fields, which aren't one JSON object."
  assert_equal "$(jq -c 'del(.time)' "$LOG")" \
    '{"kind":"bumped","repo":"o/app","ref":"o/app#2","text":"b","train":"1","notify":true,"reason":"conflict","conflict":{"paths":["a b"]}}
{"kind":"parked","repo":"o/app","ref":"o/app#2","text":"b","train":null}
{"kind":"stopped","repo":"o/app","ref":null,"text":"c","train":null}'
  run "$HOPPER" lane collisions o/app
  assert_success
  assert_line --partial 'collisions: 1, for 0 times'
}

@test "events: a corrupt line is skipped" {
  append shipped o/app "" "a"
  printf 'not json\n' >>"$LOG"
  append bumped o/app "" "b"
  run "$HOPPER" events --json
  assert_equal "$(jq -c '[.events[].text]' <<<"$output")" '["a","b"]'
}

@test "events: --wait wakes on a new event, and times out with 3" {
  (sleep 1 && append stopped o/app "" "stop") &
  run "$HOPPER" events --since 0 --wait 20 --json
  assert_success
  assert_equal "$(jq -c '[.events[].kind]' <<<"$output")" '["stopped"]'
  run "$HOPPER" events --since 1 --wait 1
  assert_failure 3
}

@test "events: --as desk marks the desk alive; --desk-alive sees fresh and stale" {
  run "$HOPPER" events --desk-alive
  assert_failure 1
  run "$HOPPER" events --as desk
  run "$HOPPER" events --desk-alive
  assert_success
  touch -t 202001010000 "$XDG_STATE_HOME/hopper/desk.alive"
  run "$HOPPER" events --desk-alive
  assert_failure 1
}

@test "events: needs no gh" {
  PATH="$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" events --end
  assert_success
}

@test "events: an append waits for a live writer, and takes over from a dead one (#51)" {
  local holder writer
  use_lying_mkdir
  mkdir -p "$LOG.lock"
  sleep 60 &
  holder=$!
  : >"$LOG.lock/pid.$holder"
  append shipped o/app "" "a" &
  writer=$!
  sleep 1.5
  [ ! -e "$LOG" ]
  kill "$holder"
  wait "$holder" || true # reaped, so kill -0 sees it gone
  wait "$writer"
  assert_equal "$(jq -r .text "$LOG")" a
  [ ! -e "$LOG.lock" ]
}
