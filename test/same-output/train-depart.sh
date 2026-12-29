# shellcheck shell=bash
# hopper train depart, for scripts/same-output (#345): what it does up to the merge, which moved to Go, and what the
# shell after the merge does with it. Its command line is the shell's, as it was. Each case assembles a train of one car first, as train-assemble.sh does, and
# ends with settle.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="train depart"
# shellcheck source=assemble.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/assemble.bash"

MERGED=cccccccccccccccccccccccccccccccccccccccc
GREEN='[{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"},
  {"__typename": "StatusContext", "context": "lint", "state": "SUCCESS"}]'

# The state of the train, and one of its fields.
train_file() { printf '%s' "$TRAINS/o/app/runs/$(today | sed -E 's/^(....)(..)(..)$/\1\2\3/')-1/state.json"; }
field() { jq -r "$1" "$(train_file)"; }

# A train of car 300, assembled, with its review at its head and what GitHub says about its PR: open, at its head,
# its checks CHECKS (green by default), and merged once gh merged it. Deploying it is nothing: it only merges.
train() { # [SETTINGS-EDIT] [CHECKS]
  export HOPPER_POLL_SECONDS=0
  yard
  # A wait that the case didn't mean ends within a minute.
  settings ".tests = [[\"true\"]] | .deploy = {\"none\": true} | .ci.timeout_minutes = 1 | ${1:-.}"
  car_on 300 app/a.rb
  assemble o/app
  local head checks
  head="$(field .release.head)"
  review "$(field .review_id)" "$head"
  checks="$GREEN"
  [ $# -lt 2 ] || checks="$2"
  jq -nc --arg h "$head" --argjson c "$checks" '{data: {repository: {pullRequest: {number: 900, state: "OPEN", headRefOid: $h,
    commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {pageInfo: {hasNextPage: false}, nodes: $c}}}}]}}}}}' \
    >"$MOCK_GH_DIR/open.json" || exit
  jq -nc --arg m "$MERGED" '{data: {repository: {pullRequest: {number: 900, state: "MERGED", mergeCommit: {oid: $m}}}}}' \
    >"$MOCK_GH_DIR/merged.json"
  # shellcheck disable=SC2016 # for the mock's shell
  printf '%s\n' 'if [ -e "$MOCK_GH_DIR/merged" ]; then cat "$MOCK_GH_DIR/merged.json"; else cat "$MOCK_GH_DIR/open.json"; fi' \
    >"$MOCK_GH_DIR/HopperPullState.sh"
  # shellcheck disable=SC2016 # for the mock's shell
  printf '%s\n' '[ ! -e "$MOCK_GH_DIR/refuse" ] || { echo "not mergeable" >&2; exit 1; }' 'echo merged; : >"$MOCK_GH_DIR/merged"' \
    >"$MOCK_GH_DIR/pr-merge.sh"
  # After the merge, the checks of main at the merge commit: green.
  answer HopperCommitChecks "$(jq -nc --arg m "$MERGED" '{data: {repository: {object: {oid: $m, statusCheckRollup: {contexts: {
    totalCount: 2, pageInfo: {hasNextPage: false, endCursor: "x"}, nodes: [{name: "test"}, {name: "lint"}] | map({__typename: "CheckRun",
      name, status: "COMPLETED", conclusion: "SUCCESS", steps: {totalCount: 5},
      checkSuite: {app: {slug: "github-actions"}, workflowRun: {databaseId: 1, event: "push", workflow: {databaseId: 7}}}})}}}}}}')"
}

# settle, and what differs between any two runs: the rehearsal of the revert, whose parent is the release head with
# the assembly's random mark; the session's mark, as the two versions' environments name their own folders
# (SAME_HOPPER); and how many seconds a step of the report took.
settled() {
  settle
  local f top
  top="$(dirname "$HOME")"
  find "$top" -type f | while IFS= read -r f; do
    LC_ALL=C sed -E -e 's/\[(revert\/[0-9-]+) [0-9a-f]{7}\]/[\1 REHEARSAL]/' -e 's/"session":"[0-9]+"/"session":"SESSION"/' \
      -e 's/^(- [a-z-]+: )[0-9]+s \(from /\1Ns (from /' "$f" >"$top/.settle"
    cmp -s "$top/.settle" "$f" || { touch -r "$f" "$top/.stamp" && cat "$top/.settle" >"$f" && touch -r "$top/.stamp" "$f"; }
  done
  rm -f "$top/.settle" "$top/.stamp"
}

depart() {
  now
  hopper_run train depart o/app
}

case_merges() {
  train
  depart
  # Again: there is nothing more to do.
  depart
  settled
}

case_window_closed() {
  train '.windows.blackouts = [{"from": "2000-01-01T00:00", "to": "2099-01-01T00:00", "why": "closed"}]'
  depart
  settled
}

case_budget_spent() {
  train '.trains.per_day = 1'
  train_state o/app 20000101-1 "{\"status\": \"shipped\", \"merged_day\": \"$(day_in America/New_York)\"}"
  depart
  settled
}

case_not_enabled() {
  train
  rm "$TRAINS/o/app/enabled"
  depart
  settled
}

# The owner stopped departures: the gate refuses, and says why (codex's diff audit 1 of review hopper-hopper-345-2).
case_stopped() {
  train
  printf 'the owner is looking at a deploy\n2000-01-01T00:00:00Z\n' >"$TRAINS/o/app/stop"
  depart
  settled
}

case_car_moved() {
  train
  pushed car-300 more
  car 300 ".headRefOid = \"$(git -C seed rev-parse car-300)\" | .headRefName = \"car-300\" | .files.nodes[0].path = \"app/a.rb\""
  depart
  settled
}

case_push_refused() {
  train
  mkdir -p "$HOME/hooks"
  printf '#!/bin/sh\necho the hook says no >&2\nexit 1\n' >"$HOME/hooks/pre-push"
  chmod +x "$HOME/hooks/pre-push"
  git -C git/app-train config core.hooksPath "$HOME/hooks"
  depart
  depart # announced once
  settled
}

case_origin_unreachable() {
  train
  git -C git/app-train remote set-url origin "$HOME/nowhere.git"
  depart
  settled
}

case_no_review() {
  train
  rm -rf "$REVIEWS"
  depart
  settled
}

case_ci_failed() {
  train . '[{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "FAILURE"}]'
  depart
  settled
}

# The car's second train whose CI failed: it is bumped.
case_ci_failed_twice() {
  train . '[{"__typename": "StatusContext", "context": "lint", "state": "ERROR"}]'
  printf 'o/app#300 1\n' >"$TRAINS/o/app/failures"
  depart
  settled
  bump_texts
}

case_head_moved() {
  train
  jq '.data.repository.pullRequest.headRefOid = "elsewhere"' "$MOCK_GH_DIR/open.json" >"$MOCK_GH_DIR/moved.json"
  mv "$MOCK_GH_DIR/moved.json" "$MOCK_GH_DIR/open.json"
  depart
  settled
}

case_base_moved() {
  train
  on_main app/b.rb main
  depart
  settled
}

case_merge_refused() {
  train
  : >"$MOCK_GH_DIR/refuse"
  depart
  rm "$MOCK_GH_DIR/refuse"
  depart
  settled
}

# GitHub merged it, and depart was killed before it noted that.
case_merged_before_a_crash() {
  train
  jq '.phase = "merge"' "$(train_file)" >"$HOME/state.json" && mv "$HOME/state.json" "$(train_file)"
  : >"$MOCK_GH_DIR/merged"
  depart
  settled
}

# GitHub doesn't answer: before the gate, when depart looks for a merge before a crash, and before the merge.
case_github_down() {
  train
  jq '.phase = "merge"' "$(train_file)" >"$HOME/state.json" && mv "$HOME/state.json" "$(train_file)"
  rm "$MOCK_GH_DIR/HopperPullState.sh"
  answer_exit HopperPullState 1 'HTTP 502'
  depart
  jq '.phase = "gate"' "$(train_file)" >"$HOME/state.json" && mv "$HOME/state.json" "$(train_file)"
  rm "$MOCK_GH_DIR/HopperPullState.exit" "$MOCK_GH_DIR/HopperPullState.err"
  cp "$MOCK_GH_DIR/open.json" "$MOCK_GH_DIR/HopperPullState.out"
  now
  answer_exit HopperBranchHead 1 'HTTP 502'
  hopper_run train depart o/app
  settled
}
