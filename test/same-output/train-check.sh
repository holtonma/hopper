# shellcheck shell=bash
# hopper train check, for scripts/same-output.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="train check"
# shellcheck source=gate.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/gate.bash"

both() { # [REPO]
  github
  hopper_run train check "${1:-o/app}" --json
  hopper_run train check "${1:-o/app}"
}
# One car with each JQ-EDIT on stdin.
each_car() {
  local edit
  while IFS= read -r edit; do
    no_cars
    car 300 "$edit"
    github
    hopper_run train check o/app --json
  done
}
# The two versions count the ready cars differently, on purpose.
forget_the_check() { rm -f "$TRAINS/o/app/last-check.json" "$XDG_STATE_HOME/hopper/events.jsonl"; }

case_arguments() {
  gate
  github
  hopper_run train check --x
  hopper_run train check o/app o/web
  hopper_run train check app
  hopper_run train check ''
  hopper_run train check --json
  hopper_run train check --json o/app --json
  both O/App
  answer_exit repo-view 1
  hopper_run train check
  no_git
}

case_ready() {
  gate
  both
  car 300
  both
  car 310 '.author.login = "dependabot[bot]" | .title = "Bump x from 1.2.3 to 1.3.0"'
  both
  # An item of the board that is the pull request itself.
  car 320 '.closingIssuesReferences.nodes = []'
  ITEMS="$(jq -c '. + [{id: "P320", ref: "o/app#320", kind: "pr", status: "In review"}]' <<<"$ITEMS")"
  review hopper-app-320 "$HEAD2"
  both
  no_git
}

case_reasons() {
  gate
  each_car <<'CASES'
.isDraft = true
.isCrossRepository = true
.mergeable = "CONFLICTING"
.mergeable = "UNKNOWN"
.files.totalCount = 101
.baseRefName = "other"
.closingIssuesReferences.nodes = []
.closingIssuesReferences.nodes[0].repository.nameWithOwner = "O/APP"
.commits.nodes[0].commit.statusCheckRollup = null
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes = []
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion = "FAILURE"
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0] |= (.conclusion = null | .status = "IN_PROGRESS")
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion = "SKIPPED"
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[1].state = "PENDING"
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[1].state = "ERROR"
.commits.nodes[0].commit.statusCheckRollup.contexts.nodes += [{__typename: "CheckRun", name: "test", conclusion: "CANCELLED", status: "COMPLETED"}, {__typename: "CheckRun", name: "z", conclusion: "TIMED_OUT", status: "COMPLETED"}]
.labels.nodes = [{name: "x"}, {name: "needs-owner"}]
.labels.nodes = [{name: "Needs-Owner"}]
.body = "see confirm_production here"
.closingIssuesReferences.nodes[0].body = "CONFIRM_PRODUCTION"
.author.login = "dependabot" | .title = "Bump x from 1.2 to 2.0"
.author.login = "app/dependabot" | .title = "Bump the group"
.author = null
.title = "Bump x from 1.2 to 2.0"
.title = "a \"quoted\" <title> é \\ and\ttab"
CASES
  no_git
}

case_paths() {
  gate
  settings '.exclusions.paths += ["docs/[a-c]*.md", "x?z", "[!a]only"]'
  each_car <<'CASES'
.files = {totalCount: 2, nodes: [{path: "app/auth/a/b.rb", changeType: "MODIFIED"}, {path: "app/auth", changeType: "ADDED"}]}
.files.nodes[0].path = ".hopper/conductor.json"
.files.nodes[0].path = ".claude/settings.json"
.files.nodes[0].path = ".github/workflows/ci.yml"
.files.nodes[0].path = ".github/CODEOWNERS"
.files.nodes[0].path = "CODEOWNERS"
.files.nodes[0].path = "docs/CODEOWNERS"
.files.nodes[0].path = "docs/b/c.md"
.files.nodes[0].path = "docs/d.md"
.files.nodes[0].path = "x/z"
.files.nodes[0].path = "aonly"
.files.nodes[0].path = "bonly"
.files.nodes[0].path = "a b/*.rb"
.files.nodes[0].path = "db/migrate/1.rb"
.files.nodes[0] = {path: "db/migrate/1.rb", changeType: "DELETED"}
CASES
  no_git
}

case_renames_and_migrations() {
  local f
  gate
  f="$MOCK_GH_DIR/renames"
  car 300 '.files = {totalCount: 2, nodes: [{path: "new.rb", changeType: "RENAMED"}, {path: "db/migrate/2.rb", changeType: "ADDED"}]}'
  answer pr-diff $'diff --git a/db/migrate/2.rb b/db/migrate/2.rb\n--- /dev/null\n+++ b/db/migrate/2.rb\n+add_column :a\n-drop x'
  echo '[{"filename": "new.rb", "status": "renamed", "previous_filename": "old.rb"}, {"filename": "x", "status": "added"}]' >"$f"
  both
  echo '[{"filename": "new.rb", "status": "renamed", "previous_filename": "app/auth/old.rb"}]' >"$f"
  both
  echo '[{"filename": "new.rb", "status": "renamed", "previous_filename": "db/migrate/1.rb"}]' >"$f"
  both
  echo '[]' >"$f"
  both
  echo 'gh: no' >"$f.fails"
  both
  rm "$f.fails"
  echo '[{"filename": "new.rb", "status": "renamed", "previous_filename": "old.rb"}]' >"$f"
  answer pr-diff $'+++ b/other.rb\n+drop x\n+++ b/db/migrate/2.rb\n+Drop table\n+  remove_column :x, rename_column\n+++ /dev/null\n+drop y'
  both
  answer_exit pr-diff 1 'gh: no diff'
  both
  no_git
}

case_items() {
  gate
  car 300
  car 310 '.closingIssuesReferences.nodes += [{number: 301, body: "", repository: {nameWithOwner: "o/app"}}]'
  both
  local status
  for status in Todo 'In Progress' Waiting 'Needs you' Done 'in REVIEW'; do
    ITEMS="$(jq -c --arg s "$status" '.[0].status = $s' <<<"$ITEMS")"
    both
  done
  ITEMS="$(jq -c 'del(.[0].status)' <<<"$ITEMS")"
  both
  no_git
}

case_reviews() {
  local id=hopper-app-301 edit audit round
  gate
  car 300
  rm -r "${REVIEWS:?}/$id"
  both
  mkdir "$REVIEWS/$id"
  both
  while IFS='^' read -r audit round; do
    review "$id" "$HEAD2" "$audit" "$round"
    both
  done <<CASES
.^.verdict = "HOLD"
.^.verdict = null
.^.outcome = "timeout" | .verdict = null
.verdict = "HOLD"^.
.outcome = "failed" | .verdict = null^.
.plan_sha = "P2"^.
del(.plan_sha)^del(.plan_sha)
.dirty = true^.
del(.dirty)^.
.head = "$HEAD1"^.
del(.head)^.
del(.base_commit)^.
.base_commit = "$HEAD1"^.
.base_commit = "1111111111111111111111111111111111111111"^.
CASES
  review "$id" "$HEAD2"
  echo '{' >"$REVIEWS/$id/round-2.status.json"
  both
  echo '{"outcome": "ok", "verdict": "SHIP", "plan_sha": "P1"}' >"$REVIEWS/$id/round-10.status.json"
  echo nope >"$REVIEWS/$id/diff-3.status.json"
  both
  rm "$REVIEWS/$id/diff-3.status.json"
  for edit in '{' '' '[]' '{}' '{"repo": "/gone"}' "{\"repo\": \"$HOME/git/app\"}" "{\"repo\": \"$HOME/seed\"}"; do
    printf '%s' "$edit" >"$REVIEWS/$id/run.json"
    both
  done
  rm "$REVIEWS/$id/run.json"
  review "$id" "$HEAD1"
  review "$id-4" "$HEAD2" # a later review counts
  both
  rm -r "${REVIEWS:?}/$id-4"
  CARS="$(jq -c '.[0].headRefOid = "2222222222222222222222222222222222222222" | .[0].commits.nodes[0].commit.oid = .[0].headRefOid' <<<"$CARS")"
  review "$id" 2222222222222222222222222222222222222222 # that git doesn't have
  both
  no_git
}

case_checkouts() {
  gate
  car 300
  CARS="$(jq -c '.[0].headRefName = "gone"' <<<"$CARS")" # it can't be fetched, and what is here is used
  both
  CARS="$(jq -c '.[0].headRefName = "fix"' <<<"$CARS")"
  write_config owner=o project=1 "root=$HOME/none"
  both
  write_config owner=o project=1 "checkout.o/app=$HOME/none"
  both
  no_git
}

case_merge_rules() {
  local rule='.trains.merge_rules = {"db/schema.rb": "rails-schema"}' side
  gate
  schema() { printf 'ActiveRecord::Schema[8.0].define(version: %s) do\n%s  a\n  b\n  c\n  d\n%send\n' "$1" "$2" "$3"; }
  mkdir -p seed/db
  git -C seed switch -q main
  schema 2026_01_01_000001 '' '' >seed/db/schema.rb
  save seed base
  BASE="$(git -C seed rev-parse main)"
  for side in ours theirs other; do
    git -C seed switch -q -c "$side" main
    case "$side" in
      ours) schema 2026_01_01_000002 $'  z\n' '' ;;
      theirs) schema 2026_01_01_000003 '' $'  e\n' ;;
      other) schema 2026_01_01_000003 $'  y\n' '' ;;
    esac >seed/db/schema.rb
    save seed "file-$side"
  done
  git -C seed push -q "$HOME/origin/app.git" +ours:main theirs other
  for side in theirs other; do
    no_cars
    HEAD2="$(git -C seed rev-parse "$side")"
    car 300 ".headRefName = \"$side\" | .mergeable = \"CONFLICTING\""
    settings .
    both
    settings "$rule"
    both
  done
  no_git
}

case_switches_and_settings() {
  gate
  car 300
  printf 'enough\n2026-12-01T00:00:00Z\n' >"$TRAINS/o/app/stop"
  both
  printf 'all of them\n2026-12-01T00:00:00Z\n' >"$TRAINS/stop-all"
  both
  rm "$TRAINS/o/app/stop"
  both
  rm "$TRAINS/stop-all" "$TRAINS/o/app/enabled"
  both
  rm -r "$TRAINS/o/app"
  both
  repo_folder o/app
  echo old >"$TRAINS/o/app/block"
  settings '.version = 2 | del(.tests)'
  both
  echo '{' >"$MOCK_GH_DIR/settings"
  both
  settings '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2098-01-01T00:00", "why": "a long one"}]'
  both
  echo 'gh: Not Found (HTTP 404)' >"$MOCK_GH_DIR/settings.fails"
  both
  echo 'gh: no' >"$MOCK_GH_DIR/settings.fails"
  both
  no_git
}

case_protection() {
  gate
  car 300
  rules test
  both
  rules other
  both
  echo '{"protection": {"enabled": true, "required_status_checks": {"enforcement_level": "everyone", "contexts": ["test"], "checks": [{"context": "lint"}]}}}' >"$MOCK_GH_DIR/classic"
  both
  echo '{}' >"$MOCK_GH_DIR/rules"
  both
  echo '{}' >"$MOCK_GH_DIR/classic"
  both
  echo 'gh: no' >"$MOCK_GH_DIR/rules.fails"
  both
  no_git
}

case_github_fails() {
  gate
  car 300
  github
  answer_exit HopperCars 1 'gh: no'
  hopper_run train check o/app
  rm "$MOCK_GH_DIR/HopperCars.exit" "$MOCK_GH_DIR/HopperCars.err"
  answer HopperCars '{"data": {"repository": {"defaultBranchRef": null, "pullRequests": {"nodes": []}}}}'
  hopper_run train check o/app
  github
  answer_exit HopperProject 1 'gh: no'
  hopper_run train check o/app
  rm "$MOCK_GH_DIR/HopperProject.exit" "$MOCK_GH_DIR/HopperProject.err"
  write_config owner=o
  hopper_run train check o/app
  no_git
}

# The history of main: COMMITS as "OID PARENT CHECK...", a check as NAME, NAME:RESULT or NAME:RESULT:EVENT.
history_is() { # HAS-NEXT COMMITS...
  local next="$1"
  shift
  # Each page has a cursor of its own.
  # shellcheck disable=SC2016 # for the script to expand
  echo 'case "$*" in *after=cc*) c=ccc ;; *after=c*) c=cc ;; *) c=c ;; esac
    sed "s/CURSOR/$c/" "$MOCK_GH_DIR/history"' >"$MOCK_GH_DIR/HopperBranchChecks.sh"
  jq -nc --argjson next "$next" '{data: {repository: {defaultBranchRef: {target: {history: {
    pageInfo: {hasNextPage: $next, endCursor: "CURSOR"}, nodes: [$ARGS.positional[] | split(" ") | {oid: .[0], parents: {nodes: [{oid: .[1]}]},
      statusCheckRollup: {contexts: {totalCount: (.[2:] | length), pageInfo: {hasNextPage: false, endCursor: null}, nodes: [.[2:][] | split(":")
        | {__typename: "CheckRun", name: .[0], status: (if .[1] == "RUNS" then "IN_PROGRESS" else "COMPLETED" end),
           conclusion: (if .[1] == "RUNS" then null else .[1] // "SUCCESS" end),
           checkSuite: {app: {slug: "github-actions"}, workflowRun: {databaseId: 1, event: (.[2] // "push"), workflow: {databaseId: 1}}}}]}}}]}}}}}}' --args "$@" >"$MOCK_GH_DIR/history"
}

case_merge_only() {
  gate
  settings '.deploy = {none: true}'
  car 300
  history_is false 'c2 c1 test lint' 'c1 c0 test'
  both
  history_is false 'c2 c1 test' 'c1 c0 lint:SKIPPED'
  both
  history_is false 'c2 c1 test lint:SUCCESS:pull_request'
  both
  history_is false 'c2 c1 test:RUNS'
  both
  history_is true 'c2 c0 test'
  both
  history_is true 'c5 c4 test' 'c4 c3' 'c3 c2' 'c2 c1' 'c1 c0'
  both
  echo 'echo "gh: no" >&2; exit 1' >"$MOCK_GH_DIR/HopperBranchChecks.sh"
  both
  no_git
}

# The results are of another commit than the head (#99).
case_older_head() {
  gate
  car 300 ".commits.nodes[0].commit.oid = \"$HEAD1\""
  github
  hopper_run train check o/app
  differs stdout 'o/app: ok to depart; 1 of 1 cars ready
ready      o/app#300 (closes o/app#301)  PR 300' "o/app: ok to depart; 0 of 1 cars ready
not ready  o/app#300 (closes o/app#301)  PR 300: GitHub hasn't caught up with its head yet, so its CI isn't known" \
    "green CI of an older commit doesn't count"
  differs code 0 3 "the car isn't ready"
  forget_the_check
  no_git
}

# GitHub gives its answer and an error: not all of the board.
case_partial_board() {
  gate
  github
  answer HopperProject "$(jq -c '. + {errors: [{message: "Something went wrong"}]}' "$MOCK_GH_DIR/HopperProject.out")"
  hopper_run train check o/app
  differs stdout 'o/app: ok to depart; 0 of 0 cars ready' '' 'a board that may lack items is refused'
  differs stderr '' "hopper: can't read all of project 1 of o: Something went wrong. Try again, or check: hopper doctor" 'it says so'
  differs code 3 1 'it stops'
  forget_the_check
  rm -f "$TRAINS/o/app/settings.json" "$MOCK_GH_LOG" "$MOCK_GH_DIR"/.count.* # it stops, so it asks less
  no_git
}

# GitHub names fewer files than it counts.
case_files_missing() {
  gate
  car 300 '.files.totalCount = 2'
  github
  hopper_run train check o/app
  differs stdout 'o/app: ok to depart; 1 of 1 cars ready
ready      o/app#300 (closes o/app#301)  PR 300' "o/app: ok to depart; 0 of 1 cars ready
not ready  o/app#300 (closes o/app#301)  PR 300: couldn't read its file names" "a file that isn't named could be an excluded one"
  differs code 0 3 "the car isn't ready"
  forget_the_check
  no_git
}
