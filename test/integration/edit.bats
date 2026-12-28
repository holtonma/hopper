#!/usr/bin/env bats
# add, set, move, claim, status, done, queue add/rm/clear: the exact writes sent to gh.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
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
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISSUE_12"}}}}'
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
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISSUE_3"}}}}'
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
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":null}}}'
  run "$HOPPER" add 404
  assert_failure 1
  assert_output --partial "can't find issue or PR o/app#404"
  assert_equal "$(count_op HopperAdd)" 0
}

@test "add --repo --open adds only the open issues not already there" {
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  # gh api --paginate with --jq: one number per line, pull requests already left out.
  answer api-rest '[{"number":1},{"number":2},{"number":3,"pull_request":{}},{"number":5}]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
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

@test "status needs-you: a comment that fails still leaves the event for the desk (#32)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  echo 1 >"$MOCK_GH_DIR/issue-comment.exit"
  run --separate-stderr "$HOPPER" status 1 needs-you --comment 'Which API?'
  assert_failure 1
  [[ "$stderr" == *"set o/app#1 to Needs you, but couldn't post the comment."* ]] || fail "$stderr"
  assert_equal "$(jq -r '"\(.kind) \(.ref) \(.text)"' "${XDG_STATE_HOME:-$HOME/.local/state}/hopper/events.jsonl")" 'parked o/app#1 Which API?'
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

@test "queue add --front puts refs first, moves a queued one, and keeps the rest in order" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "queue": 1},
    {"id": "I2", "ref": "o/app#2", "queue": 2},
    {"id": "I3", "ref": "o/app#3", "queue": 3},
    {"id": "I4", "ref": "o/app#4"}
  ]'
  run "$HOPPER" queue add --front 4 3
  assert_success
  assert_output 'queued first: o/app#4
queued first: o/app#3'
  assert_equal "$(writes HopperSetNumber)" "item=I4 field=F_Q number=1
item=I3 field=F_Q number=2
item=I1 field=F_Q number=3
item=I2 field=F_Q number=4"
}

@test "queue add --front: already first writes nothing" {
  with_project '[{"id": "I1", "ref": "o/app#1", "queue": 1}, {"id": "I2", "ref": "o/app#2", "queue": 2}]'
  run "$HOPPER" queue add --front 1
  assert_success
  assert_equal "$(count_op HopperSetNumber)" 0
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
  assert_output 'o/app#1: In review, PR o/app#34 (the issue stays open until the PR merges or you run hopper shipped o/app#1)'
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

@test "done: an unqueued item leaves the rest of the queue alone" {
  with_project '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app#2", "queue": 4},
    {"id": "I3", "ref": "o/app#3", "queue": 8}]'
  run "$HOPPER" "done" 1
  assert_success
  assert_output "o/app#1: In review (the issue stays open; run hopper shipped o/app#1 when it's live)"
  assert_equal "$(count_op HopperClear)" 0
  assert_equal "$(count_op HopperSetNumber)" 0
}

# ---- closing and reopening (#10) -------------------------------------------------------

# Every call in order, one route per line: a GraphQL operation name or "issue-close" etc.
# The project read and the current-repo lookup are left out.
routes() {
  awk '
    /^--- call/ { if (r != "") print r; r = ""; n = 0; next }
    { n++ }
    n == 1 { a1 = substr($0, 5) }
    n == 2 { r = a1 "-" substr($0, 5) }
    /^arg=query=/ { r = substr($0, 11) }
    END { if (r != "") print r }' "$MOCK_GH_LOG" | grep -v -x -e repo-view -e HopperProject
}

# The body passed to the last gh issue comment call.
comment_body() {
  awk '/^--- call/ { c = 0; next } $0 == "arg=--body" { c = 1; next }
       c == 1 { b = substr($0, 5); c = 2; next }
       c == 2 && !/^arg=/ { b = b "\n" $0; next } c == 2 { c = 0 }
       END { print b }' "$MOCK_GH_LOG"
}

@test "status done closes an open issue as completed, after the Status and the comment" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}]'
  run "$HOPPER" status 1 "done" --comment 'All set.'
  assert_success
  assert_output 'o/app#1: Done (commented, closed)'
  assert_equal "$(routes | grep -v HopperProject)" "HopperSetOption
issue-comment
issue-close"
  grep -q '^arg=--reason$' "$MOCK_GH_LOG"
  grep -q '^arg=completed$' "$MOCK_GH_LOG"
  grep -q '^arg=-R$' "$MOCK_GH_LOG"
}

@test "status done --no-close keeps the issue open; --no-close needs done" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" status 1 "done" --no-close
  assert_success
  assert_output 'o/app#1: Done'
  assert_equal "$(routes | grep -c issue-close)" 0
  : >"$MOCK_GH_LOG"
  run "$HOPPER" status 1 todo --no-close
  assert_failure 2
  assert_output --partial "only goes with done"
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "status done on a closed issue doesn't close it again" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED"}]'
  run "$HOPPER" status 1 "done"
  assert_success
  assert_output 'o/app#1: Done'
  assert_equal "$(routes | grep -c issue-close)" 0
}

@test "a failed close is fine when the issue is closed anyway, an error when not" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  answer_exit issue-close 1 "already closed"
  answer issue-view '{"state":"CLOSED"}'
  run "$HOPPER" status 1 "done"
  assert_success
  assert_output 'o/app#1: Done (closed)'
  answer issue-view '{"state":"OPEN"}'
  run "$HOPPER" status 1 "done"
  assert_failure 1
  assert_output --partial "couldn't close the issue"
  assert_output --partial "already closed" # gh's own message, shown now that it matters
}

@test "todo, in-progress and needs-you reopen a closed issue before the Status write" {
  local s
  for s in todo in-progress needs-you; do
    with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
    : >"$MOCK_GH_LOG"
    run "$HOPPER" status 1 "$s"
    assert_success
    assert_output --partial '(reopened)'
    assert_equal "$(routes | grep -v HopperProject)" "issue-reopen
HopperSetOption"
  done
  : >"$MOCK_GH_LOG"
  run "$HOPPER" status 1 in-review
  assert_success
  assert_equal "$(routes | grep -c issue-reopen)" 0
}

@test "a missing Status option fails before the reopen" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED"}]' \
    '[{"id": "F_ST", "name": "Status", "dataType": "SINGLE_SELECT", "options": [{"id": "o_done", "name": "Done"}]}]'
  run "$HOPPER" status 1 needs-you
  assert_failure 1
  assert_output --partial "Run: hopper init"
  assert_equal "$(routes | grep -c issue-reopen)" 0
}

@test "claim reopens a closed issue first; an open one is left alone" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED"}]'
  run "$HOPPER" claim 1
  assert_success
  assert_output 'o/app#1: In progress, assigned to you (reopened)'
  assert_equal "$(routes | grep -v HopperProject)" "issue-reopen
HopperSetOption
issue-edit"
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  : >"$MOCK_GH_LOG"
  run "$HOPPER" claim 1
  assert_equal "$(routes | grep -c issue-reopen)" 0
}

# ---- shipped ---------------------------------------------------------------------------

view() { # STATE [COMMENT-BODY...]
  local st="$1" c="[]" b
  shift
  for b in "$@"; do c="$(jq -c --arg b "$b" '. + [{body: $b, author: {login: "o"}}]' <<<"$c")"; done
  answer issue-view "$(jq -nc --arg s "$st" --argjson c "$c" '{state: $s, comments: $c}')"
}

@test "shipped: Done, off the queue, the shipping comment, then closed" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress", "queue": 1},
    {"id": "I2", "ref": "o/app#2", "queue": 2}]'
  view OPEN
  run "$HOPPER" shipped 1 --commit ABC1234 --comment 'Deployed'
  assert_success
  assert_output 'o/app#1: Done, off the queue, shipped in abc1234, issue closed'
  assert_equal "$(writes HopperSetOption)" "item=I1 field=F_ST option=o_done"
  assert_equal "$(writes HopperClear)" "item=I1 field=F_Q"
  assert_equal "$(writes HopperSetNumber)" "item=I2 field=F_Q number=1"
  assert_equal "$(comment_body)" "Shipped in abc1234.

Deployed"
  assert_equal "$(routes | grep '^issue-' | tail -2)" "issue-comment
issue-close"
}

@test "shipped --merged: the comment says merged, once, and it needs the commit (#86)" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In review"}]'
  view OPEN
  run "$HOPPER" shipped 1 --merged
  assert_failure 2
  assert_output --partial '--merged needs the merge commit'
  assert_equal "$(count_op HopperSetOption)" 0
  run "$HOPPER" shipped 1 --commit abc1234 --merged
  assert_success
  assert_output 'o/app#1: Done, merged in abc1234, issue closed'
  assert_equal "$(comment_body)" "Merged in abc1234."
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
  view CLOSED 'Merged in abc1234.'
  : >"$MOCK_GH_LOG"
  run "$HOPPER" shipped 1 --commit abc1234 --merged
  assert_success
  run "$HOPPER" shipped 1
  assert_success
  assert_equal "$(routes | grep -c issue-comment)" 0
}

@test "shipped without a SHA says Shipped." {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  view OPEN
  run "$HOPPER" shipped 1
  assert_success
  assert_equal "$(comment_body)" "Shipped."
}

@test "shipped twice: the second run changes nothing and exits 0" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
  view CLOSED 'Shipped in abc1234.'
  run "$HOPPER" shipped 1 --commit abc1234
  assert_success
  assert_output 'o/app#1: already shipped (Done, closed, shipping comment found)'
  assert_equal "$(routes | grep -v -e HopperProject -e issue-view)" ""
}

@test "status done, then shipped --commit: the SHA is still recorded" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
  view CLOSED
  run "$HOPPER" shipped 1 --commit abc1234
  assert_success
  assert_output 'o/app#1: shipped in abc1234'
  assert_equal "$(count_op HopperSetOption)" 0
  assert_equal "$(routes | grep -c issue-close)" 0
}

@test "shipped retries: after a failed comment, and after a failed close" {
  # Comment failed last time: closed by a workflow, Done, no shipping comment.
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
  view CLOSED
  run "$HOPPER" shipped 1 --commit abc1234
  assert_success
  assert_equal "$(comment_body)" "Shipped in abc1234."
  # Close failed last time: open, Done, the comment already there.
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Done"}]'
  view OPEN 'Shipped in abc1234.'
  : >"$MOCK_GH_LOG"
  run "$HOPPER" shipped 1 --commit abc1234
  assert_success
  assert_output 'o/app#1: issue closed'
  assert_equal "$(routes | grep -c issue-comment)" 0
}

@test "shipped: an unqueued item leaves the queue alone; a lower-case done isn't rewritten" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "done"}, {"id": "I2", "ref": "o/app#2", "queue": 4},
    {"id": "I3", "ref": "o/app#3", "queue": 8}]'
  view OPEN
  run "$HOPPER" shipped 1
  assert_success
  assert_equal "$(count_op HopperClear)" 0
  assert_equal "$(count_op HopperSetNumber)" 0
  assert_equal "$(count_op HopperSetOption)" 0
}

@test "shipped: which comments count as the shipping record" {
  with_project '[{"id": "I1", "ref": "o/app#1", "state": "CLOSED", "status": "Done"}]'
  view CLOSED 'Shipped in abc1234.'
  run "$HOPPER" shipped 1 --commit ABC1234
  assert_success
  assert_equal "$(routes | grep -c issue-comment)" 0
  run "$HOPPER" shipped 1
  assert_success
  assert_equal "$(routes | grep -c issue-comment)" 0
  run "$HOPPER" shipped 1 --commit def5678
  assert_success
  routes | grep -q issue-comment
  : >"$MOCK_GH_LOG"
  view CLOSED 'Shipped in abc1234. and more'
  run "$HOPPER" shipped 1 --commit abc1234
  assert_success
  routes | grep -q issue-comment
}

@test "shipped: bad input and an unreadable issue change nothing" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" shipped 1 --commit xyz
  assert_failure 2
  run "$HOPPER" shipped 1 --commit 'a b'
  assert_failure 2
  run "$HOPPER" shipped 9 --commit abc1234
  assert_failure 1
  assert_output --partial "not in the Hopper project"
  answer_exit issue-view 1 "boom"
  run "$HOPPER" shipped 1 --commit abc1234
  assert_failure 1
  assert_output --partial "can't read"
  assert_equal "$(routes | grep -v -e HopperProject -e issue-view)" ""
}

@test "list --json doesn't show board_status" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" list --all --json
  assert_success
  assert_equal "$(jq '.[0] | has("board_status")' <<<"$output")" false
}

# ---- events for the owner's desk (#17) -------------------------------------------------

events_of() { jq -c "$1" "$XDG_STATE_HOME/hopper/events.jsonl"; }

@test "events: status needs-you is parked (one line, 200 characters at most); done is in-review" {
  with_project '[{"id": "I1", "ref": "O/App#1"}, {"id": "I2", "ref": "o/app#2"}]'
  run "$HOPPER" status O/App#1 needs-you --comment "$(printf 'Which key?\nThe staging one or prod. %0300d' 0)"
  assert_success
  run "$HOPPER" "done" 2 --pr 34
  assert_success
  run "$HOPPER" status 2 todo
  assert_success
  assert_equal "$(events_of '[.kind, .repo, .ref]' | paste -sd ' ' -)" \
    '["parked","o/app","O/App#1"] ["in-review","o/app","o/app#2"]'
  local text
  text="$(jq -r 'select(.kind == "parked") | .text' "$XDG_STATE_HOME/hopper/events.jsonl")"
  [[ "$text" == "Which key? The staging one or prod. 000"* ]] || false
  [ "$(printf '%s' "$text" | wc -m)" -le 200 ] || false
  assert_equal "$(jq -r 'select(.kind == "in-review") | .text' "$XDG_STATE_HOME/hopper/events.jsonl")" \
    'o/app#2 is In review: o/app#34'
}

@test "status: --reason says in the event why an item is parked; without it nothing is guessed (#256)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  local r
  for r in question audits limit owner-step not-ready; do
    run "$HOPPER" status 1 needs-you --reason "$r" --comment 'This is a duplicate of #2'
    assert_success
  done
  run "$HOPPER" status 1 needs-you
  assert_success
  assert_equal "$(events_of '[.kind, .reason, has("reason")]' | paste -sd ' ' -)" \
    '["parked","question",true] ["parked","audits",true] ["parked","limit",true] ["parked","owner-step",true] ["parked","not-ready",true] ["parked",null,false]'
}

@test "status: --duplicate-of records which item it duplicates, parked or done (#256)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app#2"}]'
  run "$HOPPER" status 1 needs-you --duplicate-of O/Web#9 --comment 'Same bug.'
  assert_success
  run "$HOPPER" status 2 "done" --duplicate-of 1
  assert_success
  assert_equal "$(events_of '[.kind, .ref, .reason, .duplicate_of, .notify]' | paste -sd ' ' -)" \
    '["duplicate","o/app#1",null,"O/Web#9",false] ["parked","o/app#1","duplicate","O/Web#9",null] ["duplicate","o/app#2",null,"o/app#1",false]'
}

@test "status: a bad --reason or --duplicate-of changes nothing (#256)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  local args
  for args in 'needs-you --reason' 'needs-you --reason audit' 'needs-you --reason exclusion' 'needs-you --reason duplicate' \
    'todo --reason question' 'done --reason question' 'needs-you --duplicate-of' 'needs-you --duplicate-of x' \
    'needs-you --duplicate-of 1' 'needs-you --duplicate-of O/App#1' 'todo --duplicate-of 2' 'in-review --duplicate-of 2' \
    'needs-you --reason question --duplicate-of 2'; do
    # shellcheck disable=SC2086 # one word per argument
    run "$HOPPER" status 1 $args
    assert_equal "$args: $status" "$args: 2"
  done
  assert_equal "$(writes HopperSetOption)" ''
  [ ! -e "$XDG_STATE_HOME/hopper/events.jsonl" ]
}

@test "status: the usage error names every option when the status is left out (#291)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" status 1 --reason question
  assert_failure 2
  assert_output 'hopper: usage: hopper status REF STATUS [--comment TEXT] [--no-close] [--reason CODE | --duplicate-of REF2]'
  assert_equal "$(writes HopperSetOption)" ''
}

@test "events: a log that can't be written never fails the command" {
  mkdir -p "$XDG_STATE_HOME/hopper/events.jsonl" # a folder where the log should be
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run --separate-stderr "$HOPPER" status 1 needs-you --comment "a question"
  assert_success
  assert_output 'o/app#1: Needs you (commented)'
  [[ "$stderr" == *"couldn't record the parked event"* ]] || false
}

# ---- events and lane records for the map (#41) -----------------------------------------

# Every event so far, "kind repo ref | text"; one with a train or that may be pushed stands out.
map_events() {
  local log="$XDG_STATE_HOME/hopper/events.jsonl"
  [ -f "$log" ] || return 0
  jq -r '(if .train == null and .notify == false then "" else "WRONG " end) + "\(.kind) \(.repo) \(.ref) | \(.text)"' "$log"
}
record() { printf '%s/hopper/lanes/%s.json' "$XDG_STATE_HOME" "$1"; } # owner/repo/number

THREE='[{"id": "I1", "ref": "O/App#1", "priority": "P1", "queue": 1},
  {"id": "I2", "ref": "o/app#2", "priority": "P2", "queue": 2},
  {"id": "I3", "ref": "o/app#3", "priority": "P3"}, {"id": "I4", "ref": "o/app#4"}]'

@test "claim: a claimed event and the lane record" {
  with_project "$THREE"
  run "$HOPPER" claim O/App#1 --lane lane-2
  assert_success
  assert_output 'O/App#1: In progress, assigned to you'
  assert_equal "$(map_events)" 'claimed o/app O/App#1 | O/App#1 claimed by lane-2'
  assert_equal "$(jq -c '[.kind, .train, .notify]' "$XDG_STATE_HOME/hopper/events.jsonl")" '["claimed",null,false]'
  assert_equal "$(jq -c '[.lane, .ref]' "$(record o/app/1)")" '["lane-2","O/App#1"]'
  jq -e '.claimed_at | fromdateiso8601' "$(record o/app/1)"
  # No name anywhere: still recorded.
  run "$HOPPER" claim 2
  assert_success
  assert_equal "$(map_events | tail -n 1)" 'claimed o/app o/app#2 | o/app#2 claimed'
  assert_equal "$(jq -c .lane "$(record o/app/2)")" null
  [ -e "$(record o/app/1)" ]
}

@test "claim: a bad ref, lane name or failed write leaves no event and no record" {
  with_project "$THREE"
  run "$HOPPER" claim 0
  assert_failure 2
  run "$HOPPER" claim 99
  assert_failure 1
  run "$HOPPER" claim 1 --lane 'a b'
  assert_failure 2
  run "$HOPPER" claim 1 --lane
  assert_failure 2
  run "$HOPPER" claim 1 2
  assert_failure 2
  answer_exit HopperSetOption 1
  run "$HOPPER" claim 1
  assert_failure 1
  rm "$MOCK_GH_DIR/HopperSetOption.exit"
  answer_exit issue-edit 1
  run "$HOPPER" claim 1
  assert_failure 1
  assert_equal "$(map_events)" ""
  [ ! -e "$(record o/app/1)" ]
}

@test "lane record: in-progress keeps it; any other status, done and shipped clear only that one" {
  with_project "$THREE"
  answer issue-view '{"state": "OPEN", "comments": []}'
  local undo
  "$HOPPER" claim 2 --lane lane-9
  for undo in "status 1 todo" "status 1 needs-you" "status 1 done" "done 1" "shipped 1"; do
    "$HOPPER" claim 1 --lane lane-1
    "$HOPPER" status 1 in-progress
    [ -e "$(record o/app/1)" ]
    # shellcheck disable=SC2086 # two or three words
    run "$HOPPER" $undo
    assert_success
    [ ! -e "$(record o/app/1)" ]
    [ -e "$(record o/app/2)" ]
  done
  # A write that fails leaves the record: the board still says In progress.
  "$HOPPER" claim 1 --lane lane-1
  answer_exit HopperSetOption 1
  run "$HOPPER" status 1 todo
  assert_failure 1
  [ -e "$(record o/app/1)" ]
}

@test "lane record: two claims under one name at once leave exactly one" {
  with_project "$THREE"
  local a b dir
  dir="$(dirname "$(record o/app/1)")"
  "$HOPPER" claim 3 --lane lane-1 &
  a=$!
  "$HOPPER" claim 4 --lane lane-1 &
  b=$!
  wait "$a"
  wait "$b"
  assert_equal "$(find "$dir" -name '*.json' | wc -l | tr -d ' ')" 1
  [ ! -e "$dir/.lock" ]
  assert_equal "$(map_events | wc -l | tr -d ' ')" 2
}

@test "lane record: a dead holder's lock is taken over; a live one's is a note, not a failure" {
  with_project "$THREE"
  local dead lock
  lock="$(dirname "$(record o/app/1)")/.lock"
  sleep 0 &
  dead=$!
  wait "$dead"
  mkdir -p "$lock"
  : >"$lock/pid.$dead"
  run "$HOPPER" claim 1 --lane lane-1
  assert_success
  [ -e "$(record o/app/1)" ]
  [ ! -e "$lock" ]
  mkdir -p "$lock"
  : >"$lock/pid.$$"
  run --separate-stderr "$HOPPER" claim 2 --lane lane-1
  assert_success
  [[ "$stderr" == *"couldn't record which lane has o/app#2"* ]] || false
  [ ! -e "$(record o/app/2)" ]
  [ -e "$lock/pid.$$" ]
}

@test "claim, the queue and the status commands: without a state folder there is no lock, so nothing is written; a missing log is only a note" {
  : >"$HOME/state-is-a-file"
  with_project "$THREE"
  XDG_STATE_HOME="$HOME/state-is-a-file" run "$HOPPER" claim 1 --lane lane-1
  assert_failure 1
  assert_output --partial "can't create"
  local cmd
  for cmd in "queue add 3" "queue rm 1" "queue clear" "move 3 --top" \
    "status 1 todo" "done 1" "shipped 1" "hold 1 --until 2"; do
    # shellcheck disable=SC2086 # separate words
    XDG_STATE_HOME="$HOME/state-is-a-file" run "$HOPPER" $cmd
    assert_failure 1
    assert_output --partial "can't create"
  done
  no_writes
  mkdir -p "$XDG_STATE_HOME/hopper/events.jsonl" # a folder where the log should be
  run --separate-stderr "$HOPPER" claim 1 --lane lane-1
  assert_success
  assert_output 'O/App#1: In progress, assigned to you'
  [[ "$stderr" == *"couldn't record the claimed event"* ]] || false
}

# ---- locks of claim and the queue commands (#179) ----------------------------------------

# Nothing was changed on GitHub.
no_writes() {
  local op
  for op in HopperSetOption HopperSetNumber HopperClear HopperMove; do
    assert_equal "$op $(count_op "$op")" "$op 0"
  done
  refute grep -q '^arg=--add-assignee$' "$MOCK_GH_LOG"
}

claimed_by() { # LANE-JSON: the record of o/app#1
  mkdir -p "$(dirname "$(record o/app/1)")"
  printf '{"lane": %s, "ref": "o/app#1", "claimed_at": "2026-12-12T15:04:05Z"}\n' "$1" >"$(record o/app/1)"
}

@test "claim: an item another lane has In progress is refused; --force takes it over (#179)" {
  local status
  for status in "In Progress" "In progress"; do
    with_project '[{"id": "I1", "ref": "o/app#1", "status": "'"$status"'"}]'
    claimed_by '"lane-2"'
    for lane in lane-1 ""; do
      run "$HOPPER" claim 1 ${lane:+--lane "$lane"}
      assert_failure 1
      assert_output 'hopper: o/app#1 is In progress for lane-2; pick another item, or take it over with hopper claim o/app#1 --force.'
    done
  done
  no_writes
  assert_equal "$(map_events)" ""
  assert_equal "$(jq -r .lane "$(record o/app/1)")" lane-2
  [ ! -e "$XDG_STATE_HOME/hopper/lane-locks/o/app.lock" ]

  run "$HOPPER" claim 1 --force --lane lane-1
  assert_success
  assert_equal "$(writes HopperSetOption)" 'item=I1 field=F_ST option=o_prog'
  assert_equal "$(jq -r .lane "$(record o/app/1)")" lane-1
  # Now it is lane-1's own.
  run "$HOPPER" claim 1 --lane lane-1
  assert_success
  assert_equal "$(count_op HopperSetOption)" 2
}

@test "claim: with no lane known to have the item now, it is claimed (#179)" {
  local rec
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}]'
  run "$HOPPER" claim 1 --lane lane-1 # no record
  assert_success
  for rec in null 123 '["x"]' '"a b"' '"lane-2\n"' '"cut'; do
    claimed_by "$rec"
    run "$HOPPER" claim 1 --lane lane-1
    assert_success
    assert_equal "$(jq -r .lane "$(record o/app/1)")" lane-1
  done
  # A record can outlive its claim: the board decides.
  for rec in '"status": "Todo"' '"status": "In Progress", "state": "CLOSED"'; do
    with_project '[{"id": "I1", "ref": "o/app#1", '"$rec"'}]'
    claimed_by '"lane-2"'
    run "$HOPPER" claim 1 --lane lane-1
    assert_success
  done
}

@test "claim: it waits for the lane lock before it reads the board; a dead lane's is taken over (#179)" {
  local lock="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  with_project "$THREE"
  mkdir -p "$lock"
  : >"$lock/pid.$$"
  HOPPER_LANE_LOCK_WAIT=1 run "$HOPPER" claim 1
  assert_failure 1
  assert_output --partial 'another hopper command is holding the lock for o/app'
  assert_equal "$(count_op HopperProject)" 0
  no_writes
  [ -e "$lock/pid.$$" ]
  dead_pid
  mv "$lock/pid.$$" "$lock/pid.$DEAD_PID"
  run "$HOPPER" claim 1
  assert_success
  [ ! -e "$lock" ]
}

# A board that remembers the Status written to it. The command that writes it, or that posts a
# comment (PAUSE_IN), stops right after that, once: it touches $GATE/made and goes on when
# $GATE/go appears.
with_live_status() { # ITEMS PAUSE_IN: HopperSetOption|issue-comment
  export LIVE="$BATS_TEST_TMPDIR/live" GATE="$BATS_TEST_TMPDIR/gate"
  rm -rf "$LIVE" "$GATE"
  rm -f "$MOCK_GH_DIR"/*.sh
  mkdir -p "$LIVE" "$GATE"
  project_page "$1" >"$LIVE/page"
  cat >"$MOCK_GH_DIR/HopperProject.sh" <<'SH'
now="$(cd "$LIVE" && for f in status.*; do
  [ ! -f "$f" ] || jq -nc --arg id "${f#status.}" --arg s "$(cat "$f")" '{($id): $s}'
done | jq -sc 'add // {}')"
jq --argjson s "$now" '.data.repositoryOwner.projectV2
  |= ((.fields.nodes | map(select(.name == "Status")) | .[0].options | map({key: .id, value: .name}) | from_entries) as $names
      | .items.nodes[] |= (.id as $i | if $s[$i] then .status = {name: $names[$s[$i]]} else . end))' "$LIVE/page"
SH
  cat >"$LIVE/pause" <<'SH'
[ ! -e "$GATE/made" ] || exit 0
: >"$GATE/made"
for _ in {1..300}; do
  [ ! -e "$GATE/go" ] || exit 0
  sleep 0.1
done
SH
  cat >"$MOCK_GH_DIR/HopperSetOption.sh" <<'SH'
item="" option=""
for a in "$@"; do
  case "$a" in item=*) item="${a#item=}" ;; option=*) option="${a#option=}" ;; esac
done
printf '%s' "$option" >"$LIVE/status.$item"
printf '{"data":{}}\n'
SH
  # shellcheck disable=SC2016 # for the mock to expand
  echo 'bash "$LIVE/pause"' >>"$MOCK_GH_DIR/$2.sh"
}

@test "a status change and a claim never overlap, so the claim's record stays (#179)" {
  local case pid before
  answer issue-view '{"state": "OPEN", "comments": []}'
  for case in "HopperSetOption status 1 todo" "HopperSetOption done 1" "HopperSetOption shipped 1" \
    "HopperSetOption hold 1 --until 2" "issue-comment status 1 todo --comment Train-bump"; do
    with_live_status '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2"}]' "${case%% *}"
    claimed_by '"lane-9"'
    # shellcheck disable=SC2086 # separate words
    "$HOPPER" ${case#* } >"$BATS_TEST_TMPDIR/out" 2>&1 &
    pid=$!
    wait_for_file "$GATE/made"
    # The new status is on the board, and the command hasn't ended.
    before="$(count_op HopperSetOption)"
    HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" claim 1 --lane lane-1
    : >"$GATE/go"
    wait "$pid" || fail "$case: $(cat "$BATS_TEST_TMPDIR/out")"
    assert_failure 1
    assert_output --partial 'another hopper command is holding the lock for o/app'
    assert_equal "$case $(count_op HopperSetOption)" "$case $before"
    [ ! -e "$XDG_STATE_HOME/hopper/lane-locks/o/app.lock" ]
    [ ! -e "$XDG_STATE_HOME/hopper/lanes/o/app.lock" ]
    [[ "$case" == *todo* ]] || continue
    # After it, one lane gets the item, and the next one is refused.
    run "$HOPPER" claim 1 --lane lane-1
    assert_success
    assert_equal "$(jq -r .lane "$(record o/app/1)")" lane-1
    run "$HOPPER" claim 1 --lane lane-2
    assert_failure 1
    assert_output --partial 'In progress for lane-1'
  done
}

@test "status, done, shipped and hold wait for the lane lock; a dead process's is taken over (#179)" {
  local cmd lock="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2"}]'
  answer issue-view '{"state": "OPEN", "comments": []}'
  dead_pid
  for cmd in "status 1 todo" "done 1" "shipped 1" "hold 1 --until 2"; do
    claimed_by '"lane-1"'
    : >"$MOCK_GH_LOG"
    mkdir -p "$lock"
    : >"$lock/pid.$$"
    # shellcheck disable=SC2086 # separate words
    HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" $cmd
    assert_failure 1
    assert_output --partial 'another hopper command is holding the lock for o/app'
    assert_equal "$(count_op HopperProject)" 0
    no_writes
    [ -e "$(record o/app/1)" ]
    mv "$lock/pid.$$" "$lock/pid.$DEAD_PID"
    # shellcheck disable=SC2086
    run "$HOPPER" $cmd
    assert_success
    [ ! -e "$lock" ]
    [ ! -e "$(record o/app/1)" ]
  done
  # A write that fails lets go of it too.
  answer_exit HopperSetOption 1
  run "$HOPPER" status 1 todo
  assert_failure 1
  [ ! -e "$lock" ]
}

@test "add: no lane gets the item between its insert and its first Status (#179)" {
  local pid lane
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  with_live_status '[{"id": "I2", "ref": "o/app#2", "labels": ["wontfix"]}]' HopperAdd
  # Once it is inserted, the board shows it, without a Status.
  project_page '[{"id": "NEW", "ref": "o/app#1", "status": null}]' >"$LIVE/inserted"
  {
    # shellcheck disable=SC2016 # for the mock to expand
    echo 'mv "$LIVE/inserted" "$LIVE/page"'
    cat "$MOCK_GH_DIR/HopperAdd.sh"
    echo "echo '{\"data\":{\"addProjectV2ItemById\":{\"item\":{\"id\":\"NEW\",\"fieldValueByName\":null}}}}'"
  } >"$MOCK_GH_DIR/add.x"
  mv "$MOCK_GH_DIR/add.x" "$MOCK_GH_DIR/HopperAdd.sh"
  "$HOPPER" add 1 >"$BATS_TEST_TMPDIR/out" 2>&1 &
  pid=$!
  wait_for_file "$GATE/made"
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" claim 1 --lane lane-1
  assert_failure 1
  assert_output --partial 'another hopper command is holding the lock for o/app'
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" lane next o/app --claim --lane lane-1
  assert_failure 4 # try again in a minute
  : >"$GATE/go"
  wait "$pid" || fail "$(cat "$BATS_TEST_TMPDIR/out")"
  assert_equal "$(writes HopperSetOption)" 'item=NEW field=F_ST option=o_todo'
  run "$HOPPER" claim 1 --lane lane-1
  assert_success
  run "$HOPPER" claim 1 --lane lane-2
  assert_failure 1
  assert_output --partial 'In progress for lane-1'
}

@test "add: an item that someone added since, and that moved on, keeps its Status (#179)" {
  local status
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  with_project '[]'
  for status in "In Progress" "Needs you" "In review" Done; do
    : >"$MOCK_GH_LOG"
    answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW","fieldValueByName":{"name":"'"$status"'"}}}}}'
    run "$HOPPER" add 1
    assert_success
    assert_output 'already present: o/app#1'
    assert_equal "$(writes HopperSetOption)" ''
  done
  [ ! -e "$XDG_STATE_HOME/hopper/events.jsonl" ]
  # One with a priority gets that, and isn't counted as added.
  answer api-rest '[{"number":1}]'
  run "$HOPPER" add --repo o/app --open --priority P1
  assert_success
  assert_output --partial '0 added from o/app.'
  assert_equal "$(writes HopperSetOption)" 'item=NEW field=F_PRI option=o_p1'
  # A Status that a workflow of the project gave it is no claim.
  : >"$MOCK_GH_LOG"
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW","fieldValueByName":{"name":"Backlog"}}}}}'
  run "$HOPPER" add 1
  assert_output 'added: o/app#1'
  assert_equal "$(writes HopperSetOption)" 'item=NEW field=F_ST option=o_todo'
}

@test "add waits for the lane lock; a dead process's is taken over (#179)" {
  local lock="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  with_project '[]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  dead_pid
  mkdir -p "$lock"
  : >"$lock/pid.$$"
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" add 1
  assert_failure 1
  assert_output --partial 'another hopper command is holding the lock for o/app'
  assert_equal "$(count_op HopperAdd)" 0
  mv "$lock/pid.$$" "$lock/pid.$DEAD_PID"
  run "$HOPPER" add 1
  assert_success
  [ ! -e "$lock" ]
  answer_exit HopperSetOption 1
  run "$HOPPER" add 1
  assert_failure 1
  [ ! -e "$lock" ]
}

# As a train does it: the board was loaded before, when o/app#1 was Done.
ship_with_old_board() {
  run bash -uc '
    HOPPER_HOME="$REPO_ROOT"
    for f in common items; do . "$REPO_ROOT/lib/hopper/$f.sh"; done
    normalize_project <"$1" >"$1.board" || exit
    "$REPO_ROOT/.build/hopper-cli" shipped-car --board "$1.board" o/app#1 --commit abcdef1 </dev/null' _ "$BATS_TEST_TMPDIR/old-board"
}

@test "shipped: a claim made since the train read the board is ended on the board too, not only its record (#179)" {
  project_page '[{"id": "I1", "ref": "o/app#1", "status": "Done"}]' | jq -s . >"$BATS_TEST_TMPDIR/old-board"
  answer issue-view '{"state": "OPEN", "comments": []}'
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}]'
  claimed_by '"lane-1"'
  ship_with_old_board
  assert_success
  assert_equal "$(writes HopperSetOption)" 'item=I1 field=F_ST option=o_done'
  [ ! -e "$(record o/app/1)" ]
  # GitHub can't give the board: nobody knows, so Done is written.
  claimed_by '"lane-1"'
  : >"$MOCK_GH_LOG"
  answer_exit HopperProject 1
  ship_with_old_board
  assert_success
  assert_equal "$(writes HopperSetOption)" 'item=I1 field=F_ST option=o_done'
  [ ! -e "$(record o/app/1)" ]
}

@test "a repo named like another one's lock: their claims don't get in each other's way (#179)" {
  local lock="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  with_project '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app.lock#1"}, {"id": "I3", "ref": "o/app.lock#2"}]'
  run "$HOPPER" claim o/app.lock#1 --lane lane-1
  assert_success
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" claim o/app#1 --lane lane-2
  assert_success
  assert_equal "$(jq -r .lane "$(record o/app.lock/1)") $(jq -r .lane "$(record o/app/1)")" 'lane-1 lane-2'
  mkdir -p "$lock"
  : >"$lock/pid.$$" # someone is claiming in o/app
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" claim o/app.lock#2 --lane lane-3
  assert_success
  assert_equal "$(jq -r .lane "$(record o/app.lock/2)")" lane-3
}

@test "two queue changes at once give two different places (#179)" {
  local front a b
  for front in "" --front; do
    rm -rf "$BATS_TEST_TMPDIR/live"
    with_live_queue '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app#2"}]' 0.5
    "$HOPPER" queue add ${front:+"$front"} 1 &
    a=$!
    "$HOPPER" queue add ${front:+"$front"} 2 &
    b=$!
    wait "$a"
    wait "$b"
    assert_equal "$(printf '%s\n' "$(live_queue I1)" "$(live_queue I2)" | sort | paste -sd, -)" 1,2
  done
  [ ! -e "$XDG_STATE_HOME/hopper/board.lock" ]
}

@test "the queue commands wait for the board lock; a dead process's is taken over (#179)" {
  local cmd lock="$XDG_STATE_HOME/hopper/board.lock"
  with_project "$THREE"
  dead_pid
  for cmd in "queue add 3" "queue add --front 3" "queue rm 1" "queue clear" "move 3 --top"; do
    : >"$MOCK_GH_LOG"
    mkdir -p "$lock"
    : >"$lock/pid.$$"
    # shellcheck disable=SC2086 # separate words
    HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" $cmd
    assert_failure 1
    assert_output --partial 'another hopper command is changing the queue'
    assert_equal "$(count_op HopperProject)" 0
    no_writes
    mv "$lock/pid.$$" "$lock/pid.$DEAD_PID"
    # shellcheck disable=SC2086
    run "$HOPPER" $cmd
    assert_success
    [ ! -e "$lock" ]
  done
  answer_exit HopperSetNumber 1
  run "$HOPPER" queue add 3
  assert_failure 1
  [ ! -e "$lock" ]
}

@test "queued events: add, one per ref that changed" {
  with_project "$THREE"
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  run "$HOPPER" add 2
  assert_success
  run "$HOPPER" add 8 0
  assert_failure 2
  assert_equal "$(map_events)" ""
  run "$HOPPER" add 2 12 --priority p0
  assert_success
  run "$HOPPER" add 13
  assert_success
  assert_equal "$(map_events)" 'queued o/app o/app#2 | o/app#2: priority P0
queued o/app o/app#12 | o/app#12 added (priority P0)
queued o/app o/app#13 | o/app#13 added'
}

@test "queued events: a bulk add is one event, and none when nothing is new" {
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  answer api-rest '[{"number":1}]'
  run "$HOPPER" add --repo o/web --open
  assert_success
  assert_equal "$(map_events)" ""
  answer api-rest '[{"number":1},{"number":2},{"number":5}]'
  run "$HOPPER" add --repo o/web --open
  assert_success
  assert_equal "$(map_events)" 'queued o/web null | 2 added from o/web'
}

@test "add --repo --open: stopped by a lane lock partway, it still records and prints what it added (#223)" {
  local lock="$XDG_STATE_HOME/hopper/lane-locks/o/web.lock"
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  answer api-rest '[{"number":1},{"number":2},{"number":5},{"number":6}]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  # While o/web#2 is added, another lane comes for the lock, and holds it from then on.
  cat >"$MOCK_GH_DIR/HopperAdd.1.sh" <<EOF
#!/bin/bash
mkdir -p '$lock' && : >'$lock/pid.$$'
echo '{"data":{"addProjectV2ItemById":{"item":{"id":"N2"}}}}'
EOF
  chmod +x "$MOCK_GH_DIR/HopperAdd.1.sh"
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" add --repo o/web --open
  assert_failure 1
  assert_output --partial 'added: o/web#2'
  assert_output --partial 'another hopper command is holding the lock for o/web'
  assert_output --partial '1 added from o/web.'
  assert_equal "$(count_op HopperAdd)" 1
  assert_equal "$(map_events)" 'queued o/web null | 1 added from o/web'
  # Only the other lane's mark is left.
  assert_equal "$(ls "$lock")" "pid.$$"
  # Once it lets go, a rerun adds the rest.
  dead_pid
  mv "$lock/pid.$$" "$lock/pid.$DEAD_PID"
  with_project '[{"id": "I1", "ref": "o/web#1"}, {"id": "N2", "ref": "o/web#2"}]'
  run "$HOPPER" add --repo o/web --open
  assert_success
  assert_output --partial '2 added from o/web.'
  assert_equal "$(count_op HopperAdd)" 3
  [ ! -e "$lock" ]
}

@test "add --repo --open: a failed add partway still records what was added (#223)" {
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  answer api-rest '[{"number":1},{"number":2},{"number":5},{"number":6}]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  answer_exit HopperAdd.2 1
  run "$HOPPER" add --repo o/web --open
  assert_failure 1
  assert_output --partial 'added: o/web#2'
  assert_output --partial "couldn't add o/web#5"
  assert_output --partial '1 added from o/web.'
  assert_equal "$(count_op HopperAdd)" 2
  assert_equal "$(map_events)" 'queued o/web null | 1 added from o/web'
  # The failed item left no lock behind.
  [ ! -e "$XDG_STATE_HOME/hopper/lane-locks/o/web.lock" ]
  [ ! -e "$XDG_STATE_HOME/hopper/lanes/o/web.lock" ]
}

# A bulk add of o/web's open issues: 1 is on the board already, and the rest are new.
bulk_add_setup() { # NUMBERS-JSON
  with_project '[{"id": "I1", "ref": "o/web#1"}]'
  answer api-rest "$1"
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
}

no_lane_locks() {
  [ ! -e "$XDG_STATE_HOME/hopper/lane-locks/o/web.lock" ] && [ ! -e "$XDG_STATE_HOME/hopper/lanes/o/web.lock" ]
}

@test "add --repo --open --priority: an item whose priority can't be set still counts, and is named (#229)" {
  bulk_add_setup '[{"number":1},{"number":2},{"number":5},{"number":6}]'
  answer_exit HopperSetOption.4 1 # after 2's Status and priority, and 5's Status
  run "$HOPPER" add --repo o/web --open --priority P1
  assert_failure 1
  assert_output --partial 'added: o/web#2 (priority P1)'
  assert_output --partial "couldn't set Priority to P1."
  assert_output --partial 'hopper: o/web#5 was added, but without its priority. Set it with: hopper set o/web#5 --priority P1'
  refute_output --partial 'added: o/web#5'
  assert_output --partial '2 added from o/web.'
  assert_equal "$(count_op HopperAdd)" 2
  assert_equal "$(map_events)" 'queued o/web null | 2 added from o/web'
  no_lane_locks
}

@test "add --repo --open --priority: the only new item's priority fails, and it still has its event (#229)" {
  bulk_add_setup '[{"number":1},{"number":2}]'
  answer_exit HopperSetOption.2 1
  run "$HOPPER" add --repo o/web --open --priority P1
  assert_failure 1
  assert_output --partial '1 added from o/web.'
  assert_equal "$(map_events)" 'queued o/web null | 1 added from o/web'
}

@test "add --repo --open: an item whose Status can't be set still counts, and the error says where it stands (#229)" {
  local was says
  for was in "" Todo Backlog; do
    rm -rf "$XDG_STATE_HOME" "$MOCK_GH_DIR"/.count.*
    : >"$MOCK_GH_LOG"
    bulk_add_setup '[{"number":1},{"number":2},{"number":5}]'
    [ -z "$was" ] ||
      answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW","fieldValueByName":{"name":"'"$was"'"}}}}}'
    answer_exit HopperSetOption.1 1
    case "$was" in
      "") says='o/web#2 was added, but without a Status, which counts as Todo.' ;;
      Todo) says='o/web#2 was added, and its Status was Todo already.' ;;
      *) says='o/web#2 was added, but its Status is still Backlog. If nobody has taken it, set it with: hopper status o/web#2 todo.' ;;
    esac
    run "$HOPPER" add --repo o/web --open --priority P1
    assert_failure 1
    assert_output --partial "hopper: $says Set its priority with: hopper set o/web#2 --priority P1"
    assert_output --partial '1 added from o/web.'
    assert_equal "$(count_op HopperAdd)" 1
    assert_equal "$(count_op HopperSetOption)" 1
    assert_equal "$(map_events)" 'queued o/web null | 1 added from o/web'
    no_lane_locks
  done
}

@test "add --repo --open --priority: an item someone else added and moved on isn't counted, but is named (#229)" {
  bulk_add_setup '[{"number":1},{"number":2}]'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW","fieldValueByName":{"name":"In Progress"}}}}}'
  answer_exit HopperSetOption 1
  run "$HOPPER" add --repo o/web --open --priority P1
  assert_failure 1
  assert_output --partial "hopper: o/web#2 was on the board already, but its priority wasn't set. Set it with: hopper set o/web#2 --priority P1"
  assert_output --partial '0 added from o/web.'
  assert_equal "$(map_events)" ""
}

@test "add REF --priority: an added item whose priority can't be set keeps its event; the next ref isn't tried (#229)" {
  with_project "$THREE"
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  answer_exit HopperSetOption.2 1
  run "$HOPPER" add 12 13 --priority P0
  assert_failure 1
  assert_output --partial 'hopper: o/app#12 was added, but without its priority. Set it with: hopper set o/app#12 --priority P0'
  assert_equal "$(count_op HopperAdd)" 1
  assert_equal "$(map_events)" 'queued o/app o/app#12 | o/app#12 added'
  # One that was there already got nothing, so it has no event.
  rm -rf "$XDG_STATE_HOME" "$MOCK_GH_DIR"/.count.*
  answer_exit HopperSetOption.1 1
  run "$HOPPER" add 2 --priority P0
  assert_failure 1
  assert_output --partial "o/app#2 was on the board already, but its priority wasn't set."
  assert_equal "$(map_events)" ""
}

@test "add --priority: a project without that priority is found out before anything is added (#229)" {
  local fields
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  fields="$(jq 'map(select(.name != "Priority"))' <<<"$STD_FIELDS")"
  with_project '[]' "$fields"
  run "$HOPPER" add 12 --priority P0
  assert_failure 1
  assert_output --partial 'the project has no Priority field. Run: hopper init'
  fields="$(jq 'map(if .name == "Priority" then .options |= map(select(.name != "P0")) else . end)' <<<"$STD_FIELDS")"
  with_project '[]' "$fields"
  run "$HOPPER" add 12 --priority P0
  assert_failure 1
  assert_output --partial 'the Priority field has no option "P0". Run: hopper init'
  assert_equal "$(count_op HopperAdd)" 0
}

# `run` takes hopper's output itself, so the redirect has to be inside what it runs.
add_to_full_disk() { # ADD-ARG...
  [ -e /dev/full ] || skip 'this system has no /dev/full'
  run bash -c '"$@" >/dev/full' _ "$HOPPER" add "$@"
}

@test "add REF...: a message that can't be written doesn't stop it (#231)" {
  with_project '[]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"ISS"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW"}}}}'
  add_to_full_disk 12 13
  assert_success
  assert_equal "$(count_op HopperAdd)" 2
  assert_equal "$(map_events)" 'queued o/app o/app#12 | o/app#12 added
queued o/app o/app#13 | o/app#13 added'
}

@test "add --repo --open: a message that can't be written doesn't stop it (#231)" {
  bulk_add_setup '[{"number":1},{"number":2},{"number":5}]'
  add_to_full_disk --repo o/web --open
  assert_success
  assert_equal "$(count_op HopperAdd)" 2
  assert_equal "$(map_events)" 'queued o/web null | 2 added from o/web'
}

@test "queued events: set and move" {
  with_project "$THREE"
  run "$HOPPER" set 99 --priority P0
  assert_failure 1
  run "$HOPPER" move 2 --before 99
  assert_failure 1
  assert_equal "$(map_events)" ""
  run "$HOPPER" set 2 --priority p0
  assert_success
  run "$HOPPER" move 3 --top
  assert_success
  run "$HOPPER" move 3 --before 2
  assert_success
  run "$HOPPER" move 3 --after O/App#1
  assert_success
  assert_equal "$(map_events)" 'queued o/app o/app#2 | o/app#2: priority P0
queued o/app o/app#3 | o/app#3 moved to the top
queued o/app o/app#3 | o/app#3 moved before o/app#2
queued o/app o/app#3 | o/app#3 moved after O/App#1'
  answer_exit HopperMove 1
  run "$HOPPER" move 3 --top
  assert_failure 1
  assert_equal "$(map_events | wc -l | tr -d ' ')" 4
}

@test "queued events: queue add, --front, rm and clear" {
  with_project "$THREE"
  run "$HOPPER" queue add 99
  assert_failure 1
  run "$HOPPER" queue add 2
  assert_success
  run "$HOPPER" queue add --front O/App#1
  assert_success
  run "$HOPPER" queue rm 3
  assert_success
  assert_equal "$(map_events)" ""
  run "$HOPPER" queue add 2 3
  assert_success
  # 3 goes first; 1 and 2 are only renumbered behind it.
  run "$HOPPER" queue add --front 3
  assert_success
  # 2 is only renumbered.
  run "$HOPPER" queue rm O/App#1
  assert_success
  run "$HOPPER" queue clear
  assert_success
  assert_equal "$(map_events)" 'queued o/app o/app#3 | o/app#3 queued (at 3)
queued o/app o/app#3 | o/app#3 queued (at 1)
queued o/app O/App#1 | O/App#1 taken off the queue
queued null null | queue cleared (2 items)'
  with_project '[]'
  run "$HOPPER" queue clear
  assert_success
  assert_equal "$(map_events | wc -l | tr -d ' ')" 4
}

@test "queued events: when the second write fails, only the first item has its event" {
  local cmd
  with_project "$THREE"
  for cmd in "add 3 4" "add --front 3 4" "rm 1 2"; do
    rm -rf "$XDG_STATE_HOME" "$MOCK_GH_DIR"/.count.*
    answer_exit HopperSetNumber.2 1
    answer_exit HopperClear.2 1
    # shellcheck disable=SC2086 # separate words
    run "$HOPPER" queue $cmd
    assert_failure 1
    case "$cmd" in
      "add 3 4") assert_equal "$(map_events)" 'queued o/app o/app#3 | o/app#3 queued (at 3)' ;;
      "add --front 3 4") assert_equal "$(map_events)" 'queued o/app o/app#3 | o/app#3 queued (at 1)' ;;
      "rm 1 2") assert_equal "$(map_events)" 'queued o/app O/App#1 | O/App#1 taken off the queue' ;;
    esac
  done
}

@test "queued events: done and shipped take an item off the queue without one" {
  with_project "$THREE"
  answer issue-view '{"state": "OPEN", "comments": []}'
  run "$HOPPER" "done" 2
  assert_success
  run "$HOPPER" shipped 2
  assert_success
  assert_equal "$(events_of .kind | paste -sd, -)" '"in-review"'
}
