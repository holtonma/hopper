# shellcheck shell=bash
# hopper lane next, for scripts/same-output.
# shellcheck disable=SC2016,SC2034 # jq programs and Markdown; COMMAND is read by scripts/same-output
COMMAND="lane next"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

# What GitHub says about the items: comments and pull requests by content ID (C_owner/repo#N).
about() { # JQ-PROGRAM that gives {"C_...": {comments: [BODY...], prs: [...]}}
  answer HopperLaneItems "$(jq -nc "$1"' | {data: {nodes: [null, (to_entries[]
    | {__typename: "Issue", id: .key,
       comments: {nodes: [null, (.value.comments // [] | to_entries[] | {body: .value, createdAt: "2026-12-0\(.key + 1)T10:00:00Z"})]},
       closedByPullRequestsReferences: {nodes: (.value.prs // [])}})]}}')"
}

case_the_order() {
  # What is taken is out of the next board, so that the whole order shows.
  local items='[
    {"id": "A", "ref": "o/app#1", "priority": "P2"},
    {"id": "B", "ref": "O/App#2", "priority": "p0", "labels": ["Ready-For-Claude", "bug"]},
    {"id": "C", "ref": "o/app#3", "labels": ["ready-for-claude"]},
    {"id": "D", "ref": "o/app#4", "priority": "P3", "queue": 2, "status": "Todo"},
    {"id": "E", "ref": "o/app#5", "priority": "P1", "queue": 2},
    {"id": "F", "ref": "o/app#6", "kind": "pr", "queue": 1.5},
    {"id": "G", "ref": "o/app#7", "priority": "P0", "labels": ["Needs-Owner"]},
    {"id": "H", "ref": "o/app#8", "priority": "P0", "labels": ["owner-task"], "queue": 1},
    {"id": "I", "ref": "o/app#9", "labels": ["store-release"]},
    {"id": "J", "ref": "o/app#10", "labels": ["bug", "WONTFIX"]},
    {"id": "K", "ref": "o/app#11", "priority": "P0", "archived": true},
    {"id": "L", "ref": "o/app#12", "priority": "P0", "state": "CLOSED"},
    {"id": "M", "ref": "o/app#13", "priority": "P0", "status": "In review"},
    {"id": "N", "ref": "o/app#14", "priority": "P0", "blocked_by": [{"ref": "o/app#1"}]},
    {"id": "O", "ref": "o/web#15", "priority": "P0"},
    {"id": "P", "ref": "o/app#16"},
    {"id": "Q", "ref": "o/app#17", "priority": "P3"}]' n
  for n in 0 17 3 6 5 4 2 14 1 16; do
    items="$(jq -c --arg n "#$n" 'map(if .ref | endswith($n) then .status = "In Progress" else . end)' <<<"$items")"
    board "$items"
    about '{"C_o/app#17": {comments: ["Train bump: CI failed"]}, "C_o/app#3": {comments: ["x", "\r\n Train bump: y", "No longer waiting: z"]},
      "C_o/app#16": {comments: ["Train bump: CI", "Fixed."]}}'
    hopper_run lane next o/app
    hopper_run lane next O/APP --json
  done
  hopper_run lane next o/none
  hopper_run lane next o/none --claim --json
}

case_what_the_comments_say() {
  local first
  for first in '"Duet prep:\n**Verdict:** Ready-For-Claude\nPlanned at: ABCDEF0"' \
    '"Duet prep (supersedes the one from 2026-12-01):\r\n> - _Verdict_: `needs-owner`.\r\n- **Planned at**: `0123456789abcdef` (main)"' \
    '"Duet prep:\n Verdict: ready\n　Planned at: abcdef0 "' \
    '"Duet prep:\nno Verdict: a\nVerdict: b\nVerdict: c\nPlanned at: abcdef0x\nPlanned at: abcdef1"' \
    '"Duet prep (supersedes the one from 1 May):\nVerdict: x"' '"  Duet prep:  \nx"' '"Duet prep"' '""' '"Train bump: a\r\nb"'; do
    board '[{"id": "A", "ref": "o/app#1", "labels": ["x", "Needs-Owner-Not", "Ready-for-Claude"]}]'
    about '{"C_o/app#1": {comments: ["before", "Owner answer: early", '"$first"']}}'
    hopper_run lane next o/app --json
    about '{"C_o/app#1": {comments: ['"$first"', "Use <b> & \"blue\".\r\n\ttab", "Lane park: q", "\n Owner answer: yes", "Merged in abcdef0.",
      "Merged in abcdef0. Thanks", "Implemented in #3", "Shipped", "Train revert: r", "Train exclusion: e", "Duet prepared"]}}'
    hopper_run lane next o/app --json
    about '{"C_o/app#1": {comments: ['"$first"', "a", "Owner answer: b", "Duet prep:", "\u0001c\u007f", "Train bump: d"]}}'
    hopper_run lane next o/app --json
  done
}

case_pull_requests() {
  local prs
  for prs in '[p(7; "OPEN"; "2026-12-01"; false; "o/app")]' \
    '[p(7; "OPEN"; "2026-12-01"; false; "O/App"), p(8; "OPEN"; "2026-12-02"; false; "o/app"), p(9; "OPEN"; "2026-12-02"; false; "o/app")]' \
    '[null, p(7; "MERGED"; "2026-12-01"; false; "o/app"), p(8; "OPEN"; "2026-12-02"; true; "o/app"), p(9; "OPEN"; "2026-12-02"; false; "o/web")]'; do
    board '[{"id": "A", "ref": "o/app#1", "priority": "P1"}]'
    about 'def p($n; $s; $at; $fork; $r): {number: $n, url: "https://github.com/\($r)/pull/\($n)", state: $s, isDraft: ($n == 8),
        isCrossRepository: $fork, headRefName: "fix/\($n)", createdAt: $at, repository: {nameWithOwner: $r}};
      {"C_o/app#1": {prs: '"$prs"'}}'
    hopper_run lane next o/app
    hopper_run lane next o/app --json
  done
}

case_claims() {
  board
  about '{"C_o/app#1": {comments: ["Duet prep:\nVerdict: ready", "Go."]}}'
  hopper_run lane next o/app --claim
  hopper_run lane next o/app --claim --json
  hopper_run lane next O/APP --claim --lane lane-1 --json
  export REX_BLOCK=block:1
  hopper_run lane next o/app --claim
  export HOPPER_LANE=h
  hopper_run lane next o/app --claim
  export REX_PAIR_LANE=2
  hopper_run lane next o/app --claim
  export REX_PAIR_LANE='a b' HOPPER_LANE=
  hopper_run lane next o/app --claim
  hopper_run lane next o/web --claim --lane block:1
  board '[{"id": "P5", "ref": "o/app#5", "kind": "pr", "priority": "P2", "queue": 4.5}]'
  hopper_run lane next o/app --claim --json
}

case_usage() {
  board
  hopper_run lane
  hopper_run lane nope
  hopper_run lane --help
  hopper_run lane next
  hopper_run lane next app
  hopper_run lane next o/app/x
  hopper_run lane next o/app o/web
  hopper_run lane next o/app --lane
  hopper_run lane next o/app --lane lane-1
  hopper_run lane next o/app --claim --lane 'a b'
  hopper_run lane next o/app --claim --lane ''
  hopper_run lane next o/app --nope
  hopper_run lane next '' --json
}

case_failures() {
  board
  failing 'HopperProject HopperLaneItems HopperSetOption issue-edit' lane next o/app --claim --lane lane-1
  failing 'HopperProject HopperLaneItems' lane next o/app
  export HOPPER_RETRY_SECONDS=0
  local op text
  for op in HopperProject HopperLaneItems HopperSetOption; do
    answer_exit "$op" 1 'gh: HTTP 502'
    hopper_run lane next o/app --claim --json
    rm "$MOCK_GH_DIR/$op.exit" "$MOCK_GH_DIR/$op.err"
    rm -f "$MOCK_GH_DIR"/.count.*
  done
  for text in '{}' '{"data":{"nodes":null}}' '{"data":{"nodes":{}}}'; do
    answer HopperLaneItems "$text"
    hopper_run lane next o/app --claim
  done
  board
  locked lane-locks/o/app.lock lane next o/app --claim
  locked lanes/o/app.lock lane next o/app --claim
  no_state /lane-locks/o lane next o/app --claim
  no_fields
  hopper_run lane next o/app --claim
  bare_board
  hopper_run lane next o/app --claim
}
