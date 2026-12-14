#!/usr/bin/env bats
# hopper hold: items that wait for other items, how they are listed, and how they come back
# to Todo when the last of those ships.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  answer HopperLaneItems '{"data":{"nodes":[]}}'
  answer issue-view '{"state": "OPEN", "comments": []}'
}

# The variables of each call to a GraphQL operation, one line per call.
vars() { # OP
  awk -v op="arg=query=$1" '
    /^--- call/ { if (on) print line; on = 0; line = ""; next }
    $0 == op { on = 1; next }
    on && /^arg=(issue|blocker|item|field|option)=/ { sub(/^arg=/, ""); line = line (line == "" ? "" : " ") $0 }
    END { if (on) print line }' "$MOCK_GH_LOG"
}
no_writes() {
  run grep -E '^arg=query=Hopper(Block|Unblock|Set|Clear|Move)|^arg=comment$' "$MOCK_GH_LOG"
  assert_failure 1
}
comments() { grep -A1 '^arg=--body$' "$MOCK_GH_LOG" | sed -n 's/^arg=\(No longer\)/\1/p'; }
# A HopperLaneItems answer: REF with one comment BODY.
commented() { # REF BODY
  answer HopperLaneItems "$(jq -nc --arg id "C_$1" --arg b "$2" \
    '{data: {nodes: [{id: $id, comments: {nodes: [{body: $b, createdAt: "2026-12-12T10:00:00Z"}]}}]}}')"
}

# ---- hold ------------------------------------------------------------------------------

@test "hold: links, then Todo; the queue isn't touched and the owner isn't told" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Needs you", "queue": 3},
    {"id": "I2", "ref": "o/app#2"}, {"id": "I3", "ref": "o/web#3", "status": "In review"}]'
  run "$HOPPER" hold 1 --until 2 o/web#3
  assert_success
  assert_output 'o/app#1: Waiting for #2, o/web#3 (back to Todo by itself after that)'
  assert_equal "$(vars HopperBlock)" "issue=C_o/app#1 blocker=C_o/app#2
issue=C_o/app#1 blocker=C_o/web#3"
  assert_equal "$(vars HopperSetOption)" "item=I1 field=F_ST option=o_todo"
  assert_equal "$(count_op HopperSetNumber)$(count_op HopperClear)" 00
  [ ! -e "$XDG_STATE_HOME/hopper/events.jsonl" ]
}

@test "hold again: only the new link is added, whatever the casing, and Todo isn't written again" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo", "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I2", "ref": "o/app#2"}, {"id": "I3", "ref": "o/app#3"}]'
  run "$HOPPER" hold O/APP#1 --until O/App#2 3 o/APP#3
  assert_success
  assert_output 'o/app#1: Waiting for #2, #3 (back to Todo by itself after that)'
  assert_equal "$(vars HopperBlock)" "issue=C_o/app#1 blocker=C_o/app#3"
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "hold refuses, before any write: itself, done items, pull requests, unknown items" {
  with_project '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app#2"},
    {"id": "I3", "ref": "o/app#3", "state": "CLOSED"}, {"id": "I4", "ref": "o/app#4", "kind": "pr"},
    {"id": "I5", "ref": "o/app#5", "status": "Done"}]'
  run "$HOPPER" hold 1 --until 2 O/APP#1
  assert_failure 2
  assert_output --partial "o/app#1 can't wait for itself."
  run "$HOPPER" hold 1 --until 2 3
  assert_failure 1
  assert_output --partial 'o/app#3 is already done, so there is nothing to wait for.'
  run "$HOPPER" hold 1 --until 5
  assert_failure 1
  run "$HOPPER" hold 3 --until 1
  assert_failure 1
  assert_output --partial "o/app#3 is already done, so it can't wait."
  run "$HOPPER" hold 1 --until 4
  assert_failure 1
  assert_output --partial 'o/app#4 is a pull request'
  run "$HOPPER" hold 4 --until 1
  assert_failure 1
  assert_output --partial 'o/app#4 is a pull request'
  run "$HOPPER" hold 1 --until 2 99
  assert_failure 1
  assert_output --partial 'o/app#99 is not in the Hopper project'
  no_writes
}

@test "hold refuses a circle: direct, through others, and beside a loop that is already there" {
  with_project '[{"id": "I1", "ref": "o/app#1"},
    {"id": "I2", "ref": "o/app#2", "blocked_by": [{"ref": "o/app#1"}]},
    {"id": "I3", "ref": "o/app#3", "status": "In Progress", "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I4", "ref": "o/app#4", "blocked_by": [{"ref": "o/app#5"}]},
    {"id": "I5", "ref": "o/app#5", "blocked_by": [{"ref": "o/app#4"}, {"ref": "o/app#6", "state": "CLOSED"}]}]'
  run "$HOPPER" hold 1 --until 2
  assert_failure 1
  assert_output --partial "o/app#1 can't wait for o/app#2: o/app#2 already waits for o/app#1"
  run "$HOPPER" hold 1 --until 3
  assert_failure 1
  assert_output --partial "o/app#3 already waits for o/app#1 (directly or through others)."
  no_writes
  run "$HOPPER" hold 1 --until 4
  assert_success
}

@test "hold: usage" {
  local args
  for args in "" "1" "1 --until" "--until 2" "1 --clear --until 2" "1 2 --until 3" "1 --nope"; do
    # shellcheck disable=SC2086 # split on purpose
    run "$HOPPER" hold $args
    assert_failure 2
  done
  run "$HOPPER" status 1 waiting
  assert_failure 2
  assert_output --partial 'use hopper hold REF --until REF2'
  assert_equal "$(count_op HopperProject)" 0
}

@test "hold: a link that fails leaves the Status alone" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Needs you"}, {"id": "I2", "ref": "o/app#2"}]'
  answer_exit HopperBlock 1 'no access'
  run "$HOPPER" hold 1 --until 2
  assert_failure 1
  assert_output --partial "couldn't link o/app#1 to o/app#2 on GitHub, so its Status wasn't changed. Run hopper hold again to finish."
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "hold --clear removes the open links; status todo says it still waits" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo",
      "blocked_by": [{"ref": "o/app#2", "state": "CLOSED"}, {"ref": "o/app#3"}, {"ref": "o/web#4"}]},
    {"id": "I2", "ref": "o/app#2"}]'
  run "$HOPPER" status 1 todo
  assert_success
  assert_output 'o/app#1: Todo (still waiting for #3, o/web#4; hopper hold o/app#1 --clear ends that)'
  run "$HOPPER" hold 1 --clear
  assert_success
  assert_output 'o/app#1: no longer waiting (Todo)'
  assert_equal "$(vars HopperUnblock)" "issue=C_o/app#1 blocker=C_o/app#3
issue=C_o/app#1 blocker=C_o/web#4"
  run "$HOPPER" hold 2 --clear
  assert_success
  assert_output "o/app#2 isn't waiting for anything."
}

# ---- how it is shown -------------------------------------------------------------------

@test "a waiting item is listed as Waiting for #N, in its place, and never offered" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "title": "One", "priority": "P1", "queue": 1,
     "blocked_by": [{"ref": "o/app#8", "state": "CLOSED"}, {"ref": "o/app#3"}, {"ref": "o/web#4"}, null]},
    {"id": "I2", "ref": "o/app#2", "title": "Two", "status": "Todo", "queue": 2,
     "blocked_by": [{"ref": "o/app#8", "state": "CLOSED"}]},
    {"id": "I3", "ref": "o/app#3", "title": "Three", "status": "In Progress", "blocked_by": [{"ref": "o/web#4"}]}]'
  run --separate-stderr "$HOPPER" queue
  assert_output '1. P1  o/app#1  One  (Waiting for #3, o/web#4)
2. -  o/app#2  Two  (Todo)'
  run --separate-stderr "$HOPPER" list --json
  assert_equal "$(jq -c '[.[] | [.number, .status, .waiting_for]]' <<<"$output")" \
    '[[1,"Waiting",["o/app#3","o/web#4"]],[2,"Todo",[]],[3,"In Progress",[]]]'
  run --separate-stderr "$HOPPER" list --status waiting --json
  assert_equal "$(jq -c '[.[].number]' <<<"$output")" '[1]'
  run --separate-stderr "$HOPPER" next --json
  assert_equal "$(jq -r .ref <<<"$output")" o/app#2
  run --separate-stderr "$HOPPER" lane next o/app --json
  assert_equal "$(jq -r .ref <<<"$output")" o/app#2
  answer issue-view '{"title": "One", "state": "OPEN", "comments": [], "labels": [], "url": "u"}'
  run "$HOPPER" brief 1
  assert_output --partial 'Status: Waiting for #3, o/web#4'
}

# ---- release ---------------------------------------------------------------------------

@test "shipped: the last of two lets the item go, with one comment and no board write for it" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo", "queue": 5,
      "blocked_by": [{"ref": "o/app#10"}, {"ref": "o/app#9", "state": "CLOSED"}]},
    {"id": "I10", "ref": "o/app#10", "status": "In review"}]'
  run "$HOPPER" shipped O/APP#10
  assert_success
  assert_line 'o/app#1: no longer waiting, back to Todo'
  assert_equal "$(comments)" 'No longer waiting: o/app#9 and o/app#10 shipped.'
  assert_equal "$(vars HopperSetOption)" "item=I10 field=F_ST option=o_done"
  assert_equal "$(count_op HopperSetNumber)$(count_op HopperClear)" 00
}

@test "shipped: with another one still open, or an item that isn't Todo, nothing is said" {
  with_project '[{"id": "I1", "ref": "o/app#1", "blocked_by": [{"ref": "o/app#2"}, {"ref": "o/app#3"}]},
    {"id": "I4", "ref": "o/app#4", "status": "Needs you", "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I5", "ref": "o/app#5", "archived": true, "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I2", "ref": "o/app#2"}]'
  run "$HOPPER" shipped 2
  assert_success
  refute_output --partial 'no longer waiting'
  assert_equal "$(comments)" ""
}

@test "shipped: the board is read again, so two that closed together are both seen" {
  local rest='{"id": "I2", "ref": "o/app#2"}, {"id": "I3", "ref": "o/app#3"}]'
  answer HopperProject.1 "$(project_page '[{"id": "I1", "ref": "o/app#1",
    "blocked_by": [{"ref": "o/app#2"}, {"ref": "o/app#3"}]}, '"$rest")"
  with_project '[{"id": "I1", "ref": "o/app#1",
    "blocked_by": [{"ref": "o/app#2", "state": "CLOSED"}, {"ref": "o/app#3", "state": "CLOSED"}]}, '"$rest"
  run "$HOPPER" shipped 2
  assert_success
  assert_equal "$(comments)" 'No longer waiting: o/app#2 and o/app#3 shipped.'
  # The other one, or a rerun: the comment is there already.
  commented o/app#1 $'No longer waiting: o/app#2 and o/app#3 shipped.\r\n'
  : >"$MOCK_GH_LOG"
  run "$HOPPER" shipped 3
  assert_success
  assert_equal "$(comments)" ""
}

@test "shipped: the comments on what waited can be longer than an argument may be (#154)" {
  with_project '[{"id": "I1", "ref": "o/app#1", "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I3", "ref": "o/app#3", "blocked_by": [{"ref": "o/app#2"}]}, {"id": "I2", "ref": "o/app#2"}]'
  # More than macOS takes for all arguments together, and Linux for one. #3 has its comment already.
  jq -nc '{data: {nodes: [
    {id: "C_o/app#1", comments: {nodes: [range(20) | {body: ("x" * 60000), createdAt: "2026-12-12T10:00:00Z"}]}},
    {id: "C_o/app#3", comments: {nodes: [{body: "No longer waiting: o/app#2 shipped.", createdAt: "2026-12-12T10:00:00Z"}]}}]}}' \
    >"$MOCK_GH_DIR/HopperLaneItems.out"
  run --separate-stderr "$HOPPER" shipped 2
  assert_success
  assert_equal "$stderr" ''
  assert_line 'o/app#1: no longer waiting, back to Todo'
  assert_equal "$(comments)" 'No longer waiting: o/app#2 shipped.'
}

@test "shipped: a release that can't be noted is a warning, not a failure" {
  with_project '[{"id": "I1", "ref": "o/app#1", "blocked_by": [{"ref": "o/app#2"}]},
    {"id": "I2", "ref": "o/app#2", "state": "CLOSED", "status": "Done"}]'
  answer issue-view '{"state": "CLOSED", "comments": [{"body": "Shipped."}]}'
  answer_exit issue-comment 1
  run --separate-stderr "$HOPPER" shipped 2
  assert_success
  assert_output 'o/app#2: already shipped (Done, closed, shipping comment found)'
  [[ "$stderr" == *"waited for o/app#2"* ]] || false
  rm "$MOCK_GH_DIR/issue-comment.exit"
  answer HopperLaneItems '{"data":{}}'
  run --separate-stderr "$HOPPER" shipped 2
  assert_success
  [[ "$stderr" == *"waited for o/app#2"* ]] || false
}

@test "lane next: the release comment isn't an owner answer, and doesn't hide a bump" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo", "blocked_by": [{"ref": "o/app#2", "state": "CLOSED"}]}]'
  answer HopperLaneItems '{"data":{"nodes":[{"id": "C_o/app#1", "comments": {"nodes": [
    {"body": "Duet prep:\nVerdict: ready-for-claude"}, {"body": "Train bump: t-3"},
    {"body": "No longer waiting: o/app#2 shipped."}]}}]}}'
  run --separate-stderr "$HOPPER" lane next o/app --json
  assert_success
  assert_equal "$(jq -c '[.why, .bump.body, .owner_answers]' <<<"$output")" '["bump","Train bump: t-3",[]]'
}
