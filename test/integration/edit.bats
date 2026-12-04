#!/usr/bin/env bats
# add, set, move, claim, status, done, queue add/rm/clear: the exact writes sent to gh.

load '../helpers'

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
}

# The variables of every call to a GraphQL operation, one compact line per call:
# "item=I1 field=F_ST option=o_todo" (project and the query itself left out).
writes() { # OP
  awk -v op="arg=query=$1" '
    /^--- call/ { if (on) print line; on = 0; line = ""; next }
    $0 == op { on = 1; next }
    on && /^arg=(item|field|option|number|after|content)=/ {
      sub(/^arg=/, ""); line = line (line == "" ? "" : " ") $0 }
    END { if (on) print line }' "$MOCK_GH_LOG"
}

# ---- add -------------------------------------------------------------------------------

@test "add: a new issue is added as Todo" {
  with_project '[]'
  answer HopperIssueId '{"data":{"repository":{"issue":{"id":"ISSUE_12"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW1"}}}}'
  run "$HOPPER" add 12
  assert_success
  assert_output 'added: o/app#12'
  assert_equal "$(writes HopperAdd)" "content=ISSUE_12"
  assert_equal "$(writes HopperSetOption)" "item=NEW1 field=F_ST option=o_todo"
  grep -q '^arg=number=12$' "$MOCK_GH_LOG"
}

@test "add --priority sets it on new items too" {
  with_project '[]'
  answer HopperIssueId '{"data":{"repository":{"issue":{"id":"ISSUE_3"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW3"}}}}'
  run "$HOPPER" add o/web#3 --priority p1
  assert_success
  assert_output 'added: o/web#3 (priority P1)'
  assert_equal "$(writes HopperSetOption)" "item=NEW3 field=F_ST option=o_todo
item=NEW3 field=F_PRI option=o_p1"
}

@test "add: existing items keep Status and Queue (In progress, Needs you, queued)" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "status": "In Progress"},
    {"id": "I2", "ref": "o/app#2", "status": "Needs you"},
    {"id": "I3", "ref": "o/app#3", "status": "Todo", "queue": 1}
  ]'
  run "$HOPPER" add 1 2 3
  assert_success
  assert_output 'already present: o/app#1
already present: o/app#2
already present: o/app#3'
  assert_equal "$(count_op HopperAdd)" 0
  assert_equal "$(count_op HopperSetOption)" 0
  assert_equal "$(count_op HopperSetNumber)" 0
  assert_equal "$(count_op HopperClear)" 0
}

@test "add --priority on an existing item changes only the priority" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Needs you", "priority": "P3", "queue": 2}]'
  run "$HOPPER" add 1 --priority P0
  assert_success
  assert_output 'already present: o/app#1 (priority P0)'
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_PRI option=o_p0"
}

@test "add: a bad ref fails before anything is written" {
  with_project '[]'
  run "$HOPPER" add 1 nope
  assert_failure 2
  assert_equal "$(count_op HopperProject)" 0
}

@test "add: an issue gh can't find is an error" {
  with_project '[]'
  answer HopperIssueId '{"data":{"repository":{"issue":null}}}'
  run "$HOPPER" add 404
  assert_failure 1
  assert_output --partial "can't find issue o/app#404"
  assert_equal "$(count_op HopperAdd)" 0
}

@test "add --repo --open adds only the open issues not already there" {
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  # gh api --paginate with --jq: one number per line, pull requests already left out.
  answer api-rest '[{"number":1},{"number":2},{"number":3,"pull_request":{}},{"number":5}]'
  answer HopperIssueId '{"data":{"repository":{"issue":{"id":"ISS"}}}}'
  answer HopperAdd.1 '{"data":{"addProjectV2ItemById":{"item":{"id":"N2"}}}}'
  answer HopperAdd.2 '{"data":{"addProjectV2ItemById":{"item":{"id":"N5"}}}}'
  run "$HOPPER" add --repo o/web --open
  assert_success
  assert_output --partial 'added: o/web#2'
  assert_output --partial 'added: o/web#5'
  assert_output --partial '2 added from o/web.'
  assert_equal "$(count_op HopperAdd)" 2
  grep -q '^arg=--paginate$' "$MOCK_GH_LOG"
  grep -q '^arg=repos/o/web/issues?state=open&per_page=100$' "$MOCK_GH_LOG"
}

@test "add: an archived item counts as present; its Status is kept" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress", "archived": true}]'
  run "$HOPPER" add 1
  assert_success
  assert_output --partial 'already present, archived: o/app#1'
  assert_equal "$(count_op HopperAdd)" 0
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "add: --open needs --repo and no refs" {
  run "$HOPPER" add --open
  assert_failure 2
  run "$HOPPER" add 3 --repo o/web --open
  assert_failure 2
  run "$HOPPER" add
  assert_failure 2
}

# ---- set / claim / status --------------------------------------------------------------

@test "set: priority" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" set 1 --priority P2
  assert_success
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_PRI option=o_p2"
  run "$HOPPER" set 1 --priority P9
  assert_failure 2
}

@test "set: an item not in the project says how to add it" {
  with_project '[]'
  run "$HOPPER" set 4 --priority P1
  assert_failure 1
  assert_output --partial 'hopper add o/app#4'
}

@test "claim: In progress (any case on the board) and assigned to me" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" claim 1
  assert_success
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_ST option=o_prog"
  grep -q '^arg=--add-assignee$' "$MOCK_GH_LOG"
  grep -q '^arg=@me$' "$MOCK_GH_LOG"
}

@test "status needs-you --comment posts the question" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" status 1 needs-you --comment 'Which API: v1 or v2?'
  assert_success
  assert_output 'o/app#1: Needs you (commented)'
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_ST option=o_need"
  grep -q '^arg=Which API: v1 or v2?$' "$MOCK_GH_LOG"
}

@test "status: unknown status is a usage error; a missing option says run init" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" status 1 blocked
  assert_failure 2
  with_project '[{"id": "I1", "ref": "o/app#1"}]' "$(jq '(.[] | select(.name == "Status") | .options) |= map(select(.name != "In review"))' <<<"$STD_FIELDS")"
  run "$HOPPER" status 1 in-review
  assert_failure 1
  assert_output --partial 'hopper init'
  assert_equal "$(count_op HopperSetOption)" 0
}

# ---- move ------------------------------------------------------------------------------
BOARD='[
  {"id": "I1", "ref": "o/app#1", "priority": "P1"},
  {"id": "I2", "ref": "o/app#2", "priority": "P1"},
  {"id": "I3", "ref": "o/app#3", "priority": "P2"},
  {"id": "I4", "ref": "o/app#4"}
]'

@test "move --before: after the item above it, and takes its priority" {
  with_project "$BOARD"
  run "$HOPPER" move 3 --before 2
  assert_success
  assert_output 'moved o/app#3 before o/app#2 (priority P1)'
  assert_equal "$(writes HopperMove)" "item=I3 after=I1"
  assert_equal "$(writes HopperSetOption)" "item=I3 field=F_PRI option=o_p1"
}

@test "move --before the first item goes to the top" {
  with_project "$BOARD"
  run "$HOPPER" move 2 --before 1
  assert_success
  assert_equal "$(writes HopperMove)" "item=I2"
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "move --after: right after it; no priority there clears ours" {
  with_project "$BOARD"
  run "$HOPPER" move 1 --after 4
  assert_success
  assert_equal "$(writes HopperMove)" "item=I1 after=I4"
  assert_equal "$(writes HopperClear)" "item=I1 field=F_PRI"
}

@test "move --top keeps the priority" {
  with_project "$BOARD"
  run "$HOPPER" move 4 --top
  assert_success
  assert_equal "$(writes HopperMove)" "item=I4"
  assert_equal "$(count_op HopperSetOption)" 0
  assert_equal "$(count_op HopperClear)" 0
}

@test "move: usage errors" {
  with_project "$BOARD"
  run "$HOPPER" move 1
  assert_failure 2
  run "$HOPPER" move 1 --before 1
  assert_failure 2
  run "$HOPPER" move 1 --top --after 2
  assert_failure 2
  run "$HOPPER" move 1 --before 9
  assert_failure 1
  assert_equal "$(count_op HopperMove)" 0
}

# ---- queue -----------------------------------------------------------------------------

@test "queue add appends in the given order and skips already queued" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "queue": 1},
    {"id": "I2", "ref": "o/app#2"},
    {"id": "I3", "ref": "o/app#3"}
  ]'
  run "$HOPPER" queue add 3 1 2
  assert_success
  assert_output 'queued: o/app#3 (at 2)
already queued: o/app#1 (at 1)
queued: o/app#2 (at 3)'
  assert_equal "$(writes HopperSetNumber)" "item=I3 field=F_Q number=2
item=I2 field=F_Q number=3"
}

@test "queue add: one unknown ref means nothing is queued" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" queue add 1 9
  assert_failure 1
  assert_equal "$(count_op HopperSetNumber)" 0
}

@test "queue rm clears and renumbers the rest" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "queue": 1},
    {"id": "I2", "ref": "o/app#2", "queue": 2},
    {"id": "I3", "ref": "o/app#3", "queue": 3},
    {"id": "I4", "ref": "o/app#4", "queue": 4}
  ]'
  run "$HOPPER" queue rm 2
  assert_success
  assert_equal "$(writes HopperClear)" "item=I2 field=F_Q"
  assert_equal "$(writes HopperSetNumber)" "item=I3 field=F_Q number=2
item=I4 field=F_Q number=3"
}

@test "queue rm of an unqueued item writes nothing" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" queue rm 1
  assert_success
  assert_output 'not queued: o/app#1'
  assert_equal "$(count_op HopperClear)" 0
}

@test "queue clear" {
  with_project '[{"id": "I1", "ref": "o/app#1", "queue": 2}, {"id": "I2", "ref": "o/app#2", "queue": 1}]'
  run "$HOPPER" queue clear
  assert_success
  assert_equal "$(writes HopperClear)" "item=I2 field=F_Q
item=I1 field=F_Q"
}

# ---- done ------------------------------------------------------------------------------

@test "done --pr: In review, off the queue, PR noted" {
  with_project '[{"id": "I1", "ref": "o/app#1", "queue": 1}, {"id": "I2", "ref": "o/app#2", "queue": 2}]'
  run "$HOPPER" "done" 1 --pr 34
  assert_success
  assert_output 'o/app#1: In review, PR o/app#34'
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_ST option=o_rev"
  assert_equal "$(writes HopperClear)" "item=I1 field=F_Q"
  assert_equal "$(writes HopperSetNumber)" "item=I2 field=F_Q number=1"
  grep -q '^arg=Implemented in o/app#34.$' "$MOCK_GH_LOG"
}

@test "done: a PR URL, no queue to touch" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" "done" 1 --pr https://github.com/o/app/pull/7
  assert_success
  assert_equal "$(count_op HopperClear)" 0
  grep -q '^arg=Implemented in https://github.com/o/app/pull/7.$' "$MOCK_GH_LOG"
  run "$HOPPER" "done" 1 --pr 'x y'
  assert_failure 2
}
