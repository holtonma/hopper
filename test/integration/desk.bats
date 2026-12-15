#!/usr/bin/env bats
# One test fills the other machine's state folder in a subshell.
# shellcheck disable=SC2030,SC2031
# hopper desk brief: the board, a fake trains folder, and a fake rex, rex-pair and ssh.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
  export XDG_STATE_HOME="$HOME/state"
  STATE="$XDG_STATE_HOME/hopper/trains"
  SETTINGS="$(jq -c '
    .windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]
    | .windows.timezone = "UTC" | .windows.blackouts = []' "$REPO_ROOT/test/fixtures/train/conductor.json")"
  with_project '[
    {"id": "I1", "ref": "o/app#1", "title": "One", "status": "In Progress"},
    {"id": "I2", "ref": "o/app#2", "title": "Two", "status": "Needs you"},
    {"id": "I3", "ref": "o/app#3", "title": "Three", "status": "Todo", "queue": 1},
    {"id": "I4", "ref": "o/app#4", "title": "Four", "status": "Todo", "blocked_by": [{"ref": "o/app#3"}]},
    {"id": "I5", "ref": "o/app#5", "title": "Five", "status": "In review"},
    {"id": "I6", "ref": "o/old#6", "title": "Six", "status": "Done"}]'
  comments '[["o/app#3"]]'
  # Only what a test puts in BIN is there of rex and rex-pair.
  BIN="$HOME/bin"
  mkdir -p "$BIN" "$HOME/basics" "$HOME/hosts" "$HOME/panes"
  local tool
  for tool in jq git go; do
    ! command -v "$tool" >/dev/null || ln -s "$(command -v "$tool")" "$HOME/basics/$tool"
  done
  export PATH="$BIN:$REPO_ROOT/test/fixtures/bin:$HOME/basics:/usr/bin:/bin"
  # Never the real one.
  fake ssh 'echo "no such host" >&2; exit 255'
  cd "$HOME" || return 1
}

fake() { # NAME SCRIPT
  printf '#!/bin/bash\n%s\n' "$2" >"$BIN/$1"
  chmod +x "$BIN/$1"
}
# A rex whose panes are files: $HOME/panes/NAME holds the program state, "gone", "broken" or
# "screen" (no report; the screen is in NAME.screen).
use_rex() {
  # shellcheck disable=SC2016 # for the script to expand
  fake rex 'cmd="$1"; shift
while [ $# -gt 0 ]; do case "$1" in -b) b="${2#block:}"; shift 2 ;; *) shift ;; esac; done
s="$(cat "$HOME/panes/$b" 2>/dev/null || echo gone)"
case "$s" in
  gone) echo "Error: block target \"block:$b\" not found" >&2; exit 3 ;;
  hung) exec sleep 300 3>&- ;;
  broken) echo "Error: connection refused" >&2; exit 1 ;;
esac
case "$cmd" in
  capture) cat "$HOME/panes/$b.screen" 2>/dev/null || true ;;
  block) [ "$s" = screen ] || printf "{\"records\":[{\"id\":\"x\",\"state\":\"other\"},{\"state\":\"%s\"}]}\n" "$s" ;;
esac'
}
pane() { printf '%s\n' "$2" >"$HOME/panes/$1"; } # NAME STATE
register() {                                     # NAME ROLE REPO [REGISTERED] [PAUSED-JSON]
  mkdir -p "$XDG_STATE_HOME/hopper/wake"
  jq -n --arg b "block:$1" --arg role "$2" --arg repo "$3" --arg t "${4:-2026-12-12T01:00:00Z}" --argjson p "${5:-null}" \
    '{block: $b, role: $role, repo: $repo, dir: "/x", registered: $t, paused: $p}' >"$XDG_STATE_HOME/hopper/wake/block_$1.json"
}
claim() { # owner/repo N LANE [BLOCK]
  mkdir -p "$XDG_STATE_HOME/hopper/lanes/$1"
  jq -n --arg ref "$1#$2" --arg lane "$3" --arg b "${4:-}" '{lane: $lane, ref: $ref, claimed_at: "2026-12-12T02:00:00Z",
    block: (if $b == "" then null else $b end)}' >"$XDG_STATE_HOME/hopper/lanes/$1/$2.json"
}
enable() { # REPO
  mkdir -p "$STATE/$1"
  printf 'main\n' >"$STATE/$1/enabled"
  printf '%s\n' "$SETTINGS" >"$STATE/$1/settings.json"
  printf '{"window": {"open": true, "reason": null}, "settings_errors": [], "ready": 2, "checked_at": 1796000000, "cars": []}\n' \
    >"$STATE/$1/last-check.json"
}
train() { # REPO ID STATE-JSON
  mkdir -p "$STATE/$1/runs/$2"
  jq -c --arg id "$2" '{id: $id} + .' <<<"$3" >"$STATE/$1/runs/$2/state.json"
}
brief() { run --separate-stderr "$HOPPER" desk brief "$@"; }
pick() { jq -c "$1" <<<"$output"; }
files() { find "$XDG_STATE_HOME" -type f -exec cksum {} \; | sort; }

@test "desk brief: trains, the board's lists, notes and the cursor, changing nothing" {
  enable o/app
  train o/app 20261211-1 '{"status": "shipped", "shipped_at": "2026-12-11T10:00:00Z", "cars": [{"number": 10}]}'
  train o/app 20261211-2 '{"status": "reverted", "updated": "2026-12-11T11:00:00Z"}'
  train o/app 20261211-3 '{"status": "shipped", "shipped_at": "2026-12-11T12:00:00Z"}'
  train o/app 20261211-4 '{"status": "abandoned", "updated": "2026-12-11T13:00:00Z"}'
  train o/app 20261211-5 '{"status": "open", "phase": "ci", "release": {"pr": 90}, "cars": [{"number": 12}]}'
  printf '{"kind":"parked"}\n{"kind":"parked"}\n' >"$XDG_STATE_HOME/hopper/events.jsonl"
  "$HOPPER" desk cursor 1
  "$HOPPER" desk note 'ship #3 first'
  local before
  before="$(files)"
  brief --json
  assert_success
  assert_equal "$(files)" "$before"
  run ! grep -q mutation "$MOCK_GH_LOG"
  brief --json
  assert_equal "$(pick '[.v, .board, (.machines | length)]')" '[1,null,1]'
  assert_equal "$(pick '.machines[0] | [.local, .error, .cursor, [.notes[] | [.n, .text]]]')" \
    '[true,null,{"saved":1,"end":2,"from":1},[[1,"ship #3 first"]]]'
  assert_equal "$(pick '.machines[0].trains[0] | [.repo, .enabled, .stopped, .window.open, .ready, .open_train.id, .open_train.phase, .today, .budget]')" \
    '["o/app",true,null,true,2,"20261211-5","ci",0,10]'
  assert_equal "$(pick '[.machines[0].trains[0].recent[] | [.id, .status, .when]]')" \
    '[["20261211-4","abandoned","2026-12-11T13:00:00Z"],["20261211-3","shipped","2026-12-11T12:00:00Z"],["20261211-2","reverted","2026-12-11T11:00:00Z"]]'
  assert_equal "$(pick '[.repos[].repo]')" '["o/app"]'
  assert_equal "$(pick '.repos[0] | [.needs_you, [.next[] | [.ref, .why]], [.waiting[] | [.ref, .for]], .in_review]')" \
    '[[{"ref":"o/app#2","title":"Two","url":"https://github.com/o/app/issues/2"}],[["o/app#3","queue"]],[["o/app#4",["o/app#3"]]],1]'
  brief
  assert_success
  assert_output --partial 'o/app: running, window open, 2 ready, train 20261211-5 at ci, 0/10 today'
  assert_output --partial 'o/app#2  Two  https://github.com/o/app/issues/2'
  assert_output --partial '1. ship #3 first'
  # The time tells the desk which events are newer than the brief.
  [[ "${lines[${#lines[@]} - 1]}" =~ ^'Go on from event 1. This brief is from '[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z\.$ ]] || false
}

@test "desk brief: a stopped repo says why" {
  enable o/app
  printf 'looked odd\n2026-12-12T01:00:00Z\n' >"$STATE/o/app/stop"
  brief
  assert_success
  assert_output --partial 'o/app: STOPPED (looked odd)'
}

@test "desk brief: a failed revert says if it is merge-only, and if the repo wants no pushes (#154)" {
  enable o/app
  local case settings want
  while IFS='|' read -r settings case want; do
    train o/app 20261211-1 "$(jq -nc --argjson s "$settings" '{status: "revert-failed", updated: "2026-12-11T11:00:00Z", settings: $s}')"
    brief --json
    assert_equal "$settings $(pick '.machines[0].trains[0].recent[0] | [.merge_only, .notify]')" "$settings $case"
    brief
    assert_line --partial "last: 20261211-1 $want 2026-12-11T11:00:00Z"
  done <<'EOS'
{"deploy": {"command": ["x"]}, "notify": {"push": true}}|[false,true]|revert-failed
{"deploy": {"command": ["x"]}}|[false,true]|revert-failed
{"deploy": {"command": ["x"]}, "notify": {"push": false}}|[false,false]|revert-failed (pushes off)
{"deploy": {"none": true}, "notify": {"push": true}}|[true,true]|revert-failed (merge-only)
{"deploy": {"none": true}, "notify": {"push": false}}|[true,false]|revert-failed (merge-only) (pushes off)
EOS
}

@test "desk brief: a pane is working, idle, waiting, gone or unknown, and a lane without an item shows" {
  use_rex
  local s i=10
  with_project "$(jq -n '[range(10; 17) | {id: "I\(.)", ref: "o/app#\(.)", status: "In Progress"}]')"
  for s in working idle blocked gone broken screen; do
    pane "$s" "$s"
    claim o/app "$i" "lane-$i" "block:$s"
    i=$((i + 1))
  done
  # An older record, whose lane name is the pane.
  pane old "done"
  claim o/app 16 block:old
  printf 'text\n%s\n❯ \n%s\n  footer\n' '──────' '──────' >"$HOME/panes/screen.screen"
  pane free idle
  register free lane o/app "" '{"reset_local": "15:00", "sent": false}'
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[0].lanes[] | [.ref, .pane.state]] | sort')" \
    '[[null,"idle"],["o/app#10","working"],["o/app#11","idle"],["o/app#12","waiting"],["o/app#13","gone"],["o/app#14","unknown"],["o/app#15","idle"],["o/app#16","idle"]]'
  assert_equal "$(pick '.machines[0].lanes[] | select(.ref == null) | [.registered, .pane.paused_until]')" '[true,"15:00"]'
}

@test "desk brief: without rex and rex-pair there is no pane and no review" {
  enable o/app
  claim o/app 1 lane-1 block:a
  register c conductor o/app
  brief --json
  assert_success
  assert_equal "$(pick '[.. | objects | select(has("pane") or has("review"))]')" '[]'
  assert_equal "$(pick '[.machines[0].lanes[0].ref, .machines[0].conductors[0].registered]')" '["o/app#1",true]'
}

@test "desk brief: a stale record is dropped, but its registered lane pane stays" {
  use_rex
  pane a idle
  pane b idle
  register a lane o/app
  claim o/app 5 lane-5 block:a # In review by now
  claim o/app 2 lane-2 block:b # Needs you, and not registered
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[0].lanes[] | [.lane, .ref, .claimed_at, .pane.block]]')" '[["lane-5",null,null,"block:a"]]'
}

@test "desk brief: of several conductor panes, the newest one that isn't gone" {
  use_rex
  enable o/app
  enable o/web
  pane old idle
  pane new working
  register old conductor o/app 2026-12-12T01:00:00Z
  register new conductor o/app 2026-12-12T02:00:00Z
  register lost conductor o/app 2026-12-12T03:00:00Z
  brief --json
  assert_equal "$(pick '[.machines[0].conductors[] | [.repo, .registered, .pane.block]]')" \
    '[["o/app",true,"block:new"],["o/web",false,null]]'
  brief
  assert_output --partial 'o/web: no conductor registered, no open train'
}

@test "desk brief: a pane whose rex hangs is unknown, and holds up nothing" {
  use_rex
  pane h hung
  claim o/app 1 lane-1 block:h
  HOPPER_DESK_REX_WAIT=1 brief --json
  assert_success
  assert_equal "$(pick '.machines[0].lanes[0] | [.ref, .pane.state]')" '["o/app#1","unknown"]'
}

@test "desk brief: a program that ignores TERM, or leaves a child behind, holds up nothing (#154)" {
  local started=$SECONDS
  # Neither the program nor its child ends by itself within the test.
  # shellcheck disable=SC2016 # for the script to expand
  fake rex-pair 'trap "" TERM
sleep 120 3>&- &
echo $! >"$HOME/child"
while :; do sleep 1 3>&-; done'
  claim o/app 1 lane-1
  HOPPER_DESK_REX_WAIT=1 brief --json
  kill "$(cat "$HOME/child")" || true
  assert_success
  [ $((SECONDS - started)) -lt 100 ]
  assert_equal "$(pick '.machines[0] | [.error, .lanes[0].ref, (.lanes[0] | has("review"))]')" '[null,"o/app#1",false]'
  assert_equal "$stderr" ''
}

@test "desk brief: a machine's state can be longer than an argument may be (#154)" {
  # More than macOS takes for all arguments together, and Linux for one.
  mkdir -p "$XDG_STATE_HOME/hopper/desk"
  jq -nc '{next: 3001, notes: [range(1; 3001) | {n: ., at: "2026-12-12T01:00:00Z", text: ("x" * 500)}]}' \
    >"$XDG_STATE_HOME/hopper/desk/notes.json"
  "$HOPPER" desk machine --json >"$HOME/answer"
  printf 'machine=mini\nmachine=gone\n' >>"$HOME/.config/hopper/config"
  # shellcheck disable=SC2016 # for the script to expand
  fake ssh 'case "$*" in *" mini "*) cat "$HOME/answer" ;; *) echo "no such host" >&2; exit 255 ;; esac'
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[] | [.local, (.notes | length), (.error | type)]]')" \
    '[[true,3000,"null"],[false,3000,"null"],[false,0,"string"]]'
}

@test "desk brief: a HOPPER_DESK_REX_WAIT that isn't whole seconds is refused, not every pane unknown" {
  local v
  for v in 10s 0 1.5; do
    HOPPER_DESK_REX_WAIT="$v" brief
    assert_failure 2
    assert_output ''
    assert_equal "$stderr" "hopper: HOPPER_DESK_REX_WAIT takes whole seconds: $v"
  done
  # 1 and not 2, which the other machine's brief reads as a hopper without the desk command.
  HOPPER_DESK_REX_WAIT=10s run "$HOPPER" desk machine --json
  assert_failure 1
  assert_output "hopper: HOPPER_DESK_REX_WAIT takes whole seconds: 10s"
}

@test "desk brief: without rex, a pane with a current item isn't also a lane without one" {
  register a lane o/app
  claim o/app 5 lane-5 block:a # In review by now
  claim o/app 1 lane-5 block:a
  brief --json
  assert_equal "$(pick '[.machines[0].lanes[] | [.lane, .ref]]')" '[["lane-5","o/app#1"]]'
}

@test "desk brief: a big board, and reviews with long messages, still fit" {
  local i
  checkout app o/app
  claim o/app 1 lane-1
  # In pages of 100, as GitHub gives them.
  for i in {1..9}; do
    answer "HopperProject.$i" "$(project_page "$(jq -nc --argjson i "$i" '[range(($i - 1) * 100 + 1; $i * 100 + 1)
      | {id: "I\(.)", ref: "o/app#\(.)", title: ("long title " * 15), status: (if . == 1 then "In Progress" else "Needs you" end)}]')" \
      "$STD_FIELDS" "$([ "$i" = 9 ] && echo false || echo true)" "c$i")"
  done
  use_rex_pair "[[\"hopper-app-1\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 1, \"SHIP\"]]"
  jq -c '.[0].item.stderr_tail = ("x" * 300000)' "$HOME/reviews.json" >"$HOME/long.json"
  mv "$HOME/long.json" "$HOME/reviews.json"
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[0].lanes[0].review.n, (.repos[0].needs_you | length)]')" '[1,899]'
}

# rex-pair runs: [RUN, REPO-DIR, STARTED, N, VERDICT]...
use_rex_pair() { # JSON
  jq -c 'map({run: .[0], repo: .[1], reviewer: "agy", item: {kind: "round", n: .[3], outcome: "ok",
    verdict: .[4], reviewer: "codex", started_at: .[2]}})' <<<"$1" >"$HOME/reviews.json"
  # shellcheck disable=SC2016 # for the script to expand
  fake rex-pair 'cat "$HOME/reviews.json"'
}
checkout() { # DIR REPO
  git init -q "$HOME/$1" && git -C "$HOME/$1" remote add origin "https://github.com/$2.git"
}

@test "desk brief: a lane's newest review round of its own item and repo, and the train's" {
  checkout app O/App
  checkout other x/app
  enable o/app
  train o/app 20261211-5 '{"status": "open", "phase": "review", "review_id": "train-o-app-20261211-5"}'
  claim o/app 1 lane-1
  use_rex_pair "[
    [\"hopper-app-1\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 1, \"SHIP\"],
    [\"hopper-app-1-2\", \"$HOME/app\", \"2026-12-12T03:00:00Z\", 4, \"HOLD\"],
    [\"hopper-app-12\", \"$HOME/app\", \"2026-12-12T05:00:00Z\", 5, \"SHIP\"],
    [\"hopper-app-1-3\", \"$HOME/other\", \"2026-12-12T06:00:00Z\", 6, \"SHIP\"],
    [\"train-o-app-20261211-5\", \"$HOME/app\", \"2026-12-12T07:00:00Z\", 2, null]]"
  brief --json
  assert_success
  assert_equal "$(pick '.machines[0].lanes[0].review')" \
    '{"run":"hopper-app-1-2","kind":"round","n":4,"outcome":"ok","verdict":"HOLD","reviewer":"codex"}'
  assert_equal "$(pick '.machines[0].conductors[0] | [.train, .review.n]')" '["20261211-5",2]'
  brief
  assert_output --partial 'lane-1 (o/app): o/app#1, review round 4 HOLD (codex)'
}

@test "desk brief: a train shows its own repo's review, though another repo's has the same ID (#154)" {
  local id=train-a-b-c-20261211-5
  checkout one a-b/c
  checkout two a/b-c
  enable a-b/c
  enable a/b-c
  train a-b/c 20261211-5 "{\"status\": \"open\", \"phase\": \"review\", \"review_id\": \"$id\"}"
  train a/b-c 20261211-5 "{\"status\": \"open\", \"phase\": \"review\", \"review_id\": \"$id\"}"
  use_rex_pair "[[\"$id\", \"$HOME/one\", \"2026-12-12T01:00:00Z\", 1, \"HOLD\"],
    [\"$id\", \"$HOME/two\", \"2026-12-12T02:00:00Z\", 2, \"SHIP\"]]"
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[0].conductors[] | [.repo, .review.verdict]] | sort')" '[["a-b/c","HOLD"],["a/b-c","SHIP"]]'
}

@test "desk brief: a long repo name's second review is found, though its ID is cut shorter" {
  local repo
  repo="$(printf 'r%.0s' {1..60})"
  checkout long "o/$repo"
  with_project "[{\"id\": \"I1\", \"ref\": \"o/$repo#12\", \"status\": \"In Progress\"}]"
  claim "o/$repo" 12 lane-1
  use_rex_pair "[[\"$("$HOPPER" review-id "o/$repo" 12 2)\", \"$HOME/long\", \"2026-12-12T01:00:00Z\", 3, \"SHIP\"]]"
  brief --json
  assert_equal "$(pick '.machines[0].lanes[0].review.n')" 3
}

@test "desk brief: an item's 21st review is found, one whose count is its number, and no other item's (#154)" {
  checkout app o/app
  checkout two o/app-2
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2", "status": "In Progress"},
    {"id": "I3", "ref": "o/app-2#2", "status": "In Progress"}, {"id": "I4", "ref": "o/app#4", "status": "In Progress"}]'
  claim o/app 1 lane-1
  claim o/app 2 lane-2
  claim o/app-2 2 lane-3
  claim o/app 4 lane-4
  use_rex_pair "[
    [\"hopper-app-1-21\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 21, \"SHIP\"],
    [\"hopper-app-2-2\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 22, \"SHIP\"],
    [\"hopper-app-2-2\", \"$HOME/two\", \"2026-12-12T01:00:00Z\", 23, \"SHIP\"],
    [\"hopper-app-4-01\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 24, \"SHIP\"],
    [\"hopper-app-4-1\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 25, \"SHIP\"],
    [\"hopper-web-4-2\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 26, \"SHIP\"],
    [\"hopper-app-14\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 27, \"SHIP\"],
    [\"hopper-app-4-1234567890123456789012345\", \"$HOME/app\", \"2026-12-12T01:00:00Z\", 28, \"SHIP\"]]"
  brief --json
  assert_success
  assert_equal "$stderr" ''
  assert_equal "$(pick '[.machines[0].lanes[] | [.lane, .review.n, .review_limit]] | sort')" \
    '[["lane-1",21,null],["lane-2",22,null],["lane-3",23,null],["lane-4",null,null]]'
}

@test "desk brief: no review among rex-pair's newest 50 is said, as an older one isn't searched (#154)" {
  local n
  use_rex
  checkout app o/app
  enable o/app
  enable o/web
  train o/app 20261211-5 '{"status": "open", "phase": "review", "review_id": "train-o-app-20261211-5"}'
  train o/web 20261211-5 '{"status": "open", "phase": "ci"}'
  claim o/app 1 lane-1
  # A stale record, whose registered pane stays as a lane without an item.
  pane a idle
  register a lane o/app
  claim o/app 5 lane-5 block:a
  for n in 49 50; do
    use_rex_pair "$(jq -nc --argjson n "$n" --arg d "$HOME/app" '[range($n) | ["hopper-app-\(. + 100)", $d, "2026-12-12T01:00:00Z", 1, "SHIP"]]')"
    brief --json
    assert_success
    if [ "$n" = 49 ]; then
      assert_equal "$(pick '[.. | objects | select(has("review_limit"))]')" '[]'
    else
      assert_equal "$(pick '[.machines[0].lanes[] | [.ref, .review, .review_limit]]')" '[["o/app#1",null,50],[null,null,null]]'
      assert_equal "$(pick '[.machines[0].conductors[] | [.repo, .review, .review_limit]]')" '[["o/app",null,50],["o/web",null,null]]'
    fi
  done
  brief
  assert_output --partial 'lane-1 (o/app): o/app#1, no review among the newest 50'
  assert_output --partial 'train 20261211-5 at review, no review among the newest 50'
  # Found among the 50: it is the newest, so nothing is missing.
  use_rex_pair "$(jq -nc --arg d "$HOME/app" '[range(50) | ["hopper-app-\(. + 1)", $d, "2026-12-12T01:00:00Z", 1, "SHIP"]]')"
  brief --json
  assert_equal "$(pick '.machines[0].lanes[0] | [.review.run, .review_limit]')" '["hopper-app-1",null]'
}

# A HopperLaneItems answer: [REF, COMMENT...]...
comments() { # JSON
  jq -c '{data: {nodes: map({__typename: "Issue", id: "C_\(.[0])",
    comments: {nodes: [.[1:][] | {body: ., createdAt: "2026-12-10T10:00:00Z"}]}})}}' <<<"$1" >"$MOCK_GH_DIR/HopperLaneItems.out"
}
# The brief's first item under Next is the one that lane next takes.
same_as_lane_next() { # REF WHY
  brief --json
  assert_success
  assert_equal "$(pick '.repos[] | select(.repo == "o/app") | .next[0] | [.ref, .why]')" "[\"$1\",\"$2\"]"
  run --separate-stderr "$HOPPER" lane next o/app --json
  assert_equal "$(pick '[.ref, .why]')" "[\"$1\",\"$2\"]"
}

@test "desk brief: Next starts with what lane next takes, a bumped item before the queue (#154)" {
  with_project '[
    {"id": "I1", "ref": "o/app#1", "priority": "P0", "status": "Todo"},
    {"id": "I4", "ref": "o/app#4", "priority": "P3", "status": "Todo", "queue": 1},
    {"id": "I5", "ref": "o/app#5", "priority": "P3", "status": "Todo"},
    {"id": "I6", "ref": "o/web#6", "priority": "P0", "status": "Todo"},
    {"id": "I7", "ref": "o/web#7", "priority": "P3", "status": "Todo"}]'
  comments '[["o/app#5", "Implemented in o/app#9.", "Train bump: t-3\n\nCI failed."], ["o/web#7", "Train bump: t-4"],
    ["o/app#1"], ["o/app#4"], ["o/web#6"]]'
  brief --json
  assert_equal "$(pick '[.next_error, (.repos[] | [.next[] | [.ref, .why]])]')" \
    '[null,[["o/app#5","bump"],["o/app#4","queue"],["o/app#1","priority"]],[["o/web#7","bump"],["o/web#6","priority"]]]'
  # One question for all repos.
  assert_equal "$(grep -c '^input=.*HopperLaneItems' "$MOCK_GH_LOG")" 1
  same_as_lane_next o/app#5 bump
  # A bump that isn't the newest comment no longer counts.
  comments '[["o/app#5", "Train bump: t-3", "Implemented in o/app#9."]]'
  same_as_lane_next o/app#4 queue
}

@test "desk brief: comments that can't be read cost only the order, and that is said (#154)" {
  answer HopperLaneItems '{"data":{}}'
  brief --json
  assert_success
  assert_equal "$stderr" ''
  assert_equal "$(pick '[.board, (.next_error | type), (.repos[0] | (.needs_you | length), .next[0].ref), .machines[0].error]')" \
    '[null,"string",1,"o/app#3",null]'
  brief
  assert_success
  assert_line --partial 'The board: the order under Next may be wrong'
  assert_line --partial "isn't what hopper expects"
}

TLS_TIMEOUT='Post "https://api.github.com/graphql": net/http: TLS handshake timeout'

@test "desk brief: why the comments can't be read is GitHub's reason, not always the login (#154)" {
  answer_exit HopperLaneItems 1 "$TLS_TIMEOUT"
  brief --json
  assert_success
  assert_equal "$stderr" ''
  assert_equal "$(pick '[.board, (.repos[0] | (.needs_you | length), .next[0].ref), .machines[0].error]')" '[null,1,"o/app#3",null]'
  [[ "$(pick .next_error)" == *"the order under Next may be wrong"*"can't reach GitHub"* ]] || false
  [[ "$(pick .next_error)" != *"gh auth status"* ]] || false
  assert_equal "$(grep -c '^input=.*HopperLaneItems' "$MOCK_GH_LOG")" 3

  answer_exit HopperLaneItems 1 'gh: no (HTTP 401)'
  : >"$MOCK_GH_LOG"
  brief --json
  assert_success
  [[ "$(pick .next_error)" == *"check gh auth status"* ]] || false
  assert_equal "$(grep -c '^input=.*HopperLaneItems' "$MOCK_GH_LOG")" 1
}

@test "desk brief: comments that can be read at the second try cost nothing (#154)" {
  with_project '[{"id": "I4", "ref": "o/app#4", "status": "Todo", "queue": 1}, {"id": "I5", "ref": "o/app#5", "status": "Todo"}]'
  comments '[["o/app#4"], ["o/app#5", "Train bump: t-3"]]'
  answer_exit HopperLaneItems.1 1 "$TLS_TIMEOUT"
  brief --json
  assert_success
  assert_equal "$(pick '[.next_error, .repos[0].next[0].ref]')" '[null,"o/app#5"]'
  assert_equal "$(grep -c '^input=.*HopperLaneItems' "$MOCK_GH_LOG")" 2
}

@test "desk brief: a board that can't be reached says so, and the machines stay (#154)" {
  answer_exit HopperProject 1 "$TLS_TIMEOUT"
  brief --json
  assert_success
  [[ "$(pick .board.error)" == "\"can't reach GitHub to read project 1 of o"* ]] || false
  assert_equal "$(pick '[(.machines | length), .machines[0].error]')" '[1,null]'
}

@test "desk brief: an answer that leaves out one item's comments is said too (#154)" {
  with_project '[{"id": "I4", "ref": "o/app#4", "status": "Todo", "queue": 1}, {"id": "I5", "ref": "o/app#5", "status": "Todo"}]'
  local edit
  comments '[["o/app#4"], ["o/app#5", "Train bump: t-3"]]'
  local good="$MOCK_GH_DIR/good"
  cp "$MOCK_GH_DIR/HopperLaneItems.out" "$good"
  brief --json
  assert_equal "$(pick '[.next_error, .repos[0].next[0].ref]')" '[null,"o/app#5"]'
  for edit in '.data.nodes[1] = null' 'del(.data.nodes[1])' '.data.nodes[1].comments = null'; do
    jq -c "$edit" "$good" >"$MOCK_GH_DIR/HopperLaneItems.out"
    brief --json
    assert_success
    assert_equal "$(pick '[(.next_error | type), .repos[0].next[0].ref]')" '["string","o/app#4"]'
    [[ "$(pick .next_error)" == *"leaves out some items' comments"* ]] || false
  done
}

@test "desk brief: comments of a wrong type cost only their own item's, never the board (#154)" {
  with_project '[
    {"id": "I2", "ref": "o/app#2", "status": "Needs you"},
    {"id": "I4", "ref": "o/app#4", "status": "Todo", "queue": 1},
    {"id": "I5", "ref": "o/app#5", "status": "Todo"},
    {"id": "I6", "ref": "o/web#6", "status": "Needs you"},
    {"id": "I7", "ref": "o/web#7", "status": "Todo"}]'
  comments '[["o/app#4", "hello"], ["o/app#5", "Train bump: t-3"], ["o/web#7"]]'
  local edit good="$MOCK_GH_DIR/good"
  cp "$MOCK_GH_DIR/HopperLaneItems.out" "$good"
  for edit in '.comments.nodes = "x"' '.comments.nodes = {"a": "x"}' '.comments.nodes = 7' '.comments = "x"' \
    '. = "x"' '.id = 7' '.comments.nodes = ["x"]' '.comments.nodes[0].body = 7' '.comments.nodes[0].createdAt = {}'; do
    jq -c ".data.nodes[0] |= ($edit)" "$good" >"$MOCK_GH_DIR/HopperLaneItems.out"
    brief --json
    assert_success
    assert_equal "$edit $(pick '[.board, [.repos[] | [.repo, .needs_you[].ref, .next[].ref]]]')" \
      "$edit "'[null,[["o/app","o/app#2","o/app#5","o/app#4"],["o/web","o/web#6","o/web#7"]]]'
    [[ "$(pick .next_error)" == *"leaves out some items' comments"* ]] || false
  done
}

@test "desk brief: GitHub's message without a final newline doesn't hide hopper's reason (#154)" {
  answer_exit HopperLaneItems 1
  printf '%s' "$TLS_TIMEOUT" >"$MOCK_GH_DIR/HopperLaneItems.err"
  brief --json
  assert_success
  [[ "$(pick .next_error)" == *"can't reach GitHub"* ]] || false
  [[ "$(pick .next_error)" != *"gh auth status"* ]] || false
}

@test "desk brief, lane next: comments can be longer than an argument may be (#154)" {
  with_project '[{"id": "I4", "ref": "o/app#4", "status": "Todo", "queue": 1}, {"id": "I5", "ref": "o/app#5", "status": "Todo"}]'
  # More than macOS takes for all arguments together, and Linux for one.
  comments "$(jq -nc '[["o/app#4", ("x" * 60000 | ., ., ., ., ., ., ., ., ., ., ., ., ., ., ., ., ., ., ., .)], ["o/app#5", "Train bump: t-3"]]')"
  same_as_lane_next o/app#5 bump
}

# An ssh that logs its arguments and runs $HOME/hosts/HOST.
use_ssh() {
  # shellcheck disable=SC2016 # for the script to expand
  fake ssh 'printf "%s\n" "$@" >"$HOME/ssh.$$.args"
while [ "$1" != -- ]; do shift; done
exec bash "$HOME/hosts/$2" "$3"'
}

@test "desk brief: another machine is asked over ssh for its own state" {
  use_ssh
  write_config owner=o project=1 'machine=me@mini   # the small one' machine=me@mini
  # The other machine: its own state folder, and hopper in ~/.local/bin.
  mkdir -p "$HOME/mini/.local/bin"
  ln -s "$HOPPER" "$HOME/mini/.local/bin/hopper"
  # shellcheck disable=SC2016 # for the script to expand
  printf 'export HOME=%q XDG_STATE_HOME=%q\necho "Welcome!" >&2\neval "$1"\n' "$HOME/mini" "$HOME/mini/state" >"$HOME/hosts/me@mini"
  (
    XDG_STATE_HOME="$HOME/mini/state"
    STATE="$XDG_STATE_HOME/hopper/trains"
    enable o/web
    claim o/app 1 lane-9
    claim o/app 5 lane-8
    "$HOPPER" desk note 'on the mini'
  )
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[] | [.local, .error, [.trains[].repo], [.lanes[].lane], [.notes[].text]]]')" \
    '[[true,null,[],[],[]],[false,null,["o/web"],["lane-9"],["on the mini"]]]'
  assert_equal "$(pick '[.machines[1].name, [.repos[].repo]]')" '["me@mini",["o/app","o/web"]]'
  # shellcheck disable=SC2016 # what is sent, not expanded here
  assert_equal "$(cat "$HOME"/ssh.*.args)" '-o
BatchMode=yes
-o
ConnectTimeout=5
-o
ServerAliveInterval=5
-o
ServerAliveCountMax=2
--
me@mini
sh -c '\''PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$PATH" exec hopper desk machine --json'\'
}

@test "desk brief: a machine that can't be reached, is too old, answers junk or hangs is one line" {
  use_ssh
  write_config owner=o project=1 machine=off machine=bare machine=old machine=junk machine=hung
  echo 'echo "ssh: connect to host off port 22: timed out" >&2; exit 255' >"$HOME/hosts/off"
  echo 'exit 127' >"$HOME/hosts/bare"
  echo 'echo "hopper: unknown command: desk" >&2; exit 2' >"$HOME/hosts/old"
  echo 'echo "{\"v\": 1}"' >"$HOME/hosts/junk"
  echo 'exec sleep 300 3>&-' >"$HOME/hosts/hung"
  HOPPER_DESK_WAIT=10 brief
  assert_success
  assert_line "off: can't be reached with ssh: ssh: connect to host off port 22: timed out"
  assert_line --partial 'bare: hopper is not on PATH there'
  assert_line --partial 'old: its hopper has no desk command yet'
  assert_line --partial "junk: its answer isn't one this hopper can read"
  assert_line --partial "hung: it didn't answer within 10 seconds"
  assert_line --partial 'o/app#2  Two'
}

@test "desk brief: a wrong type anywhere in a machine's answer is that machine's one line" {
  use_ssh
  write_config owner=o project=1 machine=mini
  enable o/app
  claim o/app 1 lane-1
  "$HOPPER" desk note x
  local good edit
  good="$("$HOPPER" desk machine --json)"
  # shellcheck disable=SC2016 # for the script to expand
  echo 'cat "$HOME/answer"' >"$HOME/hosts/mini"
  printf '%s\n' "$good" >"$HOME/answer"
  brief --json
  assert_equal "$(pick '.machines[1].error')" null
  for edit in '.lanes[0] = 5' '.lanes[0].ref = 5' '.trains[0].repo = null' '.trains[0].stopped = "x"' \
    '.lanes[0].review_limit = "x"' '.lanes[0].review_limit = null' \
    '.conductors[0].review_limit = []' '.conductors[0].review_limit = null' '.trains[0].recent = [1]' '.notes[0].text = {}' '.conductors[0].repo = []' '.cursor.from = "1"' '.v = 2' '[.]'; do
    jq -c "$edit" <<<"$good" >"$HOME/answer"
    brief --json
    assert_success
    [ "$(pick '.machines[1] | .error != null and (has("lanes") | not)')" = true ] || {
      echo "taken as good: $edit"
      return 1
    }
  done
}

@test "desk brief: machine= must be an ssh host, not an option" {
  write_config owner=o project=1 machine=-oProxyCommand=x
  brief
  assert_failure 1
  [[ "$stderr" == *'machine= in'*'takes an ssh host'* ]] || false
}

@test "desk brief: a board that can't be read is one line, and the lanes still show" {
  enable o/app
  claim o/app 1 lane-1
  answer_exit HopperProject 1 'no network'
  brief
  assert_success
  assert_line --partial "The board: can't read project 1 of o"
  assert_line --partial 'lane-1 (o/app): o/app#1'
  assert_line --partial 'o/app: running'
}

@test "desk brief: damaged files on this machine leave the rest standing" {
  enable o/app
  enable o/web
  train o/app 20261211-1 '{"status": "shipped", "shipped_at": "2026-12-11T10:00:00Z"}'
  train o/app 20261211-2 '{"status": "shipped", "shipped_at": "2026-12-11T11:00:00Z"}'
  printf '{"id"' >"$STATE/o/app/runs/20261211-1/state.json"
  train o/web 20261211-1 '{}'
  printf '{"id"' >"$STATE/o/web/runs/20261211-1/state.json"
  mkdir -p "$XDG_STATE_HOME/hopper/desk" "$XDG_STATE_HOME/hopper/lanes/o/app"
  printf 'junk' >"$XDG_STATE_HOME/hopper/desk/notes.json"
  printf 'junk' >"$XDG_STATE_HOME/hopper/desk/cursor"
  printf '{"kind":"parked"}\n' >"$XDG_STATE_HOME/hopper/events.jsonl"
  printf 'junk' >"$XDG_STATE_HOME/hopper/lanes/o/app/7.json"
  claim o/app 1 lane-1
  register a lane o/app
  printf 'junk' >"$XDG_STATE_HOME/hopper/wake/block_b.json"
  register c lane o/web
  brief --json
  assert_success
  assert_equal "$(pick '[.machines[0].lanes[] | select(.ref == null) | .block]')" '["block:a","block:c"]'
  # From the log's beginning: its end would hide events that nobody pushed.
  assert_equal "$(pick '.machines[0].cursor | [.saved, .end, .from, (.error | test("damaged"))]')" '[null,1,0,true]'
  assert_equal "$(pick '.machines[0] | [.error, .notes, (.notes_error | test("damaged")), [.lanes[].ref | strings]]')" \
    '[null,[],true,["o/app#1"]]'
  assert_equal "$(pick '.machines[0].trains[0].recent | map(.id)')" '["20261211-2"]'
  brief
  assert_success
  assert_output --partial 'notes.json are damaged'
  assert_output --partial 'hopper/desk/cursor is damaged, so go on from event 0'
  assert_output --partial 'Go on from event 0.'
  assert_output --partial "o/web: its train state on this machine can't be read."
}

@test "desk brief: when the registered panes can't be read, it says so, not that none is registered (#98)" {
  enable o/app
  printf 'not a folder' >"$XDG_STATE_HOME/hopper/wake"
  brief --json
  assert_success
  assert_equal "$(pick '.machines[0] | [(.error | test("can.t be read")), has("conductors")]')" '[true,false]'
  assert_equal "$(pick '.repos[0].needs_you[0].ref')" '"o/app#2"'
  [[ "$stderr" == *"can't read the registered panes"* ]] || false
}

@test "desk brief: notes with the same number twice are damaged, not shown as good (#154)" {
  mkdir -p "$XDG_STATE_HOME/hopper/desk"
  printf '{"next":2,"notes":[{"n":1,"at":"x","text":"a"},{"n":1,"at":"x","text":"b"}]}\n' >"$XDG_STATE_HOME/hopper/desk/notes.json"
  brief --json
  assert_success
  assert_equal "$(pick '.machines[0] | [.notes, (.notes_error | test("damaged"))]')" '[[],true]'
}

@test "desk brief: a log shorter than the saved cursor goes on from its end; an unreadable one is said" {
  mkdir -p "$XDG_STATE_HOME/hopper/desk"
  printf '9\n' >"$XDG_STATE_HOME/hopper/desk/cursor"
  printf '{"kind":"parked"}\n' >"$XDG_STATE_HOME/hopper/events.jsonl"
  brief --json
  assert_equal "$(pick '.machines[0].cursor')" '{"saved":9,"end":1,"from":1}'
  [ "$(id -u)" -ne 0 ] || skip 'root reads everything'
  chmod 000 "$XDG_STATE_HOME/hopper/events.jsonl"
  brief --json
  assert_success
  assert_equal "$(pick '.machines[0].cursor | [.saved, .end, .from, (.error | type)]')" '[9,null,9,"string"]'
  assert_equal "$(pick '[.repos[].repo]')" '["o/app"]'
}

@test "desk brief: titles can't send control characters to the terminal" {
  with_project '[{"id": "I1", "ref": "o/app#1", "title": "a\u001b[2Jb", "status": "Needs you"}]'
  brief
  assert_success
  assert_output --partial 'o/app#1  a [2Jb'
}

# ---- the owner's answer, cut off halfway (plugin/skills/desk/SKILL.md) -------------------

ANSWERED='[{"id": "I2", "ref": "o/app#2", "title": "Two", "status": "Todo"}]'

@test "desk: an answer whose queueing was refused is finished after a restart, and posted once (#154)" {
  local lock="$XDG_STATE_HOME/hopper/board.lock"
  run "$HOPPER" desk note 'Answer 5ac1 to o/app#2, not applied yet: "use v2"'
  assert_output 'note 1: Answer 5ac1 to o/app#2, not applied yet: "use v2"'
  run "$HOPPER" status o/app#2 todo --comment 'Owner answer: use v2 (desk answer 5ac1)'
  assert_success
  with_project "$ANSWERED"
  # Another command, such as a train's bump, is changing the queue. Without a board lock (#179), the
  # refusal is GitHub's.
  mkdir -p "$lock"
  : >"$lock/pid.$$"
  grep -q '^board_lock()' "$REPO_ROOT"/lib/hopper/*.sh || answer_exit HopperSetNumber 1
  HOPPER_LANE_LOCK_WAIT=0 run "$HOPPER" queue add o/app#2
  assert_failure 1
  # A fresh desk: nothing waits on the owner, and only the note says that something is left.
  comments '[["o/app#2"]]'
  brief --json
  assert_success
  assert_equal "$(pick '[.repos[].needs_you[]]')" '[]'
  assert_equal "$(pick '[.machines[0].notes[].text]')" '["Answer 5ac1 to o/app#2, not applied yet: \"use v2\""]'
  # It does only what is left.
  rm -r "$lock"
  rm -f "$MOCK_GH_DIR/HopperSetNumber.exit"
  run "$HOPPER" queue add o/app#2
  assert_success
  assert_output 'queued: o/app#2 (at 1)'
  "$HOPPER" desk note --done 1
  brief --json
  assert_equal "$(pick '[.machines[0].notes[]]')" '[]'
  assert_equal "$(grep -c '^arg=Owner answer: use v2 (desk answer 5ac1)$' "$MOCK_GH_LOG")" 1
}

@test "desk: an answer cut off between the status and the comment is still in its note (#154)" {
  # As the skill writes it: a JSON string, so that line breaks, tabs and what a shell would read stay.
  local answer=$'use v2:\n\n\tport: "$PORT" `x` \\n' text
  "$HOPPER" desk note "Answer 5ac1 to o/app#2, not applied yet: $(jq -n --arg a "$answer" '$a')"
  answer_exit issue-comment 1
  run --separate-stderr "$HOPPER" status o/app#2 todo --comment "Owner answer: $answer (desk answer 5ac1)"
  assert_failure 1
  [[ "$stderr" == *"set o/app#2 to Todo, but couldn't post the comment."* ]] || fail "$stderr"
  with_project "$ANSWERED"
  comments '[["o/app#2"]]'
  brief --json
  assert_equal "$(pick '[.repos[].needs_you[]]')" '[]'
  # A fresh desk reads the answer as it was given, from the plain brief too.
  brief
  text="$(sed -n 's/^    1\. Answer 5ac1 to o\/app#2, not applied yet: \(.*\) ([^()]*)$/\1/p' <<<"$output")"
  assert_equal "$(jq -rs add <<<"$text")" "$answer"
  # Setting Todo again is no error, and posts the answer.
  rm "$MOCK_GH_DIR/issue-comment.exit"
  run "$HOPPER" status o/app#2 todo --comment "Owner answer: $answer (desk answer 5ac1)"
  assert_success
  assert_output 'o/app#2: Todo (commented)'
}

@test "desk: a note that can't be written fails, so the answer stops before GitHub (#154)" {
  mkdir -p "$XDG_STATE_HOME/hopper/desk"
  echo broken >"$XDG_STATE_HOME/hopper/desk/notes.json"
  run "$HOPPER" desk note 'Answer 5ac1 to o/app#2, not applied yet: "use v2"'
  assert_failure 1
  [ ! -s "$MOCK_GH_LOG" ]
}

@test "desk: without a project, an item's status is unknown, and its answer's note stays (#154)" {
  "$HOPPER" desk note 'Answer 5ac1 to o/app#2, not applied yet: "use v2"'
  rm "$XDG_CONFIG_HOME/hopper/config"
  answer issue-view '{"number": 2, "title": "Two", "state": "OPEN", "url": "https://github.com/o/app/issues/2", "body": "B",
    "labels": [], "author": {"login": "a"}, "createdAt": "2026-12-12T01:00:00Z",
    "comments": [{"author": {"login": "a"}, "createdAt": "2026-12-12T02:00:00Z", "body": "Owner answer: use v2 (desk answer 5ac1)"}]}'
  # The comment is there and the command succeeds, but this says nothing about the board.
  run "$HOPPER" brief o/app#2
  assert_success
  assert_output --partial 'Status: not in Hopper'
  assert_output --partial '(desk answer 5ac1)'
  assert_equal "$(jq -c '[.notes[].n]' "$XDG_STATE_HOME/hopper/desk/notes.json")" '[1]'
}

@test "desk: a long answer whose notes were half dropped still has its ID (#154)" {
  "$HOPPER" desk note 'Answer 5ac1 1/2 to o/app#2, not applied yet: "use v2, "'
  "$HOPPER" desk note 'Answer 5ac1 2/2 to o/app#2, not applied yet: "not v1"'
  # The parts go together as the skill says.
  brief --json
  assert_equal "$(jq -r '.machines[0].notes[].text | sub("^[^:]*: "; "")' <<<"$output" | jq -rs add)" 'use v2, not v1'
  "$HOPPER" desk note --done 1
  brief --json
  assert_equal "$(pick '[.machines[0].notes[].text]')" '["Answer 5ac1 2/2 to o/app#2, not applied yet: \"not v1\""]'
}

@test "desk: two machines can have a note of the same number, and --done drops only this one's (#154)" {
  use_ssh
  write_config owner=o project=1 machine=me@mini
  mkdir -p "$HOME/mini/.local/bin"
  ln -s "$HOPPER" "$HOME/mini/.local/bin/hopper"
  # shellcheck disable=SC2016 # for the script to expand
  printf 'export HOME=%q XDG_STATE_HOME=%q\neval "$1"\n' "$HOME/mini" "$HOME/mini/state" >"$HOME/hosts/me@mini"
  XDG_STATE_HOME="$HOME/mini/state" "$HOPPER" desk note 'Answer 5ac1 to o/app#2, not applied yet: "yes"'
  "$HOPPER" desk note 'ship #3 first'
  # The plain brief says whose notes they are: the desk finishes only this machine's.
  brief
  assert_success
  [[ "$output" == *'(this machine)'*'1. ship #3 first'*$'\nme@mini\n'*'1. Answer 5ac1 to o/app#2'* ]] || fail "$output"
  "$HOPPER" desk note --done 1
  brief --json
  assert_equal "$(pick '[.machines[] | [.notes[].text]]')" '[[],["Answer 5ac1 to o/app#2, not applied yet: \"yes\""]]'
}

@test "claim: the record names the pane that claimed for itself, and not for another lane (#154)" {
  local record="$XDG_STATE_HOME/hopper/lanes/o/app/3.json"
  REX_BLOCK=block:me REX_PAIR_LANE=2 run "$HOPPER" claim o/app#3
  assert_success
  assert_equal "$(jq -c '[.lane, .block]' "$record")" '["lane-2","block:me"]'
  REX_BLOCK=block:me REX_PAIR_LANE=2 run "$HOPPER" claim o/app#3 --lane lane-7
  assert_equal "$(jq -c '[.lane, .block]' "$record")" '["lane-7",null]'
  run "$HOPPER" claim o/app#3
  assert_equal "$(jq -c '[.lane, .block]' "$record")" '[null,null]'
}
