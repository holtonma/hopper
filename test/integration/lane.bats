#!/usr/bin/env bats
# hopper lane next: the order a lane takes items in, the skips, Duet prep and comment
# parsing, the open PR of an issue, the locked claim. Also hopper train settings.

load '../helpers'
bats_require_minimum_version 1.5.0

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  LOCK="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  answer HopperLaneItems '{"data":{"nodes":[]}}'
}

writes() { # OP
  awk -v op="arg=query=$1" '
    /^--- call/ { if (on) print line; on = 0; line = ""; next }
    $0 == op { on = 1; next }
    on && /^arg=(item|field|option|number|after|content)=/ {
      sub(/^arg=/, ""); line = line (line == "" ? "" : " ") $0 }
    END { if (on) print line }' "$MOCK_GH_LOG"
}

# A HopperLaneItems node for REF: its comments (bodies, oldest first, all in the same second
# unless AT is given) and, for an issue, its PR references.
node() { # REF BODIES-JSON [PRS-JSON] [KIND]
  jq -nc --arg ref "$1" --argjson b "$2" --argjson prs "${3:-[]}" --arg kind "${4:-issue}" '
    {__typename: (if $kind == "pr" then "PullRequest" else "Issue" end), id: "C_\($ref)",
     comments: {nodes: [$b[] | {body: ., createdAt: "2026-12-10T10:00:00Z"}]}}
    + (if $kind == "pr" then {} else {closedByPullRequestsReferences: {nodes: $prs}} end)'
}
info() { # NODE-JSON...
  answer HopperLaneItems "$(printf '%s\n' "$@" | jq -sc '{data: {nodes: .}}')"
}
pr_node() { # NUMBER CREATED [STATE] [CROSS] [REPO]
  jq -nc --argjson n "$1" --arg c "$2" --arg s "${3:-OPEN}" --argjson x "${4:-false}" --arg r "${5:-o/app}" \
    '{number: $n, url: "https://github.com/\($r)/pull/\($n)", state: $s, isDraft: false,
      isCrossRepository: $x, headRefName: "branch-\($n)", createdAt: $c, repository: {nameWithOwner: $r}}'
}

next_json() { run --separate-stderr "$HOPPER" lane next o/app --json; }
pick() { jq -r "$1" <<<"$output"; }

@test "order: a bump beats the queue, the queue beats ready-for-claude, which beats priority" {
  local items='[
    {"id": "I1", "ref": "o/app#1", "priority": "P0", "status": "Todo"},
    {"id": "I2", "ref": "o/app#2", "priority": "P3", "status": "Todo", "labels": ["Ready-for-Claude"]},
    {"id": "I3", "ref": "o/app#3", "priority": "P2", "status": "Todo", "queue": 2},
    {"id": "I4", "ref": "o/app#4", "priority": "P3", "status": "Todo", "queue": 1},
    {"id": "I5", "ref": "o/app#5", "priority": "P3", "status": "Todo"}]'
  with_project "$items"
  info "$(node o/app#5 '["Implemented in o/app#9.", "Train bump: t-3\n\nCI failed."]')"
  next_json
  assert_success
  assert_equal "$(pick '[.ref, .why, .bump.body, .claimed]' | jq -c .)" \
    '["o/app#5","bump","Train bump: t-3\n\nCI failed.",false]'

  # A bump that isn't the newest comment no longer counts: the queue is next.
  info "$(node o/app#5 '["Train bump: t-3", "Implemented in o/app#9."]')"
  next_json
  assert_equal "$(pick '[.ref, .why, .bump] | tostring')" '["o/app#4","queue",null]'

  with_project "$(jq -c 'map(del(.queue))' <<<"$items")"
  next_json
  assert_equal "$(pick '[.ref, .why] | tostring')" '["o/app#2","ready-for-claude"]'

  with_project "$(jq -c 'map(del(.queue) | del(.labels))' <<<"$items")"
  next_json
  assert_equal "$(pick '[.ref, .why] | tostring')" '["o/app#1","priority"]'
}

@test "order: among bumped items, the queued ones first" {
  with_project '[
    {"id": "I6", "ref": "o/app#6", "priority": "P0", "status": "Todo"},
    {"id": "I7", "ref": "o/app#7", "priority": "P3", "status": "Todo", "queue": 2}]'
  info "$(node o/app#6 '["Train bump: a"]')" "$(node o/app#7 '["Train bump: b"]')"
  next_json
  assert_equal "$(pick '[.ref, .why, .queue] | tostring')" '["o/app#7","bump",2]'
}

@test "skips: lane labels, Needs you, In progress, In review, done, archived and other repos" {
  with_project '[
    {"id": "A", "ref": "o/app#1", "priority": "P0", "labels": ["needs-owner"]},
    {"id": "B", "ref": "o/app#2", "priority": "P0", "labels": ["Owner-Task"]},
    {"id": "C", "ref": "o/app#3", "priority": "P0", "labels": ["store-release"]},
    {"id": "D", "ref": "o/app#4", "priority": "P0", "labels": ["wontfix"]},
    {"id": "E", "ref": "o/app#5", "priority": "P0", "status": "Needs you"},
    {"id": "F", "ref": "o/app#6", "priority": "P0", "status": "In Progress"},
    {"id": "G", "ref": "o/app#7", "priority": "P0", "status": "In review"},
    {"id": "H", "ref": "o/app#8", "priority": "P0", "state": "CLOSED"},
    {"id": "J", "ref": "o/app#9", "priority": "P0", "archived": true},
    {"id": "K", "ref": "o/web#1", "priority": "P0"},
    {"id": "L", "ref": "o/app#10", "priority": "P3"}]'
  next_json
  assert_success
  assert_equal "$(pick .ref)" o/app#10
  # Only the one candidate's comments are asked for.
  grep -q '"ids":\["C_o/app#10"\]' "$MOCK_GH_LOG"
}

@test "nothing a lane may take exits 3 without reading any comments" {
  with_project '[{"id": "A", "ref": "o/app#1", "labels": ["wontfix"]}, {"id": "B", "ref": "o/web#2"}]'
  run "$HOPPER" lane next o/app --json
  assert_failure 3
  assert_output --partial "no item for a lane in o/app"
  [ "$(count_op HopperLaneItems)" = 0 ]
}

@test "usage: a bad repo or option is exit 2 before any gh call" {
  run "$HOPPER" lane next 'o/app#1'
  assert_failure 2
  run "$HOPPER" lane next
  assert_failure 2
  run "$HOPPER" lane next o/app --bogus
  assert_failure 2
  run "$HOPPER" lane bogus
  assert_failure 2
  [ "$(count_op HopperProject)" = 0 ]
  [ ! -e "$LOCK" ]
}

@test "prep: none means prep null, and the item is still eligible" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  info "$(node o/app#1 '["Some note", "Duet prep: not the whole line\nVerdict: needs-owner"]')"
  next_json
  assert_success
  assert_equal "$(pick '[.ref, .prep, .owner_answers] | tostring')" '["o/app#1",null,[]]'
}

@test "prep: the newest wins, with its verdict, Planned at and supersedes date; CRLF is fine" {
  with_project '[{"id": "I1", "ref": "o/app#1", "labels": ["duet-reviewed"]}]'
  # shellcheck disable=SC2016 # the backticks are Markdown, not shell
  info "$(node o/app#1 '[
    "Duet prep:\nVerdict: needs-owner\nPlanned at: `abc1234`",
    "Duet prep (supersedes the one from 2026-12-01):\r\n\r\n**Verdict:** Ready-for-Claude\r\n**Planned at:** `DEADBEEF12`\r\nGoal: x\r\n",
    "Lane park: which one?"]')"
  next_json
  assert_success
  assert_equal "$(pick '.prep | [.verdict, .planned_at, .supersedes, .at] | tostring')" \
    '["ready-for-claude","deadbeef12","2026-12-01","2026-12-10T10:00:00Z"]'
}

@test "prep: with no Verdict line the verdict is the label" {
  with_project '[{"id": "I1", "ref": "o/app#1", "labels": ["ready-for-claude"]}]'
  info "$(node o/app#1 '["Duet prep:\nGoal: x\nPlanned at: 1234567"]')"
  next_json
  assert_equal "$(pick '.prep | [.verdict, .planned_at, .supersedes] | tostring')" '["ready-for-claude","1234567",null]'
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  next_json
  assert_equal "$(pick '.prep.verdict')" null
}

@test "owner answers: Owner answer: anywhere, unmarked comments after the prep, never machine ones" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  info "$(node o/app#1 '[
    "Owner answer: early", "unmarked before the prep", "Duet prep:\nVerdict: ready-for-claude",
    "Owner answer: after", "Lane park: q?", "Train exclusion: o/app#9 needs a merge", "Train revert: t-1", "Train bump: t-2\nfix it",
    "Implemented in o/app#9.", "Shipped in abc.", "Merged in abc1234.", "Merged in by hand, go on", "  unmarked after\r\nmore", "Duet prep: not a prep line"]')"
  next_json
  assert_equal "$(pick '[.owner_answers[].body] | tostring')" \
    '["Owner answer: early","Owner answer: after","Merged in by hand, go on","  unmarked after\nmore"]'
  assert_equal "$(pick '[.why, .bump] | tostring')" '["priority",null]' # the bump isn't the newest
}

@test "owner answers: with no prep, only Owner answer: comments count" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  info "$(node o/app#1 '["just a note", "Owner answer: yes"]')"
  next_json
  assert_equal "$(pick '[.owner_answers[].body] | tostring')" '["Owner answer: yes"]'
}

@test "pr: an issue's newest open same-repo PR; closed, fork and other-repo PRs are ignored" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  info "$(node o/app#1 '[]' "[$(pr_node 7 2026-12-01T00:00:00Z), $(pr_node 8 2026-12-03T00:00:00Z CLOSED),
    $(pr_node 9 2026-12-02T00:00:00Z), $(pr_node 10 2026-12-04T00:00:00Z OPEN true),
    $(pr_node 11 2026-12-05T00:00:00Z OPEN false o/other)]")"
  next_json
  assert_equal "$(pick '.pr | tostring')" \
    '{"ref":"o/app#9","number":9,"url":"https://github.com/o/app/pull/9","head_branch":"branch-9","draft":false}'
  run "$HOPPER" lane next o/app
  assert_output '-  o/app#1  Issue o/app#1  (Todo; priority)  PR o/app#9'
}

@test "pr: a PR item has none; a null node is skipped" {
  with_project '[{"id": "P1", "ref": "o/app#250", "kind": "pr", "title": "Bump rails"}]'
  answer HopperLaneItems "$(jq -nc --argjson n "$(node o/app#250 '["Owner answer: ok"]' '[]' pr)" '{data: {nodes: [null, $n]}}')"
  next_json
  assert_success
  assert_equal "$(pick '[.ref, .kind, .pr, (.owner_answers | length)] | tostring')" '["o/app#250","pr",null,1]'
}

@test "comments GitHub can't give are an error, not a silent pick" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  answer HopperLaneItems '{"data":{}}'
  run "$HOPPER" lane next o/app --claim --json
  assert_failure 1
  assert_output --partial "GitHub's answer about the comments of o/app's candidates isn't what hopper expects"
  [ "$(count_op HopperSetOption)" = 0 ]
  [ ! -e "$LOCK" ]
}

TLS_TIMEOUT='Post "https://api.github.com/graphql": net/http: TLS handshake timeout'

@test "comments of a wrong type are an error before anything is claimed (#154)" {
  with_project '[{"ref": "o/app#1", "status": "Todo"}]'
  answer HopperLaneItems '{"data":{"nodes":[{"id":"C_o/app#1","comments":{"nodes":"x"}}]}}'
  run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_equal "$status" 1
  assert_equal "$output" ''
  [[ "$stderr" == *"can't order the items of o/app"* ]] || false
  run ! grep -q mutation "$MOCK_GH_LOG"
}

@test "a read that fails once is tried again, and the claim goes on (#149)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  answer_exit HopperProject.1 1 "$TLS_TIMEOUT"
  answer_exit HopperLaneItems.1 1 'gh: HTTP 502'
  run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_success
  assert_equal "$(pick '[.ref, .claimed] | tostring')" '["o/app#1",true]'
  assert_equal "$stderr" ''
  assert_equal "$(count_op HopperProject)" 2
  # The IDs go on stdin, so they must be sent again.
  assert_equal "$(grep -c '^input=.*"ids":\["C_o/app#1"\]' "$MOCK_GH_LOG")" 2
  assert_equal "$(count_op HopperSetOption)" 1
}

@test "GitHub can't be reached: exit 4 after 3 tries, with its own error, and nothing claimed (#149)" {
  local op
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  for op in HopperLaneItems HopperProject; do
    answer_exit "$op" 1 "$TLS_TIMEOUT"
    : >"$MOCK_GH_LOG"
    run --separate-stderr "$HOPPER" lane next o/app --claim --json
    assert_failure 4
    assert_output ''
    [[ "$stderr" == "$TLS_TIMEOUT"$'\n'"hopper: can't reach GitHub to read "* ]] || false
    assert_equal "$(grep -c '^--- call' "$MOCK_GH_LOG")" "$([ "$op" = HopperProject ] && echo 3 || echo 4)"
    assert_equal "$(count_op HopperSetOption)" 0
    [ ! -e "$LOCK" ]
  done
  # Only a lane has a use for the code.
  run "$HOPPER" list --all
  assert_failure 1
  assert_output --partial "can't reach GitHub to read project 1 of o"
}

@test "GitHub refuses a read: one try, exit 1, and its own error (#149)" {
  local code
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  for code in 401 403; do
    answer_exit HopperLaneItems 1 "gh: no (HTTP $code)"
    : >"$MOCK_GH_LOG"
    run "$HOPPER" lane next o/app --claim --json
    assert_failure 1
    assert_output "gh: no (HTTP $code)
hopper: can't read the comments of o/app's candidates; check gh auth status and try again."
    assert_equal "$(grep -c '^--- call' "$MOCK_GH_LOG")" 2
  done
}

@test "a claim's write whose answer is lost is sent once, and is exit 1 (#149)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  answer_exit HopperSetOption 1 "$TLS_TIMEOUT"
  run "$HOPPER" lane next o/app --claim --json
  assert_failure 1
  assert_output --partial "couldn't set Status to In progress."
  assert_equal "$(count_op HopperSetOption)" 1
  [ ! -e "$LOCK" ]
}

@test "--claim: In progress and assigned, under the lock, which is released" {
  with_project '[{"id": "I1", "ref": "o/app#1", "priority": "P1"}, {"id": "I2", "ref": "o/app#2", "priority": "P2"}]'
  run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_success
  assert_equal "$(pick '[.ref, .status, .claimed] | tostring')" '["o/app#1","In progress",true]'
  assert_equal "$(writes HopperSetOption)" 'item=I1 field=F_ST option=o_prog'
  grep -q '^arg=--add-assignee$' "$MOCK_GH_LOG"
  [ ! -e "$LOCK" ]
  run "$HOPPER" lane next o/app --claim
  assert_success
  assert_output --partial 'o/app#1'
  assert_output --partial 'claimed'
}

# Run N lanes at once on N Todo items; each must claim a different one, and by the trace no
# lane may take the lock before the last one let go.
race_lanes() { # N
  local n="$1" i items pids=()
  export WRAP="$BATS_TEST_TMPDIR/wrap"
  export HOPPER_LANE_TRACE="$WRAP/trace"
  mkdir -p "$WRAP"
  items="$(jq -nc --argjson n "$n" '[range(1; $n + 1) | {id: "I\(.)", ref: "o/app#\(.)", priority: "P1", status: "Todo"}]')"
  project_page "$items" >"$WRAP/page"
  # A gh whose board read is slow and shows an item claimed once its Status was written:
  # without the lock the lanes would read the board before any claimed, and take the same one.
  cat >"$WRAP/gh" <<'SH'
#!/bin/bash
for a in "$@"; do
  case "$a" in
    'query=query HopperProject'*)
      sleep 0.5
      claimed="$(cd "$WRAP" && ls | sed -n 's/^claimed\.//p' | jq -Rnc '[inputs]')"
      jq --argjson c "$claimed" '.data.repositoryOwner.projectV2.items.nodes[]
        |= if .id as $id | $c | index($id) then .status = {name: "In Progress"} else . end' "$WRAP/page"
      exit 0
      ;;
    item=I*) : >"$WRAP/claimed.${a#item=}" ;;
  esac
done
exec "$REPO_ROOT/test/fixtures/bin/gh" "$@"
SH
  chmod +x "$WRAP/gh"
  export HOPPER_GH="$WRAP/gh"
  for ((i = 1; i <= n; i++)); do
    "$HOPPER" lane next o/app --claim --json >"$WRAP/out$i" 2>"$WRAP/err$i" &
    pids+=($!)
  done
  for i in "${pids[@]}"; do wait "$i"; done
  cat "$WRAP/trace"
  assert_equal "$(cat "$WRAP"/out* | jq -r .ref | sort | tr '\n' ' ')" \
    "$(for ((i = 1; i <= n; i++)); do printf 'o/app#%s ' "$i"; done)"
  assert_equal "$(grep -c ' lock ' "$WRAP/trace")" "$n"
  awk '$3 == "lock" { if (held) bad = 1; held = $2 }
    $3 != "lock" && $2 != held { bad = 1 }
    $3 == "release" { held = "" }
    END { exit bad || held }' "$WRAP/trace"
  [ ! -e "$LOCK" ]
}

@test "two lanes claiming at once get different items" {
  race_lanes 2
}

@test "two lanes at once get different items when mkdir reports success to both (#51)" {
  use_lying_mkdir
  race_lanes 2
}

@test "three lanes at once and a dead holder's lock: one at a time (#27)" {
  local dead
  sleep 0 &
  dead=$!
  wait "$dead"
  mkdir -p "$LOCK"
  : >"$LOCK/pid.$dead"
  use_lying_mkdir
  race_lanes 3
}

@test "lock: a live holder keeps the lock when mkdir reports success (#51)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  use_lying_mkdir
  export HOPPER_LANE_TRACE="$BATS_TEST_TMPDIR/trace"
  mkdir -p "$LOCK"
  : >"$LOCK/pid.$$"
  HOPPER_LANE_LOCK_WAIT=1 run "$HOPPER" lane next o/app --claim --json
  assert_failure 4
  assert_output --partial "another hopper command is holding the lock for o/app"
  assert_equal "$(ls "$LOCK")" "pid.$$"
  [ "$(count_op HopperProject)" = 0 ]
  # It never had the lock, so it traces neither taking it nor letting go.
  assert_equal "$(cut -d ' ' -f 3- "$HOPPER_LANE_TRACE")" gave-up
}

@test "lock: a lane whose new lock was cleared and retaken before its mark backs off (#27)" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  use_pausing_mkdir "$LOCK"
  HOPPER_LANE_LOCK_WAIT=1 "$HOPPER" lane next o/app --claim --json >"$BATS_TEST_TMPDIR/out" 2>&1 &
  local lane=$! rc=0
  wait_for_file "$GATE/made"
  # Another waiter clears the folder as a dead lane's, and a third lane takes the lock.
  rmdir "$LOCK"
  mkdir "$LOCK"
  : >"$LOCK/pid.$$"
  : >"$GATE/go"
  wait "$lane" || rc=$?
  assert_equal "$rc" 4
  assert_equal "$(ls "$LOCK")" "pid.$$"
  [ "$(count_op HopperProject)" = 0 ]
}

@test "lock: a trace that can't be written doesn't stop the claim" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  HOPPER_LANE_TRACE="$BATS_TEST_TMPDIR/none/trace" run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_success
  assert_equal "$stderr" ""
}

@test "lock: a live holder makes a lane wait, then give up without touching the lock" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  mkdir -p "$LOCK"
  : >"$LOCK/pid.$$"
  HOPPER_LANE_LOCK_WAIT=1 run "$HOPPER" lane next o/app --claim --json
  assert_failure 4
  assert_output --partial "another hopper command is holding the lock for o/app"
  [ -e "$LOCK/pid.$$" ]
  [ "$(count_op HopperProject)" = 0 ]
  rm -f "$LOCK/pid.$$"
  rmdir "$LOCK"
}

@test "lock: a dead holder's lock is taken over and released" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  local dead
  sleep 0 &
  dead=$!
  wait "$dead"
  mkdir -p "$LOCK"
  : >"$LOCK/pid.$dead"
  HOPPER_LANE_LOCK_WAIT=2 run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_success
  assert_equal "$(pick .claimed)" true
  [ ! -e "$LOCK" ]
}

@test "lock: a lock with no pid file gets 5 seconds before it counts as abandoned" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  mkdir -p "$LOCK"
  HOPPER_LANE_LOCK_WAIT=1 run "$HOPPER" lane next o/app --claim --json
  assert_failure 4
  [ -d "$LOCK" ]
  HOPPER_LANE_LOCK_WAIT=8 run --separate-stderr "$HOPPER" lane next o/app --claim --json
  assert_success
  [ ! -e "$LOCK" ]
  HOPPER_LANE_LOCK_WAIT=x run "$HOPPER" lane next o/app --claim
  assert_failure 2
}

# ---- the lane's name and record (#41) ------------------------------------------------------

claims() { jq -r 'select(.kind == "claimed") | "\(.repo) \(.ref) \(.notify) | \(.text)"' "$XDG_STATE_HOME/hopper/events.jsonl"; }
lane_of() { jq -r .lane "$XDG_STATE_HOME/hopper/lanes/$1.json"; } # owner/repo/number

@test "--claim --lane: the claimed event and the record, and only JSON on stdout" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run --separate-stderr "$HOPPER" lane next o/app --claim --lane lane-2 --json
  assert_success
  assert_equal "$stderr" ""
  assert_equal "$(pick '[.ref, .claimed] | tostring')" '["o/app#1",true]'
  assert_equal "$(claims)" 'o/app o/app#1 false | o/app#1 claimed by lane-2'
  assert_equal "$(lane_of o/app/1)" lane-2
  [ ! -e "$LOCK" ]
}

@test "no --claim, or nothing to take: no event and no record" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  next_json
  assert_success
  with_project '[]'
  run "$HOPPER" lane next o/app --claim --lane lane-1
  assert_failure 3
  [ ! -e "$XDG_STATE_HOME/hopper/events.jsonl" ]
  [ ! -e "$XDG_STATE_HOME/hopper/lanes/o/app" ]
}

@test "the lane's name: --lane, REX_PAIR_LANE, REX_BLOCK, HOPPER_LANE; an unusable one is skipped" {
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  export REX_PAIR_LANE=3 REX_BLOCK=block:01a-b HOPPER_LANE=mine
  "$HOPPER" lane next o/app --claim --lane x.1
  assert_equal "$(lane_of o/app/1)" x.1
  "$HOPPER" lane next o/app --claim
  assert_equal "$(lane_of o/app/1)" lane-3
  REX_PAIR_LANE='3 4' "$HOPPER" lane next o/app --claim
  assert_equal "$(lane_of o/app/1)" block:01a-b
  unset REX_PAIR_LANE
  REX_BLOCK='' "$HOPPER" lane next o/app --claim
  assert_equal "$(lane_of o/app/1)" mine
  unset REX_BLOCK
  HOPPER_LANE="$(printf '%065d' 0)" "$HOPPER" lane next o/app --claim
  assert_equal "$(lane_of o/app/1)" null
}

@test "a lane's next claim replaces its record, in that repo only" {
  with_project '[{"id": "I1", "ref": "o/app#1"}, {"id": "I2", "ref": "o/app#2"}, {"id": "I3", "ref": "o/app#3"},
    {"id": "I4", "ref": "o/app#4"}, {"id": "I5", "ref": "o/web#5"}]'
  "$HOPPER" claim 2 --lane lane-2
  "$HOPPER" claim 3
  "$HOPPER" claim o/web#5 --lane lane-1
  "$HOPPER" claim 4 --lane lane-1
  "$HOPPER" lane next o/app --claim --lane lane-1
  assert_equal "$(cd "$XDG_STATE_HOME/hopper/lanes" && find . -name '*.json' | sort | paste -sd ' ' -)" \
    './o/app/1.json ./o/app/2.json ./o/app/3.json ./o/web/5.json'
  # A second unnamed claim leaves the first.
  "$HOPPER" claim 4
  assert_equal "$(lane_of o/app/3)" null
}

@test "--lane: a bad name, a missing one, or no --claim is exit 2 before any gh call" {
  run "$HOPPER" lane next o/app --claim --lane 'a/b'
  assert_failure 2
  run "$HOPPER" lane next o/app --claim --lane --json
  assert_failure 2
  run "$HOPPER" lane next o/app --claim --lane
  assert_failure 2
  run "$HOPPER" lane next o/app --lane lane-1
  assert_failure 2
  assert_output --partial '--lane only goes with --claim'
  [ ! -s "$MOCK_GH_LOG" ]
}

# ---- train settings ------------------------------------------------------------------------

settings_answer() { # JQ-FILTER
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer api-rest "$(jq -c "$1" "$EXAMPLE")"
}

@test "train settings: the committed settings, validated, as JSON and as a line" {
  settings_answer .
  run --separate-stderr "$HOPPER" train settings o/app --json
  assert_success
  assert_equal "$(jq -c '[.repo, .branch, .settings.lanes]' <<<"$output")" \
    '["o/app","main",{"count":5,"reviewer":"codex","fallback":["agy"],"reviewers":["codex","agy"]}]'
  grep -qx 'arg=repos/o/app/contents/.hopper/conductor.json?ref=main' "$MOCK_GH_LOG"
  run "$HOPPER" train settings
  assert_output 'o/app (main): valid; lanes 5, reviewers codex, agy'
  settings_answer 'del(.lanes.fallback)'
  run "$HOPPER" train settings o/app
  assert_output 'o/app (main): valid; lanes 5, reviewers codex'
  settings_answer '.lanes.fallback = []'
  run "$HOPPER" train settings o/app
  assert_output 'o/app (main): valid; lanes 5, reviewers codex'
}

@test "train settings: lanes.reviewers gives the same order as reviewer and fallback, under both names (#218)" {
  local old
  settings_answer '.lanes = {count: 5, reviewer: "agy", fallback: ["codex", "claude"]}'
  run --separate-stderr "$HOPPER" train settings o/app --json
  assert_success
  old="$(jq -cS .settings <<<"$output")"
  settings_answer '.lanes = {count: 5, reviewers: ["agy", "codex", "claude"]}'
  run --separate-stderr "$HOPPER" train settings o/app --json
  assert_success
  assert_equal "$(jq -cS .settings <<<"$output")" "$old"
  # reviewer and fallback are for a rex-pair that doesn't know reviewers yet.
  assert_equal "$(jq -c '.settings.lanes | [.reviewers, .reviewer, .fallback]' <<<"$output")" \
    '[["agy","codex","claude"],"agy",["codex","claude"]]'
  run "$HOPPER" train settings o/app
  assert_output 'o/app (main): valid; lanes 5, reviewers agy, codex, claude'
}

@test "train settings: missing, unreadable or invalid settings are errors" {
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer_exit api-rest 1 'gh: Not Found (HTTP 404)'
  run "$HOPPER" train settings o/app --json
  assert_failure 1
  assert_output --partial "o/app has no .hopper/conductor.json on main"
  answer_exit api-rest 1 'connection reset'
  run "$HOPPER" train settings o/app --json
  assert_failure 1
  assert_output --partial "can't read .hopper/conductor.json from o/app"
  answer_exit api-rest 0
  rm -f "$MOCK_GH_DIR/api-rest.err"
  settings_answer '.version = 2 | .lanes.count = 50'
  run "$HOPPER" train settings o/app --json
  assert_failure 1
  assert_output --partial "version must be 1"
  assert_output --partial "lanes.count must be a whole number from 1 to 20"
  run "$HOPPER" train settings 'o/app#1'
  assert_failure 2
}
