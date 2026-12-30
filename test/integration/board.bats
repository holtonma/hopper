#!/usr/bin/env bats
# hopper board: it needs a terminal, and its one read of GitHub, board-pulls, only asks.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
}

@test "hopper board without a terminal says so, and asks GitHub nothing" {
  run --separate-stderr "$HOPPER" board </dev/null
  [ "$status" -eq 2 ]
  [ "$stderr" = "hopper: hopper board needs a terminal: run it in a terminal or a Rex pane." ]
  [ ! -s "$MOCK_GH_LOG" ]
}

@test "hopper board takes no arguments" {
  run --separate-stderr "$HOPPER" board o/app </dev/null
  [ "$status" -eq 2 ]
  [ "$stderr" = "hopper: board takes no arguments (see hopper board --help)." ]
}

@test "hopper board --help" {
  run "$HOPPER" board --help
  [ "$status" -eq 0 ]
  [[ "$output" == *"hopper board "*"it only looks"* ]]
}

@test "board-pulls reads a repo's open pull requests with one query, and prints them" {
  answer HopperBoardPulls '{"data":{"repository":{"pullRequests":{"totalCount":2,"nodes":[
    {"number":4,"title":"Fix it","url":"u/4","isDraft":false,"reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}},
    {"number":5,"title":"Try","url":"u/5","isDraft":true,"reviewDecision":null,"commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]}}]}}}}'
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-pulls o/app
  [ "$status" -eq 0 ]
  [ "$(jq -c . <<<"$output")" = '[{"number":4,"title":"Fix it","url":"u/4","draft":false,"checks":"passing","review":"approved"},{"number":5,"title":"Try","url":"u/5","draft":true,"checks":"none","review":""}]' ]
  [ "$(grep -c '^arg=query=' "$MOCK_GH_LOG")" -eq 1 ]
  grep -qx 'arg=query=HopperBoardPulls' "$MOCK_GH_LOG"
  run ! grep -q 'mutation' "$MOCK_GH_LOG"
}

@test "board-pulls fails when GitHub's list isn't whole" {
  answer HopperBoardPulls '{"data":{"repository":{"pullRequests":{"totalCount":2,"nodes":[]}}}}'
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-pulls o/app
  [ "$status" -eq 1 ]
  [ -z "$output" ]
  [[ "$stderr" == "hopper: couldn't read the open pull requests of o/app"*"check gh auth status and try again." ]]
}

@test "board-item reads an issue with one query, and prints it" {
  answer HopperBoardItem '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","number":7,"title":"Fix it","state":"OPEN",
    "createdAt":"2026-12-20T10:00:00Z","body":"Text","author":{"login":"ann"},"labels":{"nodes":[{"name":"bug"}]},
    "comments":{"totalCount":1,"nodes":[{"createdAt":"2026-12-21T10:00:00Z","body":"Yes","author":null}]},
    "closedByPullRequestsReferences":{"nodes":[]}}}}}'
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-item o/app 7
  [ "$status" -eq 0 ]
  [ "$(jq -c '{kind, number, title, state, author, labels, comments, pulls}' <<<"$output")" = '{"kind":"issue","number":7,"title":"Fix it","state":"open","author":"ann","labels":["bug"],"comments":[{"author":"ghost","created_at":"2026-12-21T10:00:00Z","body":"Yes"}],"pulls":[]}' ]
  [ "$(grep -c '^arg=query=' "$MOCK_GH_LOG")" -eq 1 ]
  grep -qx 'arg=query=HopperBoardItem' "$MOCK_GH_LOG"
  grep -qx 'arg=number=7' "$MOCK_GH_LOG"
  run ! grep -q 'mutation' "$MOCK_GH_LOG"
}

@test "board-item takes a repo and a number, and asks GitHub nothing otherwise" {
  for args in "o/app" "o/app x" "-o/app 1" "o/app 0" "o/app 7 8"; do
    # shellcheck disable=SC2086 # the words are the arguments
    run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-item $args
    [ "$status" -eq 2 ]
    [ "$stderr" = "hopper: board-item takes one owner/repo and a number." ]
  done
  [ ! -s "$MOCK_GH_LOG" ]
}

@test "board-items prints the kept board's list and asks GitHub nothing; without one it says so" {
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-items
  [ "$status" -eq 1 ]
  [ "$stderr" = "hopper: no board is kept yet; hopper map --json reads one" ]
  [ ! -s "$MOCK_GH_LOG" ]
  mkdir -p "$XDG_STATE_HOME/hopper/map"
  printf '%s\n' '{"owner":"o","project":"1","tried_at":1,"read_at":1,"error":null,"board":{"project_id":"P","title":"H","url":"u","fields":[],"items":[
    {"item_id":"I1","content_id":"C1","kind":"issue","repo":"o/app","number":1,"ref":"o/app#1","title":"One","url":"u/1","state":"OPEN","labels":[],"labels_cut":false,"priority":"P1","status":null,"board_status":null,"queue":2,"archived":false,"position":0,"blockers":[]},
    {"item_id":"I2","content_id":"C2","kind":"issue","repo":"o/app","number":2,"ref":"o/app#2","title":"Two","url":"u/2","state":"CLOSED","labels":[],"labels_cut":false,"priority":null,"status":"Done","board_status":null,"queue":null,"archived":false,"position":1,"blockers":[]}]}}' \
    >"$XDG_STATE_HOME/hopper/map/board.json"
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-items
  [ "$status" -eq 0 ]
  [ "$(jq -c 'map({ref, priority, queue})' <<<"$output")" = '[{"ref":"o/app#1","priority":"P1","queue":2}]' ]
  [ ! -s "$MOCK_GH_LOG" ]
  run --separate-stderr "$REPO_ROOT/.build/hopper-cli" board-items x
  [ "$status" -eq 2 ]
}
