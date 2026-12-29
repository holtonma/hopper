# shellcheck shell=bash
# hopper train depart, for scripts/same-output (#345, #346): up to the merge, and after it (the deploy, its checks,
# the rollback and the revert, recovering a failed train, merge-only checks). Its command line is the shell's, as it was. Each case assembles a train of one car first, as train-assemble.sh does, and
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
  name_merges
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

# ---- After the merge (#346)

# The commits of the train once main has them: the release branch, GitHub's merges and the revert, numbered as settle
# numbers the release commits before a merge. Each has the assembly's random mark in its history.
name_merges() {
  local edits=() n=0 c f top all
  [ -d origin/app.git ] || return 0
  for c in $(git -C origin/app.git rev-list --topo-order --reverse main --branches='release/*' --branches='revert/*' \
    --not "$(git -C seed rev-parse main)"); do
    n=$((n + 1))
    edits+=(-e "s/$c/MERGE-$n/g" -e "s/${c:0:7}/MERGE-$n/g")
  done
  rm -rf origin/merger
  [ ${#edits[@]} -gt 0 ] || return 0
  top="$(dirname "$HOME")"
  all="$(find "$top" -type f)"
  while IFS= read -r f; do
    LC_ALL=C sed "${edits[@]}" "$f" >"$top/.settle"
    cmp -s "$top/.settle" "$f" || { touch -r "$f" "$top/.stamp" && cat "$top/.settle" >"$f" && touch -r "$top/.stamp" "$f"; }
  done <<<"$all"
  rm -f "$top/.settle" "$top/.stamp"
}

# A train of car 300 that deploys: the deploy command writes the commit to site/version, which curl serves; site/health
# is the health URL's status. GitHub merges for real, into origin's main, and the revert PR is #901 on revert/ID.
deploying() { # [SETTINGS-EDIT] [CHECKS]
  train ".deploy = {command: [\"$HOME/bin/deploy\", \"{sha}\"], rollback: [\"$HOME/bin/rollback\", \"{sha}\"], timeout_minutes: 2,
    verify: {version_url: \"https://app.test/version\", health_url: \"https://app.test/health\", grace_minutes: 1}} | ${1:-.}" "${2:-$GREEN}"
  mkdir -p "$HOME/bin" "$HOME/site"
  git -C seed rev-parse main >"$HOME/site/version"
  # shellcheck disable=SC2016 # for the fakes' shell
  printf '#!/bin/bash\necho "$1" >>"$HOME/site/deploys"\n[ ! -e "$HOME/deploy-fails" ] || exit 1\necho "$1" >"$HOME/site/version"\n' >"$HOME/bin/deploy"
  # shellcheck disable=SC2016 # for the fakes' shell
  printf '#!/bin/bash\necho "$1" >>"$HOME/site/rollbacks"\n[ -e "$HOME/rollback-does-nothing" ] || echo "$1" >"$HOME/site/version"\n' >"$HOME/bin/rollback"
  cat >"$HOME/bin/curl" <<'SH'
#!/bin/bash
url="" w=""
while [ $# -gt 0 ]; do
  case "$1" in
    -w | -o | --max-time) [ "$1" != -w ] || w="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
code=200 body=page
case "$url" in
  */version) body="$(cat "$HOME/site/version")" ;;
  */health) code="$(cat "$HOME/site/health" 2>/dev/null || echo 200)"; body=ok ;;
esac
if [ -n "$w" ]; then printf '%s' "$code"; exit 0; fi
case "$code" in 2*) printf '%s' "$body" ;; *) exit 22 ;; esac
SH
  # Time passes only when hopper sleeps, as with train_depart.bats' fake_clock: real time would make the number of
  # looks differ between two runs.
  export HOPPER_POLL_SECONDS=30
  echo 0 >"$HOME/slept"
  /bin/date +%s >"$HOME/clock-start"
  # shellcheck disable=SC2016 # for the fakes' shell
  printf '%s\n' '#!/bin/bash' 'case "$1" in *.*) exec /bin/sleep "$1" ;; esac' \
    'echo $(($(cat "$HOME/slept") + $1)) >"$HOME/slept"' >"$HOME/bin/sleep"
  # shellcheck disable=SC2016 # for the fakes' shell
  printf '%s\n' '#!/bin/bash' '[ "$*" = +%s ] || exec /bin/date "$@"' \
    'echo $(($(cat "$HOME/clock-start") + $(cat "$HOME/slept")))' >"$HOME/bin/date"
  chmod +x "$HOME/bin/deploy" "$HOME/bin/rollback" "$HOME/bin/curl" "$HOME/bin/sleep" "$HOME/bin/date"
  export PATH="$HOME/bin:$PATH"
  field .release.branch >"$MOCK_GH_DIR/pr-900"
  # No workflow runs on GitHub: the deploy command is no workflow, and nothing else runs.
  # shellcheck disable=SC2016 # for the mock's shell
  {
    printf '%s\n' 'case "$*" in *actions/runs*) echo '"'"'{"total_count": 0, "workflow_runs": []}'"'"'; exit 0 ;; esac'
    cat "$MOCK_GH_DIR/api-rest.sh"
  } >"$MOCK_GH_DIR/api-rest.new" && mv "$MOCK_GH_DIR/api-rest.new" "$MOCK_GH_DIR/api-rest.sh"
  # shellcheck disable=SC2016 # for the mock's shell
  cat >"$MOCK_GH_DIR/pr-merge.sh" <<'SH'
n="$3" o="$HOME/origin/app.git" m="$HOME/origin/merger"
[ ! -e "$MOCK_GH_DIR/refuse-$n" ] || { echo "not mergeable" >&2; exit 1; }
b="$(cat "$MOCK_GH_DIR/pr-$n")"
[ -d "$m" ] || git clone -q "$o" "$m"
git -C "$m" fetch -q origin
git -C "$m" checkout -q -B main origin/main
git -C "$m" merge -q --no-ff -m "Merge pull request #$n from o/$b" "origin/$b" >/dev/null
git -C "$m" push -q origin main
git -C "$m" rev-parse HEAD >"$MOCK_GH_DIR/pr-$n.merged"
echo merged
SH
  # shellcheck disable=SC2016 # for the mock's shell
  cat >"$MOCK_GH_DIR/HopperPullState.sh" <<'SH'
for a in "$@"; do case "$a" in number=*) n="${a#number=}" ;; esac; done
if [ "$n" = 900 ]; then
  if [ -e "$MOCK_GH_DIR/pr-900.merged" ]; then
    jq -nc --arg m "$(cat "$MOCK_GH_DIR/pr-900.merged")" '{data: {repository: {pullRequest: {number: 900, state: "MERGED", mergeCommit: {oid: $m}}}}}'
  else cat "$MOCK_GH_DIR/open.json"; fi
  exit 0
fi
h="$(git -C "$HOME/origin/app.git" rev-parse "refs/heads/$(cat "$MOCK_GH_DIR/pr-901")")"
jq -nc --arg h "$h" --arg m "$(cat "$MOCK_GH_DIR/pr-901.merged" 2>/dev/null)" '{data: {repository: {pullRequest: {number: 901,
  state: (if $m == "" then "OPEN" else "MERGED" end), mergeCommit: (if $m == "" then null else {oid: $m} end), headRefOid: $h,
  commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {pageInfo: {hasNextPage: false}, nodes: [
    {__typename: "CheckRun", name: "test", status: "COMPLETED", conclusion: "SUCCESS"},
    {__typename: "StatusContext", context: "lint", state: "SUCCESS"}]}}}}]}}}}}'
SH
  # shellcheck disable=SC2016 # for the mock's shell
  cat >"$MOCK_GH_DIR/pr-create.sh" <<'SH'
while [ $# -gt 0 ]; do case "$1" in --head) head="$2"; shift 2 ;; *) shift ;; esac; done
case "$head" in
  release/*) cat >>"$HOME/pr-bodies"; echo https://github.com/o/app/pull/900 ;;
  *) [ ! -e "$MOCK_GH_DIR/no-revert-pr" ] || exit 1
     cat >>"$HOME/revert-bodies"; printf '%s\n' "$head" >"$MOCK_GH_DIR/pr-901"; echo https://github.com/o/app/pull/901 ;;
esac
SH
  # shellcheck disable=SC2016 # for the mock's shell
  cat >"$MOCK_GH_DIR/pr-list.sh" <<'SH'
while [ $# -gt 0 ]; do case "$1" in --head) head="$2"; shift 2 ;; *) shift ;; esac; done
[ "$(cat "$MOCK_GH_DIR/pr-901" 2>/dev/null)" = "$head" ] || { echo '[]'; exit 0; }
jq -nc --arg h "$(git -C "$HOME/origin/app.git" rev-parse "refs/heads/$head")" \
  --arg s "$([ -e "$MOCK_GH_DIR/pr-901.merged" ] && echo MERGED || echo OPEN)" \
  '[{number: 901, state: $s, url: "https://github.com/o/app/pull/901", headRefOid: $h, isCrossRepository: false}]'
SH
  # shellcheck disable=SC2016 # for the mock's shell
  printf '%s\n' 'echo "{\"data\": {\"repository\": {\"ref\": {\"target\": {\"oid\": \"$(git -C "$HOME/origin/app.git" rev-parse main)\"}}}}}"' \
    >"$MOCK_GH_DIR/HopperBranchHead.sh"
}

# depart, with main where origin has it.
departs() { # ARGS...
  github
  hopper_run train depart "$@" o/app
}

case_deploys() {
  deploying
  departs
  departs
  settled
}

case_verify_fails() {
  deploying
  echo 500 >"$HOME/site/health"
  departs
  departs
  settled
}

# The revert PR that GitHub won't merge waits for the owner; once it can be merged, --revert merges it.
case_revert_waits() {
  deploying
  echo 500 >"$HOME/site/health"
  : >"$MOCK_GH_DIR/refuse-901"
  departs
  departs --revert --train "$(field .id)"
  rm "$MOCK_GH_DIR/refuse-901"
  departs --revert --train "$(field .id)"
  departs --redeploy --train "$(field .id)"
  settled
}

# Production stays on the train, and no revert PR opens: revert-failed. A plain check, then the owner puts it back.
case_revert_failed() {
  deploying
  echo 500 >"$HOME/site/health"
  : >"$HOME/rollback-does-nothing"
  : >"$MOCK_GH_DIR/no-revert-pr"
  departs
  departs
  echo 200 >"$HOME/site/health"
  departs --redeploy --train "$(field .id)"
  rm "$TRAINS/o/app/stop"
  departs --redeploy --train "$(field .id)"
  settled
}

case_deploy_fails_twice() {
  deploying
  : >"$HOME/deploy-fails"
  departs
  settled
}

# A merge-only train whose checks on main are red is reverted.
case_merge_only_red() {
  deploying '.deploy = {"none": true}'
  answer HopperCommitChecks '{"data": {"repository": {"object": {"oid": "x", "statusCheckRollup": {"contexts": {
    "totalCount": 1, "pageInfo": {"hasNextPage": false, "endCursor": "x"}, "nodes": [{"__typename": "StatusContext",
    "context": "test", "state": "FAILURE"}]}}}}}}'
  departs
  departs --redeploy --train "$(field .id)"
  settled
}

# A merge-only train whose required check on main never started proves nothing: it stays open and departures stop.
# The owner then asks for the revert.
case_merge_only_unproven() {
  deploying '.deploy = {"none": true}'
  answer HopperCommitChecks '{"data": {"repository": {"object": {"oid": "x", "statusCheckRollup": {"contexts": {
    "totalCount": 2, "pageInfo": {"hasNextPage": false, "endCursor": "x"}, "nodes": [
      {"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "FAILURE", "steps": {"totalCount": 0},
        "checkSuite": {"app": {"slug": "github-actions"}, "workflowRun": {"databaseId": 1, "event": "push", "workflow": {"databaseId": 7}}}},
      {"__typename": "StatusContext", "context": "lint", "state": "SUCCESS"}]}}}}}}'
  departs
  departs --revert --train "$(field .id)"
  settled
}

# The board won't take the car back after the revert: it is left, and the next depart sends it back.
case_left_cars_returned() {
  deploying
  echo 500 >"$HOME/site/health"
  answer_exit HopperSetOption 1 'HTTP 502'
  departs
  rm "$MOCK_GH_DIR/HopperSetOption.exit" "$MOCK_GH_DIR/HopperSetOption.err"
  departs
  settled
}
