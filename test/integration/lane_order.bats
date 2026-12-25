#!/usr/bin/env bats
# The order that lanes take items in, as hopper map and hopper desk brief show it, is that of lane next: all
# three use Order in cli/internal/candidates (#101, #347), the map without the items' comments, lane next and
# the desk brief with them. This compares them.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  answer HopperLaneItems '{"data":{"nodes":[]}}'
}

# Ties in everything, places with decimals, every label that holds an item back, and what no lane takes.
BOARD='[
  {"id": "A", "ref": "o/app#1", "priority": "P2"},
  {"id": "B", "ref": "O/App#2", "priority": "p0", "labels": ["Ready-For-Claude"]},
  {"id": "C", "ref": "o/app#3", "labels": ["ready-for-claude", "bug"]},
  {"id": "D", "ref": "o/app#4", "priority": "P3", "queue": 2},
  {"id": "E", "ref": "o/app#5", "priority": "P1", "queue": 2, "status": "Todo"},
  {"id": "F", "ref": "o/app#6", "priority": "P0", "queue": 10, "labels": ["ready-for-claude"]},
  {"id": "G", "ref": "o/app#7", "kind": "pr", "priority": "P3", "queue": 1.5},
  {"id": "H", "ref": "o/app#8", "priority": "P0", "labels": ["Needs-Owner"]},
  {"id": "I", "ref": "o/app#9", "priority": "P0", "labels": ["owner-task"], "queue": 1},
  {"id": "J", "ref": "o/app#10", "labels": ["store-release"]},
  {"id": "K", "ref": "o/app#11", "labels": ["WontFix"]},
  {"id": "L", "ref": "o/app#12", "priority": "P0", "blocked_by": [{"ref": "o/app#1"}]},
  {"id": "M", "ref": "o/app#13", "priority": "P0", "archived": true},
  {"id": "N", "ref": "o/app#14", "priority": "P0", "state": "CLOSED"},
  {"id": "O", "ref": "o/app#15", "priority": "P0", "status": "In review"},
  {"id": "P", "ref": "o/web#16", "priority": "P0"},
  {"id": "Q", "ref": "o/app#17", "priority": "P2"},
  {"id": "R", "ref": "o/app#18"}]'

# What lane next takes when each item is taken in turn: REF WHY, one per line.
taken_in_turn() { # ITEMS
  local items="$1" got
  while :; do
    with_project "$items"
    got="$("$HOPPER" lane next o/app --json 2>/dev/null)" || return 0
    jq -r '"\(.ref) \(.why)"' <<<"$got"
    items="$(jq -c --arg ref "$(jq -r .ref <<<"$got")" 'map(if .ref == $ref then .status = "In Progress" else . end)' <<<"$items")"
  done
}

# What is under Next for o/app in the JSON that the map or the brief prints.
next_of() { # JQ
  jq -r "$1"' | select(.repo | ascii_downcase == "o/app") | .next[] | "\(.ref) \(.why)"'
}

# The whole order in pieces: what is before has been taken. The map and the brief show only the first few.
in_pieces() { # JQ COMMAND...
  local items="$BOARD" got jq="$1"
  shift
  while :; do
    with_project "$items"
    got="$("$HOPPER" "$@" --json | next_of "$jq")"
    [ -n "$got" ] || return 0
    printf '%s\n' "$got"
    items="$(jq -c --arg got "$got" '($got | split("\n") | map(split(" ")[0])) as $taken
      | map(if .ref as $r | $taken | index($r) then .status = "In Progress" else . end)' <<<"$items")"
  done
}

@test "the map's order is that of lane next (#97)" {
  local want
  want="$(taken_in_turn "$BOARD")"
  assert_equal "$(head -n 3 <<<"$want" | paste -sd ' ' -)" 'o/app#7 queue o/app#5 queue o/app#4 queue'
  assert_equal "$(wc -l <<<"$want" | tr -d ' ')" 9
  assert_equal "$(in_pieces '.repos[] | {repo, next: .hopper.next}' map)" "$want"
}

@test "the desk brief's order is that of lane next, with items that a train sent back (#97)" {
  local want
  answer HopperLaneItems "$(jq -nc '{data: {nodes: [
    ["#18", "Train bump: t-1\n\nCI failed."], ["#4", "Duet prep:", "\r\n Train bump: t-2", "No longer waiting: o/app#3 shipped."],
    ["#17", "Train bump: t-1", "Owner answer: go on"], ["#1", "The Train bump: was wrong"], ["#8", "Train bump: t-1"]]
    | map(. as $n | {__typename: "Issue", id: "C_o/app\(.[0])", comments: {nodes: [$n[1:][] | {body: ., createdAt: "2026-12-10T10:00:00Z"}]}})}}')"
  want="$(taken_in_turn "$BOARD")"
  assert_equal "$(head -n 3 <<<"$want" | paste -sd ' ' -)" 'o/app#4 bump o/app#18 bump o/app#7 queue'
  assert_equal "$(in_pieces '.repos[]' desk brief)" "$want"
}
