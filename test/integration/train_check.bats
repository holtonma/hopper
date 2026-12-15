#!/usr/bin/env bats
# Each test edits its own copy of CARS.
# shellcheck disable=SC2030,SC2031
# hopper train check: the departure gate. A real checkout of o/app (main, plus PR branches),
# rex-pair review records in a temp plans folder, and the mock gh for GitHub.

load '../helpers'
bats_require_minimum_version 1.5.0

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1 "checkout.o/app=$HOME/git/app"
  export XDG_STATE_HOME="$HOME/state"
  export REX_PAIR_PLANS="$HOME/plans"
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  unset GIT_SSH_COMMAND
  STATE="$XDG_STATE_HOME/hopper/trains"
  mkdir -p "$STATE/o/app"
  printf 'main\n' >"$STATE/o/app/enabled"
  printf 'bin/deploy\n' >"$STATE/o/app/block"
  mkgit
  # Always inside the window: every day, all day.
  settings '.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]'
  CARS='[]'
}

# A bare origin and a checkout. main has BASE; branch fix-215 adds HEAD215 on top; branch
# mid has MID then HEADMID (for the "audit started mid-branch" case).
mkgit() {
  local o="$HOME/origin.git" w="$HOME/seed"
  git init -q --bare -b main "$o"
  git init -q -b main "$w"
  git -C "$w" commit -q --allow-empty -m base
  BASE="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" push -q "$o" main
  git -C "$w" switch -q -c fix-215
  git -C "$w" commit -q --allow-empty -m fix
  HEAD215="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" push -q "$o" fix-215
  git -C "$w" switch -q -c dep-250 main
  git -C "$w" commit -q --allow-empty -m bump
  HEAD250="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" push -q "$o" dep-250
  git -C "$w" switch -q -c mid main
  git -C "$w" commit -q --allow-empty -m one
  MID="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" commit -q --allow-empty -m two
  HEADMID="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" push -q "$o" mid
  git clone -q "$o" "$HOME/git/app"
  git -C "$HOME/git/app" remote set-url origin git@github.com:o/app.git
  git -C "$HOME/git/app" config url."$o".insteadOf git@github.com:o/app.git
}

settings() { # JQ-EDIT on the example
  answer api-rest "$(jq -c "$1" "$EXAMPLE")"
}

# A rex-pair run for review ID ID: plan round VERDICT, diff audit DIFF-VERDICT of HEAD,
# with optional extra jq edits to the diff status.
review() { # ID ROUND-VERDICT DIFF-VERDICT HEAD [DIFF-EDIT] [REPO-DIR]
  local d="$REX_PAIR_PLANS/rex-pair-reviews/abc/runs/$1"
  mkdir -p "$d"
  jq -n --arg r "${6:-$HOME/git/app}" '{plan: "p.md", repo: $r}' >"$d/run.json"
  jq -n --arg v "$2" '{round: 1, outcome: "ok", verdict: $v, plan_sha: "P1"}' >"$d/round-1.status.json"
  jq -n --arg v "$3" --arg h "$4" --arg b "$BASE" \
    '{round: 1, kind: "diff", outcome: "ok", verdict: $v, head: $h, dirty: false, base_commit: $b, plan_sha: "P1"}' |
    jq "${5:-.}" >"$d/diff-1.status.json"
}

# Add a PR to CARS. Defaults: open, mergeable, CI test+lint green, no files.
car() { # NUMBER HEAD BRANCH [JQ-EDIT]
  CARS="$(jq -c --argjson n "$1" --arg h "$2" --arg b "$3" '. + [{
    number: $n, title: "PR \($n)", url: "https://github.com/o/app/pull/\($n)",
    isDraft: false, mergeable: "MERGEABLE", headRefOid: $h, headRefName: $b, baseRefName: "main",
    isCrossRepository: false, body: "", author: {login: "o"}, labels: {nodes: []},
    closingIssuesReferences: {nodes: []}, files: {totalCount: 1, nodes: [{path: "app/x.rb", changeType: "MODIFIED"}]},
    commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {nodes: [
      {__typename: "CheckRun", name: "test", conclusion: "SUCCESS", status: "COMPLETED"},
      {__typename: "CheckRun", name: "lint", conclusion: "SUCCESS", status: "COMPLETED"}]}}}}]}
  }]' <<<"$CARS")"
  [ -z "${4:-}" ] || CARS="$(jq -c "(.[] | select(.number == $1)) |= ($4)" <<<"$CARS")"
}

closes() { printf '.closingIssuesReferences.nodes = [{number: %s, body: "%s", repository: {nameWithOwner: "o/app"}}]' "$1" "${2:-}"; }

check() {
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  run --separate-stderr "$HOPPER" train check o/app --json
}

reasons() { jq -r --arg pr "$1" '.cars[] | select(.pr == $pr) | .reasons | join("; ")' <<<"$output"; }

# The standard ready pair: issue #215 (PR #300) and Dependabot PR #250, both In review.
ready_pair() {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"},
    {"id": "P250", "ref": "o/app#250", "kind": "pr", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  review hopper-app-250 SHIP SHIP "$HEAD250"
  car 300 "$HEAD215" fix-215 "$(closes 215)"
  car 250 "$HEAD250" dep-250 '.author.login = "dependabot" | .title = "Bump rails from 7.1.2 to 7.1.3"'
}

@test "check: two ready cars, an issue car and a Dependabot car" {
  ready_pair
  check
  assert_success
  assert_equal "$(jq -c '[.ok, .ready, .default_branch]' <<<"$output")" '[true,2,"main"]'
  assert_equal "$(jq -c '[.cars[] | [.pr, .kind, .item, .review, .ready]]' <<<"$output")" \
    '[["o/app#300","issue","o/app#215","hopper-app-215",true],["o/app#250","dependabot","o/app#250","hopper-app-250",true]]'
  grep -qx 'arg=repos/o/app/contents/.hopper/conductor.json?ref=main' "$MOCK_GH_LOG"
  run "$HOPPER" train check o/app
  assert_line 'o/app: ok to depart; 2 of 2 cars ready'
  assert_line --partial 'ready      o/app#300 (closes o/app#215)  PR 300'
}

@test "check: a removed lane worktree doesn't matter; the main checkout is used" {
  ready_pair
  review hopper-app-215 SHIP SHIP "$HEAD215" . "$HOME/gone-worktree"
  check
  assert_success
  assert_equal "$(jq -r .ready <<<"$output")" 2
}

@test "check: no local checkout of the repo means not ready" {
  ready_pair
  write_config owner=o project=1 root="$HOME/nowhere"
  check
  assert_failure 3
  [[ "$(reasons o/app#300)" == *"no local checkout of o/app"* ]]
  assert_equal "$(jq -c .problems <<<"$output")" '[]'
}

@test "check: a checkout that couldn't be looked for is a problem, not a missing one (#95)" {
  ready_pair
  write_config owner=o project=1 "checkout.o/app=$HOME/gone"
  check
  assert_failure 1
  assert_equal "$(jq -c '[.ok, .ready, .problems]' <<<"$output")" \
    "[false,0,[\"couldn't look for the local checkout; hopper where o/app says why\"]]"
  [[ "$(reasons o/app#300)" == "review: couldn't look for the local checkout"* ]] || false
  [[ "$stderr" == *"the checkout set for o/app in "*" doesn't exist: $HOME/gone"* ]] || false
}

@test "check: each problem with the review records is its own reason" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  car 300 "$HEAD215" fix-215 "$(closes 215)"
  local why
  while IFS='|' read -r rv dv head edit want; do
    rm -rf "$REX_PAIR_PLANS"
    case "$head" in BASE) head="$BASE" ;; *) head="$HEAD215" ;; esac
    review hopper-app-215 "$rv" "$dv" "$head" "$edit"
    check
    assert_failure 3
    why="$(reasons o/app#300)"
    [[ "$why" == *"$want"* ]] || {
      printf 'want %s, got %s\n' "$want" "$why"
      return 1
    }
  done <<'CASES'
SHIP|SHIP|BASE|.|diff audit was of
SHIP|SHIP|HEAD215|.dirty = true|diff audit ran on uncommitted changes
HOLD|SHIP|HEAD215|.|plan review is HOLD
SHIP|HOLD|HEAD215|.|diff audit is HOLD
SHIP|SHIP|HEAD215|.plan_sha = "P2"|the plan changed after its review
SHIP|SHIP|HEAD215|.base_commit = "0000000000000000000000000000000000000000"|after the PR's base
CASES
  rm -rf "$REX_PAIR_PLANS"
  check
  [[ "$(reasons o/app#300)" == *"no rex-pair review found for hopper-app-215"* ]]
}

@test "check: an audit that started mid-branch doesn't cover the whole PR" {
  with_project '[{"id": "I7", "ref": "o/app#7", "status": "In review"}]'
  car 301 "$HEADMID" mid "$(closes 7)"
  review hopper-app-7 SHIP SHIP "$HEADMID" ".base_commit = \"$MID\""
  check
  assert_failure 3
  [[ "$(reasons o/app#301)" == *"diff audit started at ${MID:0:7}, after the PR's base"* ]]
}

@test "check: a review from a checkout of another repo doesn't count" {
  ready_pair
  git init -q "$HOME/git/fork"
  git -C "$HOME/git/fork" remote add origin git@github.com:x/app.git
  review hopper-app-215 SHIP SHIP "$HEAD215" . "$HOME/git/fork"
  check
  [[ "$(reasons o/app#300)" == *"review ran in a checkout of another repo"* ]]
}

@test "check: CI, mergeability and size" {
  ready_pair
  local c='.commits.nodes[0].commit.statusCheckRollup.contexts.nodes'
  while IFS='^' read -r edit want; do
    CARS="$(jq -c '.[1:]' <<<"$CARS")" # keep only #250, rebuilt below
    car 300 "$HEAD215" fix-215 "$(closes 215) | $edit"
    check
    [[ "$(reasons o/app#300)" == *"$want"* ]] || {
      printf 'edit %s: want %s, got %s\n' "$edit" "$want" "$(reasons o/app#300)"
      return 1
    }
    CARS="$(jq -c 'map(select(.number != 300))' <<<"$CARS")"
    car 300 "$HEAD215" fix-215 "$(closes 215)"
    CARS="$(jq -c 'sort_by(.number) | reverse' <<<"$CARS")"
  done <<CASES
${c}[0].conclusion = "FAILURE"^CI: test failure
${c} |= map(select(.name != "lint"))^CI: lint has not run
${c}[1].conclusion = "SKIPPED"^CI: lint is skipped
${c}[0].conclusion = "STARTUP_FAILURE"^CI: test startup_failure
${c}[0].status = "IN_PROGRESS"^CI: test is pending
${c} += [{__typename: "StatusContext", context: "deploy-preview", state: "ERROR"}]^CI: deploy-preview error
.mergeable = "CONFLICTING"^conflicts with the default branch
.mergeable = "UNKNOWN"^GitHub is still checking
.files.totalCount = 101^too many files to check
.isDraft = true^draft
.isCrossRepository = true^from a fork
CASES
}

@test "check: a conflict that the repo's merge rules solve doesn't hold a car back (#66)" {
  local w="$HOME/seed" rules='.trains.merge_rules = {"db/schema.rb": "rails-schema"}' open
  needs_merge_tree
  open='.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]'
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  adds() { # BRANCH FILE TEXT: a commit on it, pushed
    git -C "$w" switch -q "$1"
    printf '%s\n' "$3" >>"$w/$2"
    git -C "$w" add -A
    git -C "$w" commit -q -m "$1"
    git -C "$w" push -q -f "$HOME/origin.git" "$1"
  }
  version() { # BRANCH N: that schema version on it, pushed
    git -C "$w" switch -q "$1"
    mkdir -p "$w/db"
    printf '%s\n' "ActiveRecord::Schema[7.1].define(version: $2) do" end >"$w/db/schema.rb"
    git -C "$w" add -A
    git -C "$w" commit -q -m "$1"
    git -C "$w" push -q -f "$HOME/origin.git" "$1"
  }
  conflicted() { # check PR 300 at fix-215's head
    local h
    h="$(git -C "$w" rev-parse fix-215)"
    review hopper-app-215 SHIP SHIP "$h"
    CARS='[]'
    car 300 "$h" fix-215 "$(closes 215) | .mergeable = \"CONFLICTING\""
    check
  }
  version main 1
  adds main a.txt a
  git -C "$w" switch -q -C fix-215 main
  version fix-215 3
  # GitHub and the checkout disagree: main has no new version yet.
  settings "$open | $rules"
  conflicted
  assert_equal "$(reasons o/app#300)" 'conflicts with the default branch'
  version main 2
  conflicted
  assert_success
  assert_equal "$(jq -c '[.ready, .cars[0].reasons]' <<<"$output")" '[1,[]]'
  settings "$open"
  conflicted
  assert_equal "$(reasons o/app#300)" 'conflicts with the default branch'
  # A conflict in another file too.
  settings "$open | $rules"
  adds main a.txt main
  adds fix-215 a.txt car
  conflicted
  assert_equal "$(reasons o/app#300)" 'conflicts with the default branch'
}

@test "check: exclusions park a car" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  while IFS='|' read -r edit want; do
    CARS='[]'
    car 300 "$HEAD215" fix-215 "$(closes 215 'Deploy note: CONFIRM_PRODUCTION after') | $edit"
    check
    [[ "$(reasons o/app#300)" == *"$want"* ]] || {
      printf 'edit %s: want %s, got %s\n' "$edit" "$want" "$(reasons o/app#300)"
      return 1
    }
  done <<'CASES'
.files.nodes = [{path: "app/auth/session.rb", changeType: "MODIFIED"}]|touches app/auth/session.rb
.files.nodes = [{path: ".claude/settings.json", changeType: "MODIFIED"}]|touches .claude/settings.json
.files.nodes = [{path: ".github/workflows/test.yml", changeType: "MODIFIED"}]|touches .github/workflows/test.yml
.files.nodes = [{path: ".hopper/conductor.json", changeType: "MODIFIED"}]|touches .hopper/conductor.json
.labels.nodes = [{name: "needs-owner"}]|label needs-owner
.|marker CONFIRM_PRODUCTION
.files.nodes = [{path: "db/migrate/001_init.rb", changeType: "MODIFIED"}]|changes an existing migration db/migrate/001_init.rb
CASES
}

@test "check: an excluded car is only listed: no writes, and the same JSON as before (#32)" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215 'CONFIRM_PRODUCTION') | .files.nodes = [{path: \"app/auth/session.rb\", changeType: \"MODIFIED\"}]"
  : >"$MOCK_GH_LOG"
  check
  assert_failure 3
  assert_equal "$(jq -c '.cars[0] | [.reasons, has("exclusions")]' <<<"$output")" \
    '[["marker CONFIRM_PRODUCTION","touches app/auth/session.rb"],false]'
  run ! grep -qE '^arg=(query=HopperSet.*|comment)$' "$MOCK_GH_LOG"
}

@test "check: a rename out of an excluded folder is caught by its old name" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215) | .files.nodes = [{path: \"docs/x.json\", changeType: \"RENAMED\"}]"
  answer api-rest.2 '[{"filename": "docs/x.json", "status": "renamed", "previous_filename": ".claude/settings.json"}]'
  check
  [[ "$(reasons o/app#300)" == *"touches .claude/settings.json"* ]]
}

@test "check: a renamed file whose old name GitHub leaves out keeps the car back (audit 2, #137)" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215) | .files.nodes = [{path: \"a.txt\", changeType: \"RENAMED\"}, {path: \"b.txt\", changeType: \"RENAMED\"}]"
  local a='{"filename": "a.txt", "status": "renamed", "previous_filename": "old-a.txt"}'
  local b='{"filename": "b.txt", "status": "renamed"}' files
  # No files, one of the two, no old name, an empty old name.
  for files in '[]' "[$a]" "[$a, $b]" "[$a, $(jq -c '.previous_filename = ""' <<<"$b")]"; do
    answer api-rest.2 "$files"
    rm -f "$MOCK_GH_DIR/.count.api-rest"
    check
    assert_failure 3
    [[ "$(reasons o/app#300)" == *"couldn't read the old name of b.txt"* ]]
    if [ "$files" = '[]' ]; then
      [[ "$(reasons o/app#300)" == *"couldn't read the old name of a.txt"* ]]
    else
      [[ "$(reasons o/app#300)" != *"old name of a.txt"* ]]
    fi
  done
  answer api-rest.2 "[$a, $(jq -c '.previous_filename = "old-b.txt"' <<<"$b")]"
  rm -f "$MOCK_GH_DIR/.count.api-rest"
  check
  assert_success
}

# GitHub's list of COUNT renamed files, DIR/N.txt each, whose names are LENGTH characters longer.
renamed_files() { # COUNT LENGTH DIR
  jq -nc --argjson n "$1" --argjson l "$2" --arg d "$3" '("x" * $l) as $x
    | [range($n) | {filename: "\($d)/\(.)\($x).txt", status: "renamed", previous_filename: "old/\(.)\($x).txt"}]'
}

# Make PR 250 a PR of COUNT renamed files, as GitHub's two lists (the first 100 of them, all of them).
renames_250() { # COUNT LENGTH [DIR]
  local all
  all="$(renamed_files "$1" "$2" "${3:-new}")"
  CARS="$(printf '%s\n' "$CARS" "$all" | jq -cn 'input as $cars | input as $all | $cars
    | (.[] | select(.number == 250) | .files) = {totalCount: ($all | length),
        nodes: [$all[:100][] | {path: .filename, changeType: "RENAMED"}]}')"
  answer api-rest.2 "$all"
  rm -f "$MOCK_GH_DIR/.count.api-rest"
}

@test "check: a PR with 3,000 renames isn't a car, and doesn't cost the others theirs (train bump, #137)" {
  ready_pair
  renames_250 3000 400
  check
  assert_success
  assert_equal "$(jq -c '[.ready, [.cars[] | [.pr, .ready]]]' <<<"$output")" '[1,[["o/app#300",true],["o/app#250",false]]]'
  assert_equal "$(reasons o/app#250)" 'too many files to check (over 100)'
  assert_equal "$(jq -c '.cars[0] | keys' <<<"$output")" "$(jq -c '.cars[1] | keys' <<<"$output")"
  assert_equal "$(jq '.cars[0] | has("file_count")' <<<"$output")" false
  run ! grep -q 'pulls/250/files' "$MOCK_GH_LOG"
}

@test "check: file names too long for one argument keep only their own car back (train bump, #137)" {
  ready_pair
  renames_250 100 6000
  check
  assert_success
  assert_equal "$(jq -c '[.ready, [.cars[] | [.pr, .ready]]]' <<<"$output")" '[1,[["o/app#300",true],["o/app#250",false]]]'
  assert_equal "$(reasons o/app#250)" 'its file names are too long to check (over 100 KB)'
  # With every old name missing, and every file excluded, the reasons are as long.
  renames_250 100 6000 .github/workflows
  answer api-rest.2 '[]'
  check
  assert_success
  assert_equal "$(jq -c '[.ready, (.cars | length)]' <<<"$output")" '[1,2]'
  assert_equal "$(jq -c '[.cars[1].reasons[] | split(" ")[0]] | group_by(.) | map([.[0], length])' <<<"$output")" \
    "$(jq -nc '[["couldn\u0027t", 100], ["its", 1], ["touches", 100]]')"
  # Status and the map read the record of the check, which is as long.
  [ "$(wc -c <"$STATE/o/app/last-check.json")" -gt 1200000 ] || false
  run --separate-stderr "$HOPPER" train status o/app --json
  assert_success
  assert_equal "$(jq -c '.[0] | [.ready, .checked_at > 0]' <<<"$output")" '[1,true]'
  run --separate-stderr "$HOPPER" map --json
  assert_success
  assert_equal "$(jq -c '.repos[0].platform | [(.ready | length), [.parked[].reasons | length]]' <<<"$output")" '[1,[201]]'
}

@test "check: a list of renames that can't be read keeps only its own car back (train bump, #137)" {
  ready_pair
  renames_250 1 1
  printf '{"path": "new' >"$MOCK_GH_DIR/api-rest.2.raw" # cut off in the middle
  check
  assert_success
  assert_equal "$(jq -c '[.cars[] | [.pr, .ready]]' <<<"$output")" '[["o/app#300",true],["o/app#250",false]]'
  assert_equal "$(reasons o/app#250)" "couldn't read the renamed files"
}

@test "check: a renamed file named only a newline can't hide that its old name is missing (audit, #137)" {
  ready_pair
  CARS="$(jq -c '(.[] | select(.number == 250) | .files.nodes) = [{path: "\n", changeType: "RENAMED"}]' <<<"$CARS")"
  answer api-rest.2 '[{"filename": "\n", "status": "renamed"}]'
  check
  assert_success
  assert_equal "$(jq -c '[.cars[] | .reasons]' <<<"$output")" '[[],["couldn'"'"'t read the old name of \n"]]'
}

@test "check: a new migration is fine unless its added lines hold a forbidden word" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215) | .files.nodes = [{path: \"db/migrate/002_add.rb\", changeType: \"ADDED\"}]"
  answer pr-diff 'diff --git a/db/migrate/002_add.rb b/db/migrate/002_add.rb
--- /dev/null
+++ b/db/migrate/002_add.rb
@@ -0,0 +1,2 @@
+add_column :users, :nick, :string
+# a comment'
  check
  assert_success
  answer pr-diff 'diff --git a/db/migrate/002_add.rb b/db/migrate/002_add.rb
--- /dev/null
+++ b/db/migrate/002_add.rb
@@ -0,0 +1,1 @@
+execute "DROP TABLE old_users"'
  check
  assert_failure 3
  [[ "$(reasons o/app#300)" == *"migration db/migrate/002_add.rb adds drop "* ]]
}

# PR 300 adds a migration with LINE, after another file with over 200 KB of added lines.
big_migration() { # LINE
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215) | .files.nodes = [{path: \"app/x.rb\", changeType: \"MODIFIED\"},
    {path: \"db/migrate/002_add.rb\", changeType: \"ADDED\"}]"
  answer pr-diff "$(
    printf '%s\n' 'diff --git a/app/x.rb b/app/x.rb' '--- a/app/x.rb' '+++ b/app/x.rb' '@@ -0,0 +1,4000 @@'
    jq -nr 'range(4000) | "+line \(.) \("x" * 50)"'
    printf '%s\n' 'diff --git a/db/migrate/002_add.rb b/db/migrate/002_add.rb' '--- /dev/null' \
      '+++ b/db/migrate/002_add.rb' '@@ -0,0 +1,1 @@' "+$1"
  )"
  [ "$(wc -c <"$MOCK_GH_DIR/pr-diff.out")" -gt 200000 ] || false
}

@test "check: a forbidden word in a new migration is found in a diff of over 200 KB (#199)" {
  big_migration 'execute "DROP TABLE old_users"'
  check
  assert_failure 3
  assert_equal "$(reasons o/app#300)" 'migration db/migrate/002_add.rb adds drop '
  assert_equal "$stderr" ''
}

@test "check: a clean migration in a diff of over 200 KB is fine (#199)" {
  big_migration 'add_column :users, :nick, :string'
  check
  assert_success
  assert_equal "$(jq -c '[.ready, .cars[0].reasons]' <<<"$output")" '[1,[]]'
  assert_equal "$stderr" ''
}

# PR 300 is ready, with a renamed file and a new migration, so every check of its files runs.
renamed_and_migrated() {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215) | .files.nodes = [{path: \"new.txt\", changeType: \"RENAMED\"},
    {path: \"db/migrate/002_add.rb\", changeType: \"ADDED\"}]"
  answer api-rest.2 '[{"filename": "new.txt", "status": "renamed", "previous_filename": "old.txt"}]'
  answer pr-diff '+++ b/db/migrate/002_add.rb
+add_column :users, :nick, :string'
}

@test "check: a car isn't ready when jq fails at one of its checks (#199)" {
  local want on
  renamed_and_migrated
  use_failing_jq
  check
  assert_success
  assert_equal "$(jq -c '[.ready, .cars[0].reasons]' <<<"$output")" '[1,[]]'
  while IFS='^' read -r on want; do
    rm -f "$MOCK_GH_DIR/.count.api-rest"
    export JQ_FAILS_ON="$on"
    check
    export JQ_FAILS_ON=""
    [ "$status" -eq 3 ] && [[ "; $(reasons o/app#300); " == *"; $want; "* ]] || {
      printf 'jq fails on %s: want %s, got exit %s, %s\n' "$on" "$want" "$status" "$(reasons o/app#300)"
      return 1
    }
  done <<'CASES'
migration \($f) adds^couldn't check the migrations
"\(.path)\t\(.change)"^couldn't check the migrations
any(.files[]; .change == "RENAMED")^couldn't read the renamed files
read the old name of^couldn't read the renamed files
=.files[].path^couldn't read its file names
.item_number // empty^couldn't read which item it is for
=.number^couldn't read its number
=.head^couldn't read its head
CASES
}

@test "check: exclusions that can't be read from the settings stop the check (#199)" {
  local on
  renamed_and_migrated
  use_failing_jq
  for on in '(.exclusions.paths' '(.exclusions.migrations.paths' '(.exclusions.migrations.forbid'; do
    rm -f "$MOCK_GH_DIR/.count.api-rest"
    export JQ_FAILS_ON="$on"
    check
    export JQ_FAILS_ON=""
    assert_failure 1
    assert_equal "$output" ''
    [[ "$stderr" == *"couldn't read the exclusions in o/app's settings; run hopper train check o/app again."* ]] || false
  done
}

@test "check: review records that can't be compared or read don't count (#199)" {
  ready_pair
  local d="$REX_PAIR_PLANS/rex-pair-reviews/abc/runs/hopper-app-215" f
  for f in '{"repo": ' '' $' \n' '[]' '{}{}'; do # cut off, empty, blank, and not one object
    printf '%s' "$f" >"$d/run.json"
    check
    assert_equal "$f: $(reasons o/app#300)" "$f: review: unreadable review run record (hopper-app-215)"
  done
  rm "$d/run.json" # without one, the rest of the record still counts
  check
  assert_equal "$(reasons o/app#300)" ''
  for f in round-1 diff-1; do
    jq 'del(.plan_sha)' "$d/$f.status.json" >"$d/new"
    mv "$d/new" "$d/$f.status.json"
  done
  check
  assert_equal "$(reasons o/app#300)" 'review: the plan changed after its review (hopper-app-215)'
}

@test "review_verdict: a look at the review that fails without a word isn't a SHIP (#199)" {
  mkdir -p "$REX_PAIR_PLANS/rex-pair-reviews/abc/runs/hopper-app-215"
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"
    run_problem() { return 1; }
    review_verdict o/app 215 "$2" main "$HOME/git/app"' _ "$REPO_ROOT" "$HEAD215"
  assert_output "couldn't check the review (hopper-app-215)"
}

# COUNT more items, of another repo, with titles of LENGTH characters.
more_items() { # COUNT LENGTH
  jq -nc --argjson n "$1" --argjson l "$2" '("r" * 90) as $r
    | [range(1; $n + 1) | {id: "M\(.)", ref: "o/\($r)#\(.)", status: "In review", title: ("t" * $l)}]'
}

@test "check: a board too long for one argument still has its cars (#199)" {
  ready_pair
  local all i
  all="$(more_items 1000 1)"
  mv "$MOCK_GH_DIR/HopperProject.out" "$MOCK_GH_DIR/HopperProject.11.out"
  for i in 1 2 3 4 5 6 7 8 9 10; do
    answer "HopperProject.$i" "$(project_page "$(jq -c --argjson i "$i" '.[($i - 1) * 100:$i * 100]' <<<"$all")" \
      "$STD_FIELDS" true "c$i")"
  done
  check
  assert_success
  assert_equal "$(jq -r .ready <<<"$output")" 2
}

@test "check: one page of the board too long for one argument is read (#199)" {
  ready_pair
  mv "$MOCK_GH_DIR/HopperProject.out" "$MOCK_GH_DIR/HopperProject.2.out"
  answer HopperProject.1 "$(project_page "$(more_items 98 2000)" "$STD_FIELDS" true c1)"
  check
  assert_success
  assert_equal "$(jq -r .ready <<<"$output")" 2
}

@test "check: a major Dependabot bump parks, and so does a title hopper can't read" {
  with_project '[{"id": "P250", "ref": "o/app#250", "kind": "pr", "status": "In review"}]'
  review hopper-app-250 SHIP SHIP "$HEAD250"
  car 250 "$HEAD250" dep-250 '.author.login = "dependabot" | .title = "Bump rails from 7.1.3 to 8.0.0"'
  check
  [[ "$(reasons o/app#250)" == *"Dependabot major version bump"* ]]
  CARS='[]'
  car 250 "$HEAD250" dep-250 '.author.login = "dependabot" | .title = "Bump the npm group with 3 updates"'
  check
  [[ "$(reasons o/app#250)" == *"Dependabot major version bump"* ]]
  CARS='[]'
  car 250 "$HEAD250" dep-250 '.author.login = "dependabot" | .title = "Bump rails from v7.1.3 to v7.2.0"'
  check
  assert_success
}

@test "check: the item must be In review, and only one board issue may be closed" {
  with_project '[{"id": "I215", "ref": "o/app#215", "status": "In progress"},
    {"id": "I216", "ref": "o/app#216", "status": "In review"}, {"id": "I217", "ref": "o/app#217", "status": "In review"}]'
  review hopper-app-215 SHIP SHIP "$HEAD215"
  car 300 "$HEAD215" fix-215 "$(closes 215)"
  car 301 "$HEAD250" dep-250 '.closingIssuesReferences.nodes = [{number: 216, body: "", repository: {nameWithOwner: "o/app"}}, {number: 217, body: "", repository: {nameWithOwner: "o/app"}}]'
  car 302 "$HEAD250" dep-250 # closes nothing on the board: not a car
  check
  assert_failure 3
  [[ "$(reasons o/app#300)" == *"hopper item is In progress, not In review"* ]]
  [[ "$(reasons o/app#301)" == *"closes several hopper issues"* ]]
  assert_equal "$(jq '[.cars[] | select(.pr == "o/app#302")] | length' <<<"$output")" 0
}

@test "check: refused when not enabled, stopped, outside the window, or the settings are bad" {
  ready_pair
  rm "$STATE/o/app/enabled"
  check
  assert_failure 1
  [[ "$(jq -r '.problems | join(";")' <<<"$output")" == *"not enabled"* ]]
  printf 'main\n' >"$STATE/o/app/enabled"
  printf 'deploy went bad\n2026-12-10T00:00:00Z\n' >"$STATE/o/app/stop"
  check
  assert_failure 1
  assert_equal "$(jq -c '.stopped | [.scope, .reason]' <<<"$output")" '["repo","deploy went bad"]'
  rm "$STATE/o/app/stop"
  printf 'all\n' >"$STATE/stop-all"
  check
  assert_failure 1
  assert_equal "$(jq -r .stopped.scope <<<"$output")" all
  rm "$STATE/stop-all"
  settings '.windows.blackouts = [{"from": "2000-01-01T00:00", "to": "2099-01-01T00:00", "why": "test"}]'
  check
  assert_failure 1
  assert_equal "$(jq -c '.window' <<<"$output")" '{"open":false,"reason":"blackout (test) until 2099-01-01T00:00 America/New_York"}'
  settings '.version = 9'
  check
  assert_failure 1
  assert_equal "$(jq -r '.settings_errors[0]' <<<"$output")" 'version must be 1'
  # Without valid settings CI and exclusions weren't checked, so no car is ready (audit 1).
  assert_equal "$(jq -r .ready <<<"$output")" 0
  [[ "$(reasons o/app#300)" == *"CI and exclusions not checked"* ]]
}

@test "check: deploy.rerun_failed_ci without perl is refused, ready cars or not (#230)" {
  local want='perl is missing, and deploy.rerun_failed_ci needs it; install perl (apt install perl), or turn the setting off'
  ready_pair
  check # for its answers
  assert_success
  without_perl "$HOPPER" train check o/app --json # the setting is off
  assert_success
  settings '.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]
    | .deploy += {on_merge: "deploy.yml", rerun_failed_ci: true}'
  check
  assert_success
  without_perl "$HOPPER" train check o/app --json
  assert_failure 1
  assert_equal "$(jq -c '[.ok, .problems, .ready]' <<<"$output")" "[false,[\"$want\"],2]"
  without_perl "$HOPPER" train next o/app --json
  assert_equal "$(jq -c '[.action, .reason]' <<<"$output")" "[\"stopped\",\"$want\"]"
}

@test "check: nothing ready exits 3" {
  with_project '[]'
  check
  assert_failure 3
  assert_equal "$(jq -c '[.ok, .ready]' <<<"$output")" '[true,0]'
}

@test "check: refreshes the guard's block list only from valid settings, never down to nothing" {
  ready_pair
  settings '.windows.open[0].days = ["mon","tue","wed","thu","fri","sat","sun"] | .windows.open[0].to = "24:00" | .windows.open[0].from = "00:00" | .guard.block = ["kamal deploy", "fly deploy"]'
  check
  assert_equal "$(cat "$STATE/o/app/block")" 'bin/deploy
kamal deploy
fly deploy'
  settings '.version = 9'
  check
  assert_equal "$(cat "$STATE/o/app/block")" 'bin/deploy
kamal deploy
fly deploy'
  answer_exit api-rest 1 'connection reset'
  check
  assert_failure 1
  assert_equal "$(cat "$STATE/o/app/block")" 'bin/deploy
kamal deploy
fly deploy'
}

# The ready events so far, as [repo, ref, text, notify] lines.
ready_events() {
  jq -c 'select(.kind == "ready") | [.repo, .ref, .text, .notify]' "$XDG_STATE_HOME/hopper/events.jsonl" 2>/dev/null
}

@test "check: a ready event only when the ready count changes, from train next too (#42)" {
  ready_pair
  check
  assert_success
  assert_equal "$(ready_events)" '["o/app",null,"2 cars ready",false]'
  check
  run "$HOPPER" train next o/app --json
  assert_equal "$(ready_events | wc -l | tr -d ' ')" 1
  # One goes back to draft: train next sees it first, then check has nothing new.
  CARS="$(jq -c '(.[] | select(.number == 300)) |= (.isDraft = true)' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  run "$HOPPER" train next o/app --json
  assert_equal "$(ready_events | tail -n 1)" '["o/app",null,"1 car ready",false]'
  check
  assert_equal "$(ready_events | wc -l | tr -d ' ')" 2
  CARS='[]'
  check
  assert_failure 3
  assert_equal "$(ready_events | tail -n 1)" '["o/app",null,"0 cars ready",false]'
}

@test "check: nothing ready at the first check is no news; a broken last check counts as none (#42)" {
  with_project '[]'
  check
  assert_failure 3
  assert_equal "$(ready_events)" ''
  ready_pair
  printf 'not json\n' >"$STATE/o/app/last-check.json"
  check
  assert_success
  assert_equal "$(ready_events)" '["o/app",null,"2 cars ready",false]'
}

# ---- merge-only trains (#86) -------------------------------------------------------------

# A page of main's history: MORE is true when there is another. COMMITS is a list of
# {oid, parent, runs: [{name, event, s, r}], cut}; cut: GitHub has more checks than these.
history() { # N MORE COMMITS
  answer "HopperBranchChecks.$1" "$(jq -nc --argjson more "$2" --argjson c "$3" '{data: {repository: {defaultBranchRef: {target: {history: {
    pageInfo: {hasNextPage: $more, endCursor: "cur"}, nodes: [$c[] | {oid, parents: {nodes: [select(.parent) | {oid: .parent}]},
      statusCheckRollup: (if .runs then {contexts: {pageInfo: {hasNextPage: (.cut // false)}, nodes: [.runs[] | {__typename: "CheckRun", name,
        status: (.s // "COMPLETED"), conclusion: (.r // "SUCCESS"), checkSuite: {app: {slug: "github-actions"},
        workflowRun: {databaseId: 1, event: (.event // "push"), workflow: {databaseId: 7}}}}]}} else null end)}]}}}}}}')"
}

nowhere_to_deploy() {
  settings '.deploy = {none: true} | .windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]'
  ready_pair
}

problems() { jq -r '.problems | join("; ")' <<<"$output"; }

@test "check: a merge-only repo whose required checks run on pushes is ok (#86)" {
  nowhere_to_deploy
  history 1 true '[{"oid": "a", "parent": "b", "runs": [{"name": "test"}]}, {"oid": "b", "runs": [{"name": "lint", "r": "FAILURE"}]}]'
  check
  assert_success
  assert_equal "$(problems)" ''
  assert_equal "$(grep -c 'arg=query=HopperBranchChecks' "$MOCK_GH_LOG")" 1
}

@test "check: a required check that never runs on pushes refuses a merge-only train (#86)" {
  nowhere_to_deploy
  # lint only runs for pull requests, and is skipped on a push.
  history 1 false '[{"oid": "a", "parent": "b", "runs": [{"name": "test"}, {"name": "lint", "r": "SKIPPED"}]},
    {"oid": "b", "runs": [{"name": "lint", "event": "pull_request"}]}]'
  check
  assert_failure 1
  assert_equal "$(problems)" 'CI: no run of lint was found on pushes to main, so a merge-only train would wait for nothing; run it on pushes to main, or correct ci.required'
  # Not while another check is unfinished: lint may still come.
  history 2 false '[{"oid": "a", "runs": [{"name": "test", "s": "IN_PROGRESS", "r": null}]}]'
  check
  assert_success
}

@test "check: later pages count, and too little history is only a note (#86)" {
  nowhere_to_deploy
  history 1 true '[{"oid": "a", "parent": "c", "runs": [{"name": "test"}]}]'
  history 2 false '[{"oid": "c", "runs": [{"name": "lint"}]}]'
  check
  assert_success
  grep -qx 'arg=after=cur' "$MOCK_GH_LOG"
  # Three pages with more to come: two commits of main itself, the rest of merged PRs.
  history 3 true '[{"oid": "a", "parent": "b", "runs": [{"name": "test"}]}, {"oid": "x", "parent": "y"}]'
  history 4 true '[{"oid": "y", "parent": "z"}, {"oid": "z", "parent": "w"}, {"oid": "w", "parent": "b"}]'
  history 5 true '[{"oid": "b", "parent": "c", "runs": [{"name": "test"}]}]'
  check
  assert_success
  [[ "$stderr" == *"no run of lint was found on the latest pushes"* ]] || false
  # Five commits of main itself are enough.
  history 6 true '[{"oid": "a", "parent": "b"}, {"oid": "b", "parent": "c"}]'
  history 7 true '[{"oid": "c", "parent": "d"}, {"oid": "d", "parent": "e"}]'
  history 8 true '[{"oid": "e", "parent": "f"}]'
  check
  assert_failure 1
  [[ "$(problems)" == *"no run of test, lint was found"* ]] || false
}

@test "check: a required check beyond a commit's first 100 is looked up, not taken for absent (#86)" {
  nowhere_to_deploy
  history 1 false '[{"oid": "a", "cut": true, "runs": [{"name": "test"}]}]'
  # The commit's own checks, in two pages.
  page() { # N MORE NAME
    answer "HopperCommitChecks.$1" "{\"data\": {\"repository\": {\"object\": {\"oid\": \"a\", \"statusCheckRollup\": {\"contexts\": {
      \"totalCount\": 2, \"pageInfo\": {\"hasNextPage\": $2, \"endCursor\": \"p$1\"},
      \"nodes\": [{\"__typename\": \"StatusContext\", \"context\": \"$3\", \"state\": \"SUCCESS\"}]}}}}}}"
  }
  page 1 true test
  page 2 false lint
  check
  assert_success
  assert_equal "$(problems)" ''
  grep -qx 'arg=after=p1' "$MOCK_GH_LOG"
  # All read, and not there.
  history 2 false '[{"oid": "a", "cut": true, "runs": [{"name": "test"}]}]'
  page 3 true test
  page 4 false other
  check
  assert_failure 1
  [[ "$(problems)" == *"no run of lint was found"* ]] || false
  # The rest can't be read: a note.
  history 3 false '[{"oid": "a", "cut": true, "runs": [{"name": "test"}]}]'
  page 5 true test
  local n
  for n in 6 7 8; do answer_exit "HopperCommitChecks.$n" 1 'HTTP 502'; done
  check
  assert_success
  [[ "$stderr" == *"couldn't read the checks on o/app's main"* ]] || false
}

@test "check: a history that can't be read is a note; a repo that deploys isn't asked for it (#86)" {
  nowhere_to_deploy
  answer_exit HopperBranchChecks 1 'HTTP 502'
  check
  assert_success
  [[ "$stderr" == *"couldn't read the checks on o/app's main"* ]] || false
  settings '.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]'
  : >"$MOCK_GH_LOG"
  check
  assert_success
  run ! grep -q HopperBranchChecks "$MOCK_GH_LOG"
}

# ---- what GitHub requires (#106) -------------------------------------------------------------

# GitHub's REST answers: the settings as before, and what it requires on the branch. "fails" is a
# read that is refused.
protection() { # RULES-JSON BRANCH-JSON
  rm -f "$HOME/rules" "$HOME/branch"
  [ "$1" = fails ] || printf '%s' "$1" >"$HOME/rules"
  [ "$2" = fails ] || printf '%s' "$2" >"$HOME/branch"
  cat >"$MOCK_GH_DIR/api-rest.sh" <<'EOF'
case "$*" in
  */rules/branches/*) f="$HOME/rules" ;;
  */branches/*) f="$HOME/branch" ;;
  *) f="$MOCK_GH_DIR/api-rest.out" ;;
esac
[ -e "$f" ] || { echo 'gh: Upgrade to GitHub Pro (HTTP 403)' >&2; exit 1; }
cat "$f"
EOF
}

rules() { # CHECK...
  jq -nc '[{type: "deletion"}, {type: "required_status_checks",
    parameters: {required_status_checks: [$ARGS.positional[] | {context: .}]}}]' --args "$@"
}

classic() { # CHECK...
  jq -nc '{protected: true, protection: {enabled: true, required_status_checks:
    {enforcement_level: "non_admins", contexts: $ARGS.positional, checks: [$ARGS.positional[] | {context: .}]}}}' --args "$@"
}

NO_PROTECTION='{"protection": {"enabled": false, "required_status_checks": {"enforcement_level": "off", "contexts": [], "checks": []}}}'
warnings() { jq -r '.warnings | join("; ")' <<<"$output"; }
no_warnings() { assert_equal "$(jq -c .warnings <<<"$output")" '[]'; }

@test "check: warns about required checks that GitHub doesn't require, and stays ok (#106)" {
  local want off
  ready_pair
  assert_equal "$(jq -c '.ci.required | sort' "$EXAMPLE")" '["lint","test"]'
  want="GitHub doesn't require lint on main, so a PR can be merged without it; add it to the branch protection of main"
  protection '[]' "$(classic test)"
  check
  assert_success
  assert_equal "$(jq -c '[.ok, .problems, .ready]' <<<"$output")" '[true,[],2]'
  assert_equal "$(warnings)" "$want"
  assert_equal "$stderr" ''
  run "$HOPPER" train check o/app
  assert_success
  assert_line "warning: $want"

  # Protection that is off counts for nothing.
  for off in "$NO_PROTECTION" "$(classic test lint | jq -c '.protection.enabled = false')" \
    "$(classic test lint | jq -c '.protection.required_status_checks.enforcement_level = "off"')" \
    '{"protection": {"enabled": true}}'; do
    protection '[]' "$off"
    check
    assert_success
    [[ "$(warnings)" == "GitHub doesn't require "*" on main, so a PR can be merged without them; add them to the branch protection of main" ]] || fail "$output"
    [[ "$(warnings)" == *test* && "$(warnings)" == *lint* ]] || fail "$output"
  done
}

@test "check: no warning when rulesets and classic protection require them all between them (#106)" {
  ready_pair
  protection "$(rules test lint)" "$NO_PROTECTION"
  check
  no_warnings
  protection "$(rules test)$(rules lint)" "$NO_PROTECTION" # two pages
  check
  no_warnings
  protection '[]' "$(classic lint test other)"
  check
  no_warnings
  protection "$(rules lint)" "$(classic test)"
  check
  no_warnings
  protection fails "$(classic lint test)" # the one that could be read is enough
  check
  no_warnings
  run "$HOPPER" train check o/app
  assert_success
  refute_output --partial warning
}

@test "check: says so when GitHub's rules can't be read (#106)" {
  local bad want="couldn't read all of GitHub's rules for main, so not checked whether it requires lint"
  ready_pair
  for bad in fails '' '{"message": "x"}' 'not json'; do
    protection "$bad" "$(classic test)"
    check
    assert_success
    assert_equal "$(warnings)" "$want"
    assert_equal "$stderr" ''
    protection "$(rules test)" "$bad"
    check
    assert_success
    assert_equal "$(warnings)" "$want"
  done
}

@test "check: an answer that is wrong further in counts as not read, also after a good part (#106)" {
  local bad good want="couldn't read all of GitHub's rules for main, so not checked whether it requires lint"
  ready_pair
  good="$(rules lint)"
  for bad in '[{}]' '["x"]' '[{"type": "required_status_checks"}]' \
    '[{"type": "required_status_checks", "parameters": {"required_status_checks": "lint"}}]' \
    '[{"type": "required_status_checks", "parameters": {"required_status_checks": [{"context": 1}]}}]'; do
    protection "$bad" "$(classic test)"
    check
    assert_success
    assert_equal "$(warnings)" "$want"
    protection "$(jq -c --argjson b "$bad" '. + $b' <<<"$good")" "$(classic test)" # lint comes first
    check
    assert_equal "$(warnings)" "$want"
  done
  for bad in '.contexts = "lint"' '.checks = {"context": "lint"}' '.checks += [{}]' '.contexts += [null]' 'del(.contexts, .checks)' \
    '{contexts: [{context: "lint"}]}' '{checks: ["lint"]}' '.contexts = false' '.enforcement_level = true'; do
    protection "$(rules test)" "$(classic lint | jq -c ".protection.required_status_checks |= ($bad)")"
    check
    assert_success
    assert_equal "$(warnings)" "$want"
  done
  protection "$(rules test)" "$(classic lint | jq -c 'del(.protection.enabled)')"
  check
  assert_equal "$(warnings)" "$want"
  for bad in contexts checks; do # one of the two is enough
    protection "$(rules test)" "$(classic lint | jq -c "del(.protection.required_status_checks.$bad)")"
    check
    no_warnings
  done
}

@test "check: no warnings without valid settings, and a branch name is encoded (#106)" {
  ready_pair
  settings '.version = 2'
  check
  assert_failure 1
  no_warnings
  protection '[]' "$NO_PROTECTION"
  : >"$MOCK_GH_LOG"
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/gh.sh"; . "$1/lib/hopper/cmd_train.sh"
    protection_warnings o/app "release/1#x" "$2"' _ "$REPO_ROOT" '{"ci": {"required": ["test"]}}'
  assert_success
  assert_output --partial 'on release/1#x'
  grep -qx 'arg=repos/o/app/branches/release%2F1%23x' "$MOCK_GH_LOG"
  grep -qxF 'arg=repos/o/app/rules/branches/release%2F1%23x?per_page=100' "$MOCK_GH_LOG"
}
