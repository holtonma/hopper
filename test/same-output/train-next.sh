# shellcheck shell=bash
# hopper train next, for scripts/same-output. A time near the run is compared in the JSON only: the text has
# just the local time.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="train next"
# shellcheck source=gate.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/gate.bash"

next_json() {
  github
  hopper_run train next o/app --json
}
both() {
  next_json
  hopper_run train next o/app
}
ID=20200101-1
train() { train_state o/app "$ID" "$(jq -nc --arg id "$ID" --arg b "$BASE" --arg h "$HEAD2" --arg w "$HOME/git/app" '
  {id: $id, status: "open", phase: "open", merge: null, default_branch: "main", base: $b, worktree: $w, plan: "/p.md",
   release: {pr: 900, head: $h, branch: "release/x"}, cars: []}' | jq -c "${1:-.}")"; } # [JQ-EDIT]
shipped() {                                                                             # ID MINUTES-AGO [JQ-EDIT]
  train_state o/app "$1" "$(jq -nc --arg id "$1" --arg at "$(ago "$2")" --arg day "$(day_in America/New_York)" \
    '{id: $id, status: "shipped", merged_at: $at, merged_day: $day}' | jq -c "${3:-.}")"
}

case_arguments() {
  gate
  github
  hopper_run train next --x
  hopper_run train next o/app o/web
  hopper_run train next app
  hopper_run train next ''
  hopper_run train next
  hopper_run train next --json O/App
  answer_exit repo-view 1
  hopper_run train next
  no_git
}

case_nothing_ready() {
  local status
  gate
  both
  for status in Todo Waiting 'In Progress' 'in review' Done 'Needs you'; do
    ITEMS="$(jq -nc --arg s "$status" '[{id: "I1", ref: "o/app#1", status: $s}, {id: "I2", ref: "o/web#1", status: "Todo"}]')"
    next_json
  done
  ITEMS='[{"id": "I1", "ref": "O/App#1"}]'
  next_json
  no_git
}

case_cars() {
  gate
  car 300
  both
  shipped 20200101-1 100 # the timer runs: 3 hours
  next_json
  shipped 20200101-1 200
  both
  settings '.trains.cars_per_train = 2'
  shipped 20200101-1 100
  car 310 '.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0] |= (.conclusion = null | .status = "QUEUED")'
  next_json
  no_cars
  car 300
  car 310
  both
  no_cars
  car 300 '.mergeable = "UNKNOWN"'
  next_json
  no_cars
  car 300 '.commits.nodes[0].commit.statusCheckRollup = null'
  next_json
  no_git
}

case_send_back_and_park() {
  gate
  car 300 '.mergeable = "CONFLICTING"'
  both
  car 310 '.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion = "FAILURE"'
  both
  no_cars
  car 300 '.labels.nodes = [{name: "needs-owner"}]'
  both
  date +%s >"$TRAINS/o/app/park-failed"
  next_json
  echo 1700000000 >"$TRAINS/o/app/park-failed"
  both
  echo soon >"$TRAINS/o/app/park-failed"
  both
  car 310 # one that is ready waits for the park
  both
  no_git
}

case_budget_and_window() {
  local zone
  gate
  car 300
  settings '.trains.per_day = 1'
  shipped 20200101-1 1
  # Its opening is the next midnight, which comes near the run once a day.
  for zone in America/New_York UTC Asia/Kolkata; do
    settings ".trains.per_day = 1 | .windows.timezone = \"$zone\""
    shipped 20200101-1 1 ".merged_day = \"$(day_in "$zone")\""
    next_json
  done
  settings '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2098-01-01T09:30", "why": "long"}]'
  both
  settings '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2098-01-01T09:30"}, {"from": "2097-01-01T00:00", "to": "2099-06-01T00:00"}]'
  both
  settings '.windows.open = [{"days": ["mon"], "from": "09:00", "to": "10:00"}]
    | .windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2098-01-01T00:00"}]'
  both
  no_git
}

case_stopped() {
  gate
  car 300
  printf 'enough\n2026-12-01T00:00:00Z\n' >"$TRAINS/o/app/stop"
  both
  shipped 20200101-1 100 '.status = "revert-failed"'
  both
  shipped 20200101-1 100 '.status = "revert-failed" | .settings = {deploy: {none: true}}'
  both
  ID=20200102-1
  train
  both
  rm "$TRAINS/o/app/stop"
  settings '.version = 2'
  both
  answer_exit HopperCars 1 'gh: no'
  hopper_run train next o/app
  no_git
}

case_merged() {
  gate
  printf 'enough\n2026-12-01T00:00:00Z\n' >"$TRAINS/o/app/stop"
  train '.merge = "abc"'
  both
  train '.phase = "merge"'
  both
  train '.merge = "abc" | .phase = "revert" | .review_id = "r" | .settings = {deploy: {none: true}}'
  both
  train '.merge = "abc" | .settings = {deploy: {none: true}} | .unchecked = "nothing ran" | .unchecked_fix = "fix CI"'
  both
  train '.merge = "abc" | .settings = {deploy: {none: true}} | .unchecked = "nothing ran" | .unchecked_fix = "fix CI" | .reverting = true'
  both
  rm "$TRAINS/o/app/stop"
  train '.merge = "abc" | .settings = {deploy: {none: true}} | .unchecked = "nothing ran" | .unchecked_fix = "fix CI"'
  both
  no_git
}

case_cars_to_return() {
  local now
  gate
  now="$(date +%s)"
  shipped 20200101-1 100 '.status = "reverted" | .unreturned = [{number: 1, told: null, reopened: false}]'
  both
  shipped 20200101-1 100 ".status = \"reverted\" | .unreturned = [{number: 1, told: null, reopened: false}] | .return_tries = {n: 1, at: $((now + 60))}"
  next_json
  shipped 20200101-2 100 '.status = "reverted" | .unreturned = [{number: 2, told: null, reopened: false}] | .return_tries = {n: 2, at: 1700000000}'
  both
  shipped 20200101-1 100 '.status = "reverted" | .unreturned = []'
  shipped 20200101-2 100 '.status = "reverted" | .unreturned = [{number: 2, told: null, reopened: false}] | .return_tries = {n: 3, at: 1700000000}'
  both
  no_git
}

case_open_train() {
  local now pid="$$"
  gate
  car 300
  train
  both
  train '.base = "0000000"'
  both
  train '.base = "0000000" | .status = "assembling"'
  both
  settings '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2098-01-01T09:30"}]'
  train '.base = "0000000"'
  both
  train
  both
  settings .
  github
  answer HopperBranchHead '{"data": {"repository": {"ref": null}}}'
  hopper_run train next o/app
  answer_exit HopperBranchHead 1 'gh: no'
  hopper_run train next o/app
  rm "$MOCK_GH_DIR/HopperBranchHead.exit" "$MOCK_GH_DIR/HopperBranchHead.err"
  now="$(date +%s)"
  train '.push_check = {result: "refused", session: "other", refusals: 1}'
  both
  train '.push_check = {result: "refused", session: "other", refusals: 3}'
  both
  train ".push_check = {result: \"unreachable\", at: $((now - 60))}"
  next_json
  train '.push_check = {result: "unreachable", at: 1700000000}'
  both
  train '.review_id = "train-app-1"'
  both
  review train-app-1 "$HEAD1"
  both
  review train-app-1 "$HEAD2"
  both
  # A depart at work: this process, when its record says when it started.
  jq -nc --argjson pid "$pid" --arg id "$ID" --arg at "$(LC_ALL=C TZ=UTC ps -o lstart= -p "$pid" | tr -s ' ')" \
    '{train: $id, doing: "depart", since: "2026-12-01T00:00:00Z", testing: [], pid: $pid, started: $at}' >"$TRAINS/o/app/busy.$pid.json"
  next_json
  rm "$TRAINS/o/app/busy.$pid.json"
  no_git
}

case_a_mac_that_sleeps() {
  gate
  car 300
  train
  mkdir bin
  export PATH="$HOME/bin:$PATH"
  printf '#!/bin/bash\necho Darwin\n' >bin/uname
  printf '#!/bin/bash\necho "Now drawing from '"'"'Battery Power'"'"'"\n' >bin/pmset
  printf '#!/bin/bash\nexit 0\n' >bin/ioreg
  chmod +x bin/*
  next_json
  printf '#!/bin/bash\necho "Now drawing from '"'"'AC Power'"'"'"\n' >bin/pmset
  both
  # shellcheck disable=SC2016 # for the script
  printf '#!/bin/bash\nprintf "%%s\\n" "\\"AppleClamshellState\\" = Yes" "\\"AppleClamshellCausesSleep\\" = Yes"\n' >bin/ioreg
  next_json
  no_git
}

case_broken_main() {
  gate
  car 300
  jq -nc --arg b "$BASE" --arg h "$HEAD2" '{sha: $b, ready: [{pr: "o/app#300", head: $h}]}' >"$TRAINS/o/app/broken-base"
  next_json
  jq -nc --arg b "$BASE" '{sha: $b, ready: []}' >"$TRAINS/o/app/broken-base"
  both
  jq -nc --arg h "$HEAD2" '{sha: "0000000", ready: [{pr: "o/app#300", head: $h}]}' >"$TRAINS/o/app/broken-base"
  both
  echo nope >"$TRAINS/o/app/broken-base"
  both
  no_git
}
