#!/usr/bin/env bats
# Each test edits its own copy of SETTINGS, which comes from setup.
# shellcheck disable=SC2030,SC2031
# hopper map --json: the snapshot of every repo, from the board and a fake trains folder.

load '../helpers'
bats_require_minimum_version 1.5.0

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  STATE="$XDG_STATE_HOME/hopper/trains"
  # Open around the clock, whatever the date.
  SETTINGS="$(jq -c '
    .windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]
    | .windows.timezone = "UTC" | .windows.blackouts = []' "$EXAMPLE")"
  with_project '[]'
}

# REPO with trains on, its settings cached, and a last check with CARS.
enable() { # REPO [CARS-JSON] [JQ-EDIT of the check]
  mkdir -p "$STATE/$1"
  printf 'main\n' >"$STATE/$1/enabled"
  printf '%s\n' "$SETTINGS" >"$STATE/$1/settings.json"
  jq -nc --argjson cars "${2:-[]}" '{window: {open: true, reason: null}, settings_errors: [],
    ready: ($cars | map(select(.ready)) | length), checked_at: 1796000000, cars: $cars}' |
    jq -c "${3:-.}" >"$STATE/$1/last-check.json"
}
train() { # REPO ID STATE-JSON
  mkdir -p "$STATE/$1/runs/$2"
  jq -c --arg id "$2" '{id: $id} + .' <<<"$3" >"$STATE/$1/runs/$2/state.json"
}
map() { run --separate-stderr "$HOPPER" map --json "$@"; }
pick() { jq -c "$1" <<<"$output"; }

@test "an enabled repo with an open train, from one board read, writing nothing" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "title": "One", "status": "Todo", "queue": 1, "priority": "P2"},
    {"id": "I2", "ref": "o/app#2", "title": "Two", "status": "In Progress", "queue": 2},
    {"id": "I3", "ref": "o/app#3", "status": "In review"},
    {"id": "I4", "ref": "o/app#4", "status": "Needs you"},
    {"id": "I5", "ref": "o/app#5", "status": "Done"}]'
  enable o/app '[
    {"pr": "o/app#10", "item": "o/app#3", "url": "u10", "title": "t", "ready": true, "reasons": []},
    {"pr": "o/app#11", "item": null, "url": "u11", "title": "t", "ready": false, "reasons": ["touches nginx/x"]}]'
  train o/app 20261211-1 '{"status": "shipped", "merged_at": "2026-12-11T10:00:00Z",
    "merged_day": "2026-12-11", "shipped_at": "2026-12-11T10:09:00Z"}'
  train o/app 20261211-2 '{"status": "open", "phase": "ci", "release": {"pr": 90}, "cars": [{"number": 10}, {"number": 12}]}'
  local before
  before="$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)"
  map
  assert_success
  assert_equal "$(pick 'del(.generated_at, .repos) + {n: (.repos | length)}')" '{"v":1,"n":1}'
  [[ "$(jq -r .generated_at <<<"$output")" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$ ]] || false
  assert_equal "$(jq -S '.repos[0]' <<<"$output")" "$(jq -nS '{
    repo: "o/app", enabled: true, signal: "go", window: {open: true, reason: null},
    budget: {today: 0, per_day: 10},
    hopper: {queued: 1, in_progress: 1, in_review: 1, needs_you: 1,
      todo: {takeable: 1, held: {"needs-owner": 0, "owner-task": 0, "store-release": 0, wontfix: 0}},
      next: [{ref: "o/app#1", title: "One", why: "queue", url: "https://github.com/o/app/issues/1"}]},
    lanes: [],
    platform: {checked_at: (1796000000 | todate), ready: [{pr: 10, item: "o/app#3", url: "u10"}],
      parked: [{pr: 11, reasons: ["touches nginx/x"], url: "u11"}]},
    train: {id: "20261211-2", phase: "ci", cars: [10, 12], release_pr: 90},
    last_train: {id: "20261211-1", status: "shipped", when: "2026-12-11T10:09:00Z"},
    destination: {host: "app.example.com", version_url: "https://app.example.com/version", commit: null}}')"
  assert_equal "$(grep -c '^--- call' "$MOCK_GH_LOG")" 1
  assert_equal "$(count_op HopperProject)" 1
  assert_equal "$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)" "$before"
}

@test "a stopped repo, and stop --all" {
  enable o/app
  printf 'why\n2026-12-11T10:00:00Z\n' >"$STATE/o/app/stop"
  enable o/web
  map
  assert_equal "$(pick '[.repos[] | [.repo, .signal]]')" '[["o/app","stop"],["o/web","go"]]'
  rm "$STATE/o/app/stop"
  printf 'all\n' >"$STATE/stop-all"
  map
  assert_equal "$(pick '[.repos[].signal]')" '["stop","stop"]'
}

@test "a repo with trains off is off, whatever an old check says" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In review"}]'
  enable o/app '[{"pr": "o/app#10", "item": "o/app#1", "url": "u", "ready": true, "reasons": []}]'
  rm "$STATE/o/app/enabled"
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.enabled, .signal, .window, .budget, .platform, .train, .hopper.in_review]')" \
    '[false,"off",null,null,{"checked_at":null,"ready":[],"parked":[]},null,1]'
}

@test "a repo with no state at all, on the board or only named with --repo" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo"}]'
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.repo, .signal, .window, .budget, .train, .last_train, .destination, .hopper.todo.takeable]')" \
    '["o/app","off",null,null,null,null,null,1]'
  map --repo o/other
  assert_success
  assert_equal "$(pick '[.repos[] | [.repo, .enabled, .signal, (.hopper | del(.todo, .next) | add), .hopper.next]]')" \
    '[["o/other",false,"off",0,[]]]'
}

@test "repos: one entry whatever the casing, the board's name; --repo limits; archived items don't count" {
  with_project '[
    {"id": "I1", "ref": "O/App#1", "status": "In review"},
    {"id": "I2", "ref": "o/zed#1", "status": "Todo"},
    {"id": "I3", "ref": "o/old#1", "status": "Todo", "archived": true}]'
  enable o/app '[{"pr": "o/app#10", "item": "o/app#1", "url": "u", "ready": true, "reasons": []}]'
  enable o/bare
  map
  assert_equal "$(pick '[.repos[] | [.repo, .enabled]]')" '[["O/App",true],["o/bare",true],["o/zed",false]]'
  assert_equal "$(pick '.repos[0].platform.ready')" '[{"pr":10,"url":"u","item":"O/App#1"}]'
  map --repo o/APP
  assert_equal "$(pick '[.repos[] | [.repo, .hopper.in_review]]')" '[["O/App",1]]'
}

@test "signal: wait when the window is closed now, though the last check saw it open" {
  SETTINGS="$(jq -c '.windows.blackouts =
    [{"from": "2020-01-01T00:00", "to": "2099-01-01T00:00", "why": "Freeze"}]' <<<"$SETTINGS")"
  enable o/app
  map
  assert_equal "$(pick '.repos[0] | [.signal, .window]')" \
    '["wait",{"open":false,"reason":"blackout (Freeze) until 2099-01-01T00:00 UTC"}]'
}

@test "signal: wait when today's budget is spent, also with a lower train budget" {
  local today
  today="$(TZ=UTC date +%Y-%m-%d)"
  enable o/app
  printf '1 %s\n' "$today" >"$STATE/o/app/budget"
  map
  assert_equal "$(pick '.repos[0] | [.signal, .budget]')" '["go",{"today":0,"per_day":1}]'
  train o/app 20261211-1 "{\"status\": \"shipped\", \"merged_day\": \"$today\"}"
  map
  assert_equal "$(pick '.repos[0] | [.signal, .budget]')" '["wait",{"today":1,"per_day":1}]'
}

@test "signal: wait when the repo was never checked, or its settings were broken at the last check" {
  mkdir -p "$STATE/o/app"
  printf 'main\n' >"$STATE/o/app/enabled"
  map
  assert_equal "$(pick '.repos[0] | [.signal, .window, .budget, .platform.ready]')" '["wait",null,null,[]]'
  enable o/app '[]' '.settings_errors = ["bad"] | .window = {open: false, reason: "settings not read"}'
  map
  assert_equal "$(pick '.repos[0] | [.signal, .window]')" '["wait",{"open":false,"reason":"settings not read"}]'
}

@test "todo: each held item counts once, by the first label, and takeable is what lane next takes" {
  local items='[
    {"id": "I1", "ref": "o/app#1", "status": "Todo", "labels": ["needs-owner", "owner-task"]},
    {"id": "I2", "ref": "o/app#2", "status": "Todo", "labels": ["Needs-Owner"]},
    {"id": "I3", "ref": "o/app#3", "status": "Todo", "labels": ["wontfix", "store-release"]},
    {"id": "I4", "ref": "o/app#4", "status": "Todo", "labels": ["wontfix"]},
    {"id": "I5", "ref": "o/app#5", "labels": ["bug"]},
    {"id": "I6", "ref": "o/app#6", "status": "Todo", "kind": "pr"},
    {"id": "I7", "ref": "o/app#7", "status": "Todo", "archived": true},
    {"id": "I8", "ref": "o/app#8", "status": "In Progress"},
    {"id": "I9", "ref": "o/app#9", "status": "Todo", "state": "CLOSED"},
    {"id": "I10", "ref": "o/app#10", "status": "Todo", "labels": ["owner-task"]}]'
  with_project "$items"
  map --repo o/app
  assert_equal "$(pick '.repos[0].hopper.todo')" \
    '{"takeable":2,"held":{"needs-owner":1,"owner-task":2,"store-release":1,"wontfix":1}}'
  local todos
  todos="$("$HOPPER" list --repo o/app --status todo --json | jq length)"
  assert_equal "$(pick '.repos[0].hopper.todo | .takeable + (.held | add)')" "$todos"
  # Without the two takeable ones, lane next has nothing either.
  with_project "$(jq -c 'map(select(.id != "I5" and .id != "I6"))' <<<"$items")"
  map --repo o/app
  assert_equal "$(pick '.repos[0].hopper.todo.takeable')" 0
  run "$HOPPER" lane next o/app
  assert_failure 3
}

@test "next: lane order, at most 5, and titles come out as they are" {
  # shellcheck disable=SC2016 # the title is literal text on purpose
  local title='a "b" $(touch x) `id` \n \\ q'
  with_project "$(jq -nc --arg t "$title" '[
    range(1; 7) | {id: "I\(.)", ref: "o/app#\(.)", priority: "P1", status: "Todo"}]
    + [{id: "I7", ref: "o/app#7", status: "Todo", labels: ["ready-for-claude"]},
       {id: "I8", ref: "o/app#8", status: "Todo", queue: 1, title: $t},
       {id: "I9", ref: "o/app#9", status: "Todo", queue: 0, labels: ["needs-owner"]}]')"
  map
  assert_equal "$(pick '[.repos[0].hopper.next[] | [.ref, .why]]')" \
    '[["o/app#8","queue"],["o/app#7","ready-for-claude"],["o/app#1","priority"],["o/app#2","priority"],["o/app#3","priority"]]'
  assert_equal "$(jq -r '.repos[0].hopper.next[0].title' <<<"$output")" "$title"
}

@test "a damaged last check or settings file counts as missing" {
  enable o/app
  printf '{"cars": [' >"$STATE/o/app/last-check.json"
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.signal, .platform.checked_at]')" '["go",null]'
  printf 'nope' >"$STATE/o/app/settings.json"
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.signal, .destination]')" '["wait",null]'
}

@test "a version URL without a host keeps the repo; a failed revert shows as the last train" {
  SETTINGS="$(jq -c '.deploy.verify.version_url = "https:///version"' <<<"$SETTINGS")"
  enable o/app
  train o/app 20261211-1 '{"status": "revert-failed", "updated": "2026-12-11T10:00:00Z"}'
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.destination.host, .last_train]')" \
    '[null,{"id":"20261211-1","status":"revert-failed","when":"2026-12-11T10:00:00Z"}]'
}

@test "a damaged train state fails, naming the repo, with nothing on stdout" {
  enable o/app
  enable o/web
  train o/web 20261211-1 '{"status": "shipped"}'
  printf '{"id"' >"$STATE/o/web/runs/20261211-1/state.json"
  map
  assert_failure 1
  assert_output ''
  [[ "$stderr" == "hopper: can't read the train state of o/web in "* ]] || false
}

@test "usage: --json is needed, and bad options stop before any read" {
  local args
  for args in '' '--repo o/app' '--json --repo' '--json --repo nope' '--json --all' '--json o/app'; do
    # shellcheck disable=SC2086 # several words on purpose
    run "$HOPPER" map $args
    assert_failure 2
  done
  [ ! -s "$MOCK_GH_LOG" ] || false
  run "$HOPPER" map
  assert_output --partial 'use hopper map --json'
  run "$HOPPER" map --help
  assert_success
  assert_output --partial 'hopper map --json [--repo O/R]'
}
