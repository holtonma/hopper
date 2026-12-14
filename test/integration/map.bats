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
  assert_equal "$(pick 'del(.generated_at, .repos) + {n: (.repos | length)}')" '{"v":2,"n":1}'
  [[ "$(jq -r .generated_at <<<"$output")" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$ ]] || false
  assert_equal "$(jq -S '.repos[0]' <<<"$output")" "$(jq -nS '{
    repo: "o/app", enabled: true, signal: "go", window: {open: true, reason: null},
    budget: {today: 0, per_day: 10},
    hopper: {queued: 1, in_progress: 1, in_review: 1, needs_you: 1, waiting: 0, waiting_items: [],
      todo: {takeable: 1, held: {"needs-owner": 0, "owner-task": 0, "store-release": 0, wontfix: 0}},
      next: [{ref: "o/app#1", title: "One", why: "queue", url: "https://github.com/o/app/issues/1"}]},
    lanes: [],
    platform: {checked_at: (1796000000 | todate), ready: [{pr: 10, title: "t", item: "o/app#3", url: "u10"}],
      parked: [{pr: 11, title: "t", item: null, reasons: ["touches nginx/x"], url: "u11"}]},
    train: {id: "20261211-2", phase: "ci", since: null, working: false, release_pr: 90,
      cars: [{pr: 10, title: null, item: null, url: null}, {pr: 12, title: null, item: null, url: null}]},
    assembling: null,
    last_train: {id: "20261211-1", status: "shipped", when: "2026-12-11T10:09:00Z", merge_only: false, cars: [], cause: null},
    merge_only: false,
    destination: {host: "app.example.com", version_url: "https://app.example.com/version", commit: null}}')"
  assert_equal "$(grep -c '^--- call' "$MOCK_GH_LOG")" 1
  assert_equal "$(count_op HopperProject)" 1
  assert_equal "$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)" "$before"
}

# A busy record, as assemble and depart keep it, of a process that lives: this one, or PID.
busy() { # REPO TRAIN assemble|depart SINCE [TESTING-JSON] [PID] [STARTED]
  local pid="${6:-$$}"
  jq -nc --arg id "$2" --arg doing "$3" --arg since "$4" --argjson testing "${5:-[]}" --argjson pid "$pid" \
    --arg s "${7:-$(LC_ALL=C TZ=UTC ps -o lstart= -p "$pid" | tr -s ' ')}" \
    '{train: $id, doing: $doing, since: $since, testing: $testing, pid: $pid, started: $s}' >"$STATE/$1/busy.$pid.json"
}

@test "titles: every ready, parked and travelling car has its own, or null (#111)" {
  with_project '[{"id": "I3", "ref": "O/App#3", "status": "In review"}]'
  enable o/app '[
    {"pr": "o/app#10", "item": "o/app#3", "url": "u10", "title": "a <b> &amp; b", "ready": true, "reasons": []},
    {"pr": "o/app#11", "item": "o/app#4", "url": "u11", "title": "", "ready": true, "reasons": []},
    {"pr": "o/app#12", "item": "o/app#12", "url": "u12", "title": "Bump x", "ready": false, "reasons": ["draft"]},
    {"pr": "o/app#13", "item": null, "url": "u13", "title": 7, "ready": false, "reasons": ["draft"]}]'
  train o/app 20261211-2 '{"status": "open", "phase": "ci", "release": {"pr": 90}, "cars": [
    {"number": 20, "title": "A page", "item": "o/app#3", "url": "u20"}, {"number": 21}]}'
  map
  assert_success
  assert_equal "$(pick '.repos[0].platform | [.ready[], .parked[] | [.pr, .title, .item]]')" \
    '[[10,"a <b> &amp; b","O/App#3"],[11,null,"o/app#4"],[12,"Bump x","o/app#12"],[13,null,null]]'
  assert_equal "$(pick '.repos[0].train.cars')" \
    '[{"pr":20,"title":"A page","item":"O/App#3","url":"u20"},{"pr":21,"title":null,"item":null,"url":null}]'
}

@test "train: since when it is at its stop, also one it came back to (#111)" {
  enable o/app
  since() { # JQ-EDIT of an open train's state
    train o/app 20261211-2 "$(jq -nc '{status: "open", created: "C", release: {pr: 90}, cars: []}' | jq -c "$1")"
    map
    pick '.repos[0].train.since'
  }
  assert_equal "$(since '.phase = "assembled"')" '"C"'
  assert_equal "$(since '.phase = "ci" | .stops = {gate: "G", ci: "I"}')" '"I"'
  assert_equal "$(since '.phase = "ci" | .stops = {ci: "I"} | .phase_at = "P"')" '"P"'
  assert_equal "$(since '.phase = "ci"')" null
}

@test "working: only while a live depart process has the train (#111)" {
  enable o/app
  train o/app 20261211-2 '{"status": "open", "phase": "ci", "release": {"pr": 90}, "cars": []}'
  working() { map && pick '.repos[0] | [.train.working, .assembling]'; }
  assert_equal "$(working)" '[false,null]'
  busy o/app 20261211-2 depart 2026-12-11T10:00:00Z
  assert_equal "$(working)" '[true,null]'
  busy o/app 20261211-1 depart 2026-12-11T10:00:00Z # another train's
  assert_equal "$(working)" '[false,null]'
  busy o/app 20261211-2 assemble 2026-12-11T10:00:00Z
  assert_equal "$(working)" '[false,null]'
  busy o/app 20261211-2 depart 2026-12-11T10:00:00Z '[]' "$$" 'Thu Jan 1 00:00:00 1970' # the pid is another process's now
  assert_equal "$(working)" '[false,null]'
  printf '{"pid"' >"$STATE/o/app/busy.$$.json"
  assert_equal "$(working)" '[false,null]'
  rm "$STATE/o/app/busy.$$.json"
  busy o/app 20261211-2 depart 2026-12-11T10:00:00Z '[]' 999999999 x
  assert_equal "$(working)" '[false,null]'
  # Two at once: each counts for its own train.
  sleep 30 3>&- &
  local other=$!
  busy o/app 20261211-2 depart 2026-12-11T10:00:00Z '[]' "$other"
  busy o/app 20261211-1 depart 2026-12-11T09:00:00Z
  assert_equal "$(working)" '[true,null]'
  kill "$other"
}

@test "assembling: the train being put together and the cars under test, writing nothing (#111)" {
  enable o/app
  busy o/app 20261211-3 assemble 2026-12-11T10:00:00Z '[10,12]'
  local before
  before="$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)"
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.train, .assembling]')" \
    '[null,{"id":"20261211-3","since":"2026-12-11T10:00:00Z","testing":[10,12]}]'
  assert_equal "$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)" "$before"
  # Once the train is open, it is there itself.
  train o/app 20261211-3 '{"status": "open", "phase": "assembled", "release": {"pr": 90}, "cars": []}'
  map
  assert_equal "$(pick '.repos[0] | [.train.id, .assembling]')" '["20261211-3",null]'
  rm -r "$STATE/o/app/runs" "$STATE/o/app/enabled"
  map --repo o/app
  assert_equal "$(pick '.repos[0].assembling')" null
}

@test "assembling: a live process's record with anything wrong in it doesn't count (#111)" {
  enable o/app
  local edit f="$STATE/o/app/busy.$$.json"
  for edit in 'del(.testing)' '.testing = 7' '.testing = ["10"]' '.testing = {"a": 1}' 'del(.train)' '.train = 3' '.train = "x"' \
    'del(.since)' '.since = "soon"' '.since = 5' '.doing = "paint"'; do
    busy o/app 20261211-3 assemble 2026-12-11T10:00:00Z '[10]'
    map
    assert_equal "$(pick '.repos[0].assembling.testing')" '[10]'
    jq -c "$edit" "$f" >"$f.x" && mv "$f.x" "$f"
    map
    assert_success
    [ "$(pick '.repos[0].assembling')" = null ] || fail "$edit: $output"
  done
}

@test "last_train: its cars; and generated_at is from before the train state was read (#111)" {
  enable o/app
  train o/app 20261211-1 '{"status": "shipped", "shipped_at": "2026-12-11T10:09:00Z", "cars": [{"number": 10}, {"number": 12}]}'
  map
  assert_equal "$(pick '.repos[0].last_train.cars')" '[10,12]'
  # Reading the train state takes 2 seconds here.
  mkdir -p "$HOME/bin"
  cat >"$HOME/bin/find" <<EOF
#!/bin/bash
[ -e "$HOME/read" ] || { sleep 2; date -u +%Y-%m-%dT%H:%M:%SZ >"$HOME/read"; }
exec $(command -v find) "\$@"
EOF
  chmod +x "$HOME/bin/find"
  PATH="$HOME/bin:$PATH"
  map
  assert_success
  [[ "$(jq -r .generated_at <<<"$output")" < "$(cat "$HOME/read")" ]] || fail "generated_at is too late"
}

@test "last_train: why it was called off, and null when nothing says so (#157)" {
  enable o/app
  cause() { # STATE-JSON
    train o/app 20261211-1 "$1"
    map
    pick '.repos[0].last_train.cause'
  }
  assert_equal "$(cause '{"status": "abandoned", "abandoned": "w", "abandoned_for": "review"}')" '"review"'
  assert_equal "$(cause '{"status": "abandoned", "abandoned": "w"}')" null
  assert_equal "$(cause '{"status": "shipped", "abandoned_for": "review"}')" null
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
  assert_equal "$(pick '[.repos[] | [.repo, .enabled, .signal, (.hopper | del(.todo, .next, .waiting_items) | add), .hopper.next]]')" \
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
  assert_equal "$(pick '.repos[0].platform.ready')" '[{"pr":10,"title":null,"item":"O/App#1","url":"u"}]'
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

# A lane record's file, and one as a claim leaves it.
lane_file() { printf '%s/hopper/lanes/%s.json' "$XDG_STATE_HOME" "$1"; } # owner/repo/number
lane_record() {                                                          # owner/repo NUMBER LANE CLAIMED-AT
  mkdir -p "$XDG_STATE_HOME/hopper/lanes/$1"
  jq -nc --arg lane "$3" --arg ref "$1#$2" --arg at "$4" \
    '{lane: (if $lane == "" then null else $lane end), ref: $ref, claimed_at: $at}' >"$(lane_file "$1/$2")"
}

@test "lanes: a claimed item shows, with the board's casing, from one board read, writing nothing (#41)" {
  with_project '[{"id": "I1", "ref": "O/App#12", "status": "Todo"}]'
  run "$HOPPER" claim o/app#12 --lane lane-2
  assert_success
  # The record's own casing doesn't matter.
  jq -c '.ref = "o/app#12"' "$(lane_file o/app/12)" >"$HOME/r" && mv "$HOME/r" "$(lane_file o/app/12)"
  with_project '[{"id": "I1", "ref": "O/App#12", "status": "In progress"}]'
  : >"$MOCK_GH_LOG"
  local before at
  before="$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)"
  at="$(jq -r .claimed_at "$(lane_file o/app/12)")"
  map
  assert_success
  assert_equal "$(pick '[.repos[] | [.repo, .enabled, .lanes]]')" \
    "[[\"O/App\",false,[{\"lane\":\"lane-2\",\"ref\":\"O/App#12\",\"claimed_at\":\"$at\"}]]]"
  assert_equal "$(grep -c '^--- call' "$MOCK_GH_LOG")" 1
  assert_equal "$(count_op HopperProject)" 1
  assert_equal "$(find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort)" "$before"
}

@test "lanes: only items the board says are In progress, oldest claim first, each repo its own (#41)" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "status": "Todo"},
    {"id": "I2", "ref": "o/app#2", "status": "In review"},
    {"id": "I3", "ref": "o/app#3", "status": "Needs you"},
    {"id": "I4", "ref": "o/app#4", "status": "Done"},
    {"id": "I5", "ref": "o/app#5", "status": "In Progress", "archived": true},
    {"id": "I6", "ref": "o/app#6", "status": "In Progress", "state": "CLOSED"},
    {"id": "I7", "ref": "o/app#7", "status": "In Progress"},
    {"id": "I9", "ref": "o/app#9", "status": "In Progress"},
    {"id": "I10", "ref": "o/app#10", "status": "In Progress"},
    {"id": "I11", "ref": "o/app#11", "status": "In Progress"},
    {"id": "W7", "ref": "o/web#7", "status": "In Progress"}]'
  local n
  for n in 1 2 3 4 5 6 8; do lane_record o/app "$n" "lane-$n" 2026-12-12T01:00:00Z; done # 8 isn't on the board
  lane_record o/app 7 lane-7 2026-12-12T03:00:00Z
  lane_record o/app 10 "" 2026-12-12T02:00:00Z
  lane_record o/app 9 lane-9 2026-12-12T02:00:00Z
  lane_record o/web 7 lane-7 2026-12-12T04:00:00Z
  enable o/app
  map
  assert_success
  # o/app#11 has no record.
  assert_equal "$(pick '[.repos[] | [.repo, .hopper.in_progress, (.lanes[] | [.ref, .lane])]]')" \
    '[["o/app",4,["o/app#9","lane-9"],["o/app#10",null],["o/app#7","lane-7"]],["o/web",1,["o/web#7","lane-7"]]]'
}

@test "lanes: a damaged record is skipped, and the others still show (#41)" {
  with_project "$(jq -nc '[range(1; 8) | {id: "I\(.)", ref: "o/app#\(.)", status: "In Progress"}]')"
  lane_record o/app 3 lane-3 2026-12-12T01:00:00Z
  printf '{"lane": "lane-1", "ref"' >"$(lane_file o/app/1)"
  : >"$(lane_file o/app/2)"
  printf '["o/app#4"]\n' >"$(lane_file o/app/4)"
  printf '{"lane": "lane-5", "claimed_at": "2026-12-12T01:00:00Z"}\n' >"$(lane_file o/app/5)"
  printf '{"lane": 6, "ref": "o/app#6", "claimed_at": "2026-12-12T01:00:00Z"}\n' >"$(lane_file o/app/6)"
  printf 'junk\n' >"$(lane_file o/app/7)" # the last one read
  map
  assert_success
  assert_equal "$stderr" ''
  assert_equal "$(pick '.repos[0].lanes')" '[{"lane":"lane-3","ref":"o/app#3","claimed_at":"2026-12-12T01:00:00Z"}]'
}

@test "lanes: with a kept board, a removed record is gone without asking GitHub (#41)" {
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}]'
  lane_record o/app 1 lane-1 2026-12-12T01:00:00Z
  map --board-max-age 600
  assert_success
  assert_equal "$(pick '[.repos[0].lanes[].lane]')" '["lane-1"]'
  : >"$MOCK_GH_LOG"
  rm "$(lane_file o/app/1)"
  map --board-max-age 600
  assert_success
  assert_equal "$(pick '.repos[0].lanes')" '[]'
  assert_equal "$(cat "$MOCK_GH_LOG")" ''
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
    '[null,{"id":"20261211-1","status":"revert-failed","when":"2026-12-11T10:00:00Z","merge_only":false,"cars":[],"cause":null}]'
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

# ---- --board-max-age -----------------------------------------------------------------

board_file() { printf '%s' "$XDG_STATE_HOME/hopper/map/board.json"; }
board_reads() { count_op HopperProject; }
# Make the saved board's last try, and its last good read, SECS older.
age_board() { # SECS
  local f
  f="$(board_file)"
  jq -c --argjson s "$1" '.tried_at -= $s | .read_at |= (if . == null then null else . - $s end)' "$f" >"$f.x" && mv "$f.x" "$f"
}

@test "--board-max-age: a second snapshot runs no gh at all, and local train state is still fresh (#39)" {
  with_project '[{"id": "I1", "ref": "o/app#1", "title": "One", "status": "Todo", "queue": 1}]'
  enable o/app
  map --board-max-age 60
  assert_success
  assert_equal "$(board_reads)" 1
  assert_equal "$(pick '[.board.error, .repos[0].hopper.queued, .repos[0].signal]')" '[null,1,"go"]'
  [[ "$(pick .board.read_at)" =~ ^\"[0-9-]{10}T[0-9:]{8}Z\"$ ]] || false
  [[ "$(ls -l "$(board_file)")" == -rw-------* ]] || false
  : >"$MOCK_GH_LOG"
  printf 'why\n' >"$STATE/o/app/stop"
  age_board 50
  map --board-max-age 60
  assert_success
  assert_equal "$(cat "$MOCK_GH_LOG")" ''
  assert_equal "$(pick '[.repos[0].hopper.queued, .repos[0].signal]')" '[1,"stop"]'
}

@test "--board-max-age: an old, future, damaged or other project's board is read again (#39)" {
  map --board-max-age 60
  age_board 70
  map --board-max-age 60
  assert_equal "$(board_reads)" 2
  age_board -500
  map --board-max-age 60
  assert_equal "$(board_reads)" 3
  local bad
  for bad in '{"own' '[]' '{"owner": "o", "project": "1", "tried_at": 9999999999}'; do
    printf '%s' "$bad" >"$(board_file)"
    map --board-max-age 60
    assert_success
  done
  assert_equal "$(board_reads)" 6
  HOPPER_PROJECT=2 map --board-max-age 60
  assert_success
  assert_equal "$(board_reads)" 7
}

@test "--board-max-age: a failing board is asked once, and the last good one is used (#39)" {
  with_project '[{"id": "I1", "ref": "o/app#1", "title": "One", "status": "Todo", "queue": 1}]'
  enable o/app
  map --board-max-age 60
  local read
  age_board 100
  read="$(jq .read_at "$(board_file)")"
  answer_exit HopperProject 1 'no network'
  printf 'why\n' >"$STATE/o/app/stop"
  : >"$MOCK_GH_LOG"
  map --board-max-age 60
  assert_success
  map --board-max-age 60
  assert_success
  assert_equal "$(board_reads)" 1
  assert_equal "$(pick '[.repos[0].hopper.queued, .repos[0].signal]')" '[1,"stop"]'
  assert_equal "$(pick .board)" "$(jq -nc --argjson r "$read" \
    '{read_at: ($r | todate), error: "can'\''t read project 1 of o. Check: hopper doctor"}')"
  # It works again once the next try is due.
  rm "$MOCK_GH_DIR/HopperProject.exit"
  age_board 61
  map --board-max-age 60
  assert_equal "$(pick .board.error)" null
}

@test "--board-max-age: with no good board yet, a failure is repeated without asking again (#39)" {
  answer_exit HopperProject 1 'no network'
  for _ in 1 2; do
    map --board-max-age 60
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" "hopper: can't read project 1 of o. Check: hopper doctor"
  done
  assert_equal "$(board_reads)" 1
}

@test "--board-max-age: a board that can't be saved is a note (#39)" {
  mkdir -p "$XDG_STATE_HOME/hopper"
  : >"$XDG_STATE_HOME/hopper/map"
  map --board-max-age 60
  assert_success
  [[ "$stderr" == *"couldn't save the board"* ]] || false
  assert_equal "$(pick .v)" 2
}

@test "without --board-max-age the saved board is neither used nor written, nor named (#39)" {
  map --board-max-age 60
  local before
  before="$(cksum "$(board_file)")"
  map
  assert_success
  assert_equal "$(board_reads)" 2
  assert_equal "$(pick 'has("board")')" false
  assert_equal "$(cksum "$(board_file)")" "$before"
}

# ---- The live map --------------------------------------------------------------------

# A copy of hopper with its own map/ folder, and fake go, open and xdg-open commands. go logs
# its arguments and builds a server that logs its own.
live() {
  COPY="$(cd "$BATS_TEST_TMPDIR" && pwd -P)/copy"
  BIN="$XDG_STATE_HOME/hopper/map/hopper-map"
  LOG="$BATS_TEST_TMPDIR/live.log"
  FAKES="$BATS_TEST_TMPDIR/fakes"
  export LOG
  claim_port
  mkdir -p "$COPY/map/internal" "$FAKES"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$COPY/"
  : >"$COPY/map/main.go"
  : >"$COPY/map/internal/x.go"
  find "$COPY/map" -exec touch -t 202601010000 {} +
  : >"$LOG"
  cat >"$FAKES/go" <<'GO'
#!/bin/bash
printf 'go %s\n' "$*" >>"$LOG"
[ ! -e "$LOG.broken" ] || { echo 'main.go:1: broken' >&2; exit 1; }
while [ "$1" != -o ]; do shift; done
cat >"$2" <<'SERVER'
#!/bin/bash
printf 'server %s\n' "$*" >>"$LOG"
[ ! -e "$LOG.listen" ] || exec perl -MIO::Socket::INET -e '
  my $s = IO::Socket::INET->new(Listen => 5, ReuseAddr => 1, LocalAddr => "127.0.0.1:$ARGV[0]") or die;
  alarm 20; while (!-e "$ENV{LOG}.opened") { select undef, undef, undef, 0.05 }' "$6"
SERVER
chmod +x "$2"
GO
  cat >"$FAKES/open" <<'OPEN'
#!/bin/bash
printf '%s %s\n' "${0##*/}" "$*" >>"$LOG"
: >"$LOG.opened"
OPEN
  cp "$FAKES/open" "$FAKES/xdg-open"
  chmod +x "$FAKES"/*
  export PATH="$FAKES:$PATH"
}
start() { run --separate-stderr "$COPY/bin/hopper" map --port "$PORT" "$@"; }
# Run COMMAND as if this machine had no go, wherever it is on PATH.
without_go() { # COMMAND...
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr bash -c 'command() { if [ "${2:-}" = go ]; then return 1; fi; builtin command "$@"; }
    export -f command; exec "$@"' _ "$@"
}
builds() { grep -c '^go ' "$LOG" || true; }

@test "hopper map builds the server and becomes it (#39)" {
  live
  start --no-open
  assert_success
  local new
  new="$(sed -n 's/^go build .* -o \([^ ]*\) \.$/\1/p' "$LOG")"
  assert_equal "$(cat "$LOG")" "go build -C $COPY/map -trimpath -buildvcs=false -o $new .
server --hopper $COPY/bin/hopper --events $XDG_STATE_HOME/hopper/events.jsonl --port $PORT"
  [[ "$new" == "$BIN.new."* ]] || false
  assert_equal "$(cd "${BIN%/*}" && printf '%s ' *)" 'hopper-map hopper-map.src '
  assert_equal "$(cat "$MOCK_GH_LOG")" ''
}

@test "hopper map builds again only when map/ changed or the checkout is another (#39)" {
  live
  start --no-open
  start --no-open
  assert_equal "$(builds)" 1
  touch -t 203001010000 "$COPY/map/internal/x.go" # changed
  start --no-open
  assert_equal "$(builds)" 2
  touch -t 202601010000 "$COPY/map/internal/x.go"
  start --no-open
  assert_equal "$(builds)" 2
  rm "$COPY/map/internal/x.go" # deleted
  touch -t 203001010000 "$COPY/map/internal"
  start --no-open
  assert_equal "$(builds)" 3
  touch -t 202601010000 "$COPY/map/internal"
  mv "$COPY" "$COPY-2" # another checkout
  COPY="$COPY-2"
  start --no-open
  assert_equal "$(builds)" 4
  rm "$BIN.src" # a build cut off halfway
  start --no-open
  assert_equal "$(builds)" 5
}

@test "hopper map: an edit made during a build is built the next time (#39)" {
  live
  # go takes its time, and the file changes meanwhile.
  # shellcheck disable=SC2016 # for the script to expand
  printf '%s\n' 'sleep 1.1; touch "$COPY/map/main.go"; sleep 1.1' >"$BATS_TEST_TMPDIR/edit"
  sed -i.bak "2r $BATS_TEST_TMPDIR/edit" "$FAKES/go"
  export COPY
  start --no-open
  assert_success
  mv "$FAKES/go.bak" "$FAKES/go"
  chmod +x "$FAKES/go"
  start --no-open
  assert_equal "$(builds)" 2
}

@test "hopper map: a failed build starts nothing and keeps the old server (#39)" {
  live
  start --no-open
  touch -t 203001010000 "$COPY/map/main.go"
  touch "$LOG.broken"
  start --no-open
  assert_failure 1
  [[ "$stderr" == *'main.go:1: broken'*"couldn't build the map"* ]] || false
  assert_equal "$(grep -c '^server ' "$LOG")" 1
  assert_equal "$(cd "${BIN%/*}" && printf '%s ' *)" 'hopper-map hopper-map.src '
}

@test "hopper map without Go says how to get it, unless the server is built (#39)" {
  live
  without_go "$COPY/bin/hopper" map --port "$PORT" --no-open
  assert_failure 1
  assert_equal "$stderr" 'hopper: the map needs Go: install it (brew install go, or https://go.dev/dl) and run hopper map again.'
  start --no-open
  assert_success
  without_go "$COPY/bin/hopper" map --port "$PORT" --no-open
  assert_success
}

@test "hopper map opens the browser once the server answers, on macOS and Linux (#39)" {
  live
  touch "$LOG.listen"
  local os opener
  for os in Darwin Linux; do
    opener=xdg-open
    [ "$os" = Linux ] || opener=open
    printf '#!/bin/bash\necho %s\n' "$os" >"$FAKES/uname"
    chmod +x "$FAKES/uname"
    rm -f "$LOG.opened"
    : >"$LOG"
    start
    assert_success
    wait_for_file "$LOG.opened"
    assert_equal "$(tail -n 1 "$LOG")" "$opener http://127.0.0.1:$PORT/"
  done
}

@test "hopper map doesn't open a browser for a server that didn't start (#39)" {
  live
  start
  assert_success
  sleep 0.5
  [ ! -e "$LOG.opened" ] || false
}

@test "hopper map on a port in use says so, and builds nothing (#39)" {
  live
  perl -MIO::Socket::INET -e 'my $s = IO::Socket::INET->new(Listen => 5, LocalAddr => "127.0.0.1:$ARGV[0]") or die;
    open my $f, ">", $ARGV[1]; alarm 20; sleep 20' "$PORT" "$LOG.up" 3>&- &
  local pid=$!
  wait_for_file "$LOG.up"
  start --no-open
  kill "$pid"
  assert_failure 1
  [[ "$stderr" == "hopper: port $PORT is in use."*'--port N.' ]] || false
  assert_equal "$(cat "$LOG")" ''
}

@test "hopper map without a project says to run init, before building (#39)" {
  live
  rm "$XDG_CONFIG_HOME/hopper/config"
  start --no-open
  assert_failure 1
  [[ "$stderr" == *'Run: hopper init'* ]] || false
  assert_equal "$(cat "$LOG")" ''
}

# The private link of --lan (#40).
token_file() { printf '%s' "$XDG_STATE_HOME/hopper/map/token"; }
mode_of() { perl -e 'printf "%o", (stat $ARGV[0])[2] & 07777' "$1"; }
# The name the map gives this machine: these tests fake it.
named() { # OS
  # shellcheck disable=SC2016 # for the fake to expand
  printf '#!/bin/bash\nif [ "$1" = -n ]; then echo den.example.com; else echo %s; fi\n' "$1" >"$FAKES/uname"
  printf '#!/bin/bash\necho Den-Mac\n' >"$FAKES/scutil"
  chmod +x "$FAKES/uname" "$FAKES/scutil"
}

@test "hopper map --new-token makes another token for this user only, prints none, and needs no Go (#40)" {
  live
  local first
  without_go "$COPY/bin/hopper" map --new-token
  assert_success
  first="$(cat "$(token_file)")"
  [[ "$first" =~ ^[A-Za-z0-9_-]{43}$ ]] || false
  assert_equal "$(mode_of "$(token_file)")" 600
  [[ "$output" == *'hopper map --link'* && "$output$stderr" != *"$first"* ]] || false
  chmod 644 "$(token_file)"
  run --separate-stderr "$COPY/bin/hopper" map --new-token
  assert_success
  assert_equal "$(mode_of "$(token_file)")" 600
  [ "$(cat "$(token_file)")" != "$first" ] || false
  [[ "$output$stderr" != *"$(cat "$(token_file)")"* ]] || false
  assert_equal "$(cd "$XDG_STATE_HOME/hopper/map" && printf '%s ' *)" 'token '
  assert_equal "$(cat "$LOG")" ''
}

@test "hopper map --new-token says so when a folder is in the token's place (#40)" {
  live
  mkdir -p "$(token_file)"
  run --separate-stderr "$COPY/bin/hopper" map --new-token
  assert_failure 1
  assert_equal "$stderr" "hopper: $(token_file) is a folder; remove it and run this again."
  assert_equal "$(ls -A "$(token_file)")" ''
}

# hopper map --new-token when the name that its pid gives is taken by a file others can read, or by
# a link to TARGET. exec keeps the pid.
over_planted() { # [TARGET]
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr /bin/bash -c '
    f="$1.tmp.$$"
    printf "%s" "$f" >"$2"
    if [ -n "$4" ]; then ln -s "$4" "$f"; else echo old >"$f" && chmod 644 "$f"; fi
    exec "$3" map --new-token' planted "$(token_file)" "$HOME/planted" "$COPY/bin/hopper" "${1:-}"
}

@test "hopper map --new-token isn't led by a temporary file that already exists (#40)" {
  live
  mkdir -p "$XDG_STATE_HOME/hopper/map"
  over_planted
  assert_success
  assert_equal "$(mode_of "$(token_file)")" 600
  [[ "$(cat "$(token_file)")" =~ ^[A-Za-z0-9_-]{43}$ ]] || false
  assert_equal "$(cat "$(cat "$HOME/planted")")" old

  echo mine >"$HOME/mine"
  over_planted "$HOME/mine"
  assert_success
  assert_equal "$(cat "$HOME/mine")" mine
  [ ! -L "$(token_file)" ] || false
  assert_equal "$(mode_of "$(token_file)")" 600
}

@test "hopper map --new-token sets the mode itself, and replaces a named pipe (#40)" {
  live
  mkdir -p "$XDG_STATE_HOME/hopper/map"
  mkfifo "$(token_file)"
  # A mktemp whose file others can read.
  # shellcheck disable=SC2016 # for the fake to expand
  printf '#!/bin/bash\nf="$(%s "$@")" && chmod 644 "$f" && echo "$f"\n' "$(command -v mktemp)" >"$FAKES/mktemp"
  chmod +x "$FAKES/mktemp"
  run --separate-stderr "$COPY/bin/hopper" map --new-token
  assert_success
  [ -f "$(token_file)" ] || false
  assert_equal "$(mode_of "$(token_file)")" 600
}

@test "hopper map --new-token that can't put the token in place keeps the old one, and leaves nothing (#40)" {
  live
  local first
  "$COPY/bin/hopper" map --new-token
  first="$(cat "$(token_file)")"
  printf '#!/bin/bash\nexit 1\n' >"$FAKES/mv"
  chmod +x "$FAKES/mv"
  run --separate-stderr "$COPY/bin/hopper" map --new-token
  assert_failure 1
  assert_equal "$stderr" "hopper: can't write the token in $XDG_STATE_HOME/hopper/map; check that the folder is yours."
  assert_equal "$(cat "$(token_file)")" "$first"
  assert_equal "$(cd "$XDG_STATE_HOME/hopper/map" && printf '%s ' *)" 'token '
}

@test "hopper map --lan makes the token once, and starts the server without showing the link or a browser (#40)" {
  live
  named Linux
  touch "$LOG.listen"
  : >"$LOG.opened" # so the server ends at once
  start --lan
  assert_success
  local first
  first="$(cat "$(token_file)")"
  assert_equal "$(mode_of "$(token_file)")" 600
  assert_equal "$(tail -n 1 "$LOG")" "server --hopper $COPY/bin/hopper --events $XDG_STATE_HOME/hopper/events.jsonl --port $PORT --lan --token-file $(token_file) --name den.local"
  named Darwin
  start --lan --no-open
  assert_success
  [[ "$(tail -n 1 "$LOG")" == *' --name Den-Mac.local' ]] || false
  assert_equal "$(cat "$(token_file)")" "$first"
  sleep 0.5
  run grep -E '^(open|xdg-open) ' "$LOG"
  assert_failure
}

@test "hopper map --lan shows the link only on a terminal (#40)" {
  live
  # script gives the command a terminal; macOS and Linux take it differently.
  if [ "$(uname -s)" = Darwin ]; then
    run script -q /dev/null "$COPY/bin/hopper" map --lan --port "$PORT" </dev/null
  else
    run script -qec "'$COPY/bin/hopper' map --lan --port $PORT" /dev/null </dev/null
  fi
  assert_success
  [[ "$(tail -n 1 "$LOG")" == 'server '*' --show-link' ]] || false
}

@test "hopper map --link asks the server for the links, and needs a token first (#40)" {
  live
  named Linux
  run --separate-stderr "$COPY/bin/hopper" map --link
  assert_failure 1
  assert_equal "$stderr" 'hopper: there is no private link yet; start the map with hopper map --lan first.'
  assert_equal "$(cat "$LOG")" ''
  "$COPY/bin/hopper" map --new-token
  start --link
  assert_success
  assert_equal "$(tail -n 1 "$LOG")" "server --link --token-file $(token_file) --name den.local --port $PORT"
}

@test "doctor says whether the map can run, and never fails for it (#39)" {
  live
  run "$COPY/bin/hopper" doctor
  assert_success
  assert_line 'ok       map (hopper map builds it)'
  start --no-open
  run "$COPY/bin/hopper" doctor
  assert_line 'ok       map (built)'
  rm "$BIN"
  without_go "$COPY/bin/hopper" doctor
  assert_success
  assert_line --partial 'note     hopper map needs Go'
}

@test "usage: bad options stop before any read or build" {
  live
  local args
  for args in '--repo o/app' '--board-max-age 60' '--json --repo' '--json --repo nope' '--json --all' '--json o/app' \
    '--json --board-max-age' '--json --board-max-age x' '--json --board-max-age -1' '--json --board-max-age 08' \
    '--json --port 80' '--json --no-open' '--port' '--port 0' '--port 65536' '--port x' \
    '--lan --link' '--link --new-token' '--new-token --lan' '--json --lan' '--json --link' '--json --new-token' \
    '--lan --repo o/app' '--link --no-open' '--new-token --port 80' '--new-token --no-open' '--lan x'; do
    # shellcheck disable=SC2086 # several words on purpose
    run "$COPY/bin/hopper" map $args
    assert_failure 2
  done
  [ ! -s "$MOCK_GH_LOG" ] || false
  [ ! -s "$LOG" ] || false
  [ ! -e "$XDG_STATE_HOME/hopper/map" ] || false
  run "$HOPPER" map --help
  assert_success
  assert_output --partial 'hopper map [--port N] [--no-open]'
  assert_output --partial 'hopper map --json [--repo O/R]'
}

@test "waiting items have their own count, apart from needs_you and Todo" {
  with_project '[{"id": "I1", "ref": "o/app#1", "title": "One", "queue": 1, "blocked_by": [{"ref": "o/app#2"}, {"ref": "o/web#3"}]},
    {"id": "I2", "ref": "o/app#2", "status": "Needs you"}]'
  map --repo O/App
  assert_success
  assert_equal "$(pick '.repos[0].hopper | [.queued, .needs_you, .waiting, .todo.takeable, .next, .waiting_items]')" \
    '[0,1,1,0,[],[{"ref":"o/app#1","title":"One","for":["o/app#2","o/web#3"],"url":"https://github.com/o/app/issues/1"}]]'
}

@test "a repo with nowhere to deploy says merge_only, and has no destination (#86)" {
  SETTINGS="$(jq -c '.deploy = {none: true}' <<<"$SETTINGS")"
  enable o/app
  train o/app 20261211-1 '{"status": "shipped", "shipped_at": "2026-12-11T10:00:00Z", "settings": {"deploy": {"none": true}}}'
  map
  assert_success
  assert_equal "$(pick '.repos[0] | [.merge_only, .destination, .last_train.merge_only]')" '[true,null,true]'
}
