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
