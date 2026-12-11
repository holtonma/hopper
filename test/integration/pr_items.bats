#!/usr/bin/env bats
# Pull requests as board items: add, list, claim, status, done, shipped, brief. A PR is
# never closed or reopened by hopper.

load '../helpers'

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1
}

writes() { # OP
  awk -v op="arg=query=$1" '
    /^--- call/ { if (on) print line; on = 0; line = ""; next }
    $0 == op { on = 1; next }
    on && /^arg=(item|field|option|number|after|content)=/ {
      sub(/^arg=/, ""); line = line (line == "" ? "" : " ") $0 }
    END { if (on) print line }' "$MOCK_GH_LOG"
}

routes() {
  awk '
    /^--- call/ { if (r != "") print r; r = ""; n = 0; next }
    { n++ }
    n == 1 { a1 = substr($0, 5) }
    n == 2 { r = a1 "-" substr($0, 5) }
    /^arg=query=/ { r = substr($0, 11) }
    END { if (r != "") print r }' "$MOCK_GH_LOG" | grep -v -x -e repo-view -e HopperProject
}

PR_ITEM='[{"id": "P1", "ref": "o/app#250", "kind": "pr", "title": "Bump rails", "status": "In Progress"}]'

@test "add: a PR is added as Todo" {
  with_project '[]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"PR_250"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEWP"}}}}'
  run "$HOPPER" add o/app#250
  assert_success
  assert_output 'added: o/app#250'
  assert_equal "$(writes HopperAdd)" "content=PR_250"
  assert_equal "$(writes HopperSetOption)" "item=NEWP field=F_ST option=o_todo"
}

@test "add --repo --dependabot adds only Dependabot's open PRs not already there" {
  with_project '[{"id": "P1", "ref": "o/app#7", "kind": "pr"}]'
  answer api-rest '[{"number": 7, "user": {"login": "dependabot[bot]"}},
    {"number": 8, "user": {"login": "o"}},
    {"number": 9, "user": {"login": "dependabot[bot]"}}]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"PR_9"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"NEW9"}}}}'
  run "$HOPPER" add --repo o/app --dependabot
  assert_success
  assert_output 'added: o/app#9
1 added from o/app.'
  grep -q '^arg=repos/o/app/pulls?state=open&per_page=100$' "$MOCK_GH_LOG"
  assert_equal "$(writes HopperAdd)" "content=PR_9"
}

@test "add: --dependabot needs --repo and no refs" {
  run "$HOPPER" add --dependabot
  assert_failure 2
  run "$HOPPER" add 3 --repo o/app --dependabot
  assert_failure 2
}

@test "list: a PR shows PR before its ref, and kind in --json" {
  with_project '[{"id": "I1", "ref": "o/app#1", "title": "Issue one"},
    {"id": "P1", "ref": "o/app#250", "kind": "pr", "title": "Bump rails"}]'
  run "$HOPPER" list --all
  assert_success
  assert_line '-  o/app#1  Issue one  (Todo)'
  assert_line '-  PR o/app#250  Bump rails  (Todo)'
  run "$HOPPER" list --all --json
  assert_equal "$(jq -r 'map(.kind) | join(",")' <<<"$output")" "issue,pr"
}

@test "a merged PR counts as Done" {
  with_project '[{"id": "P1", "ref": "o/app#250", "kind": "pr", "state": "MERGED", "status": "In review"},
    {"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" list --all --json
  assert_equal "$(jq -r 'map(.ref) | join(",")' <<<"$output")" "o/app#1"
  run "$HOPPER" list --all --done --json
  assert_equal "$(jq -r '.[] | select(.ref == "o/app#250") | .status' <<<"$output")" "Done"
}

@test "claim on a PR assigns through gh pr edit and never reopens" {
  with_project '[{"id": "P1", "ref": "o/app#250", "kind": "pr", "state": "CLOSED"}]'
  run "$HOPPER" claim o/app#250
  assert_success
  assert_equal "$(routes)" "HopperSetOption
pr-edit"
}

@test "status done on a PR sets the board, comments on the PR, never closes it" {
  with_project "$PR_ITEM"
  run "$HOPPER" status o/app#250 "done" --comment 'merged in train 3'
  assert_success
  assert_output 'o/app#250: Done (commented)'
  assert_equal "$(routes)" "HopperSetOption
pr-comment"
}

@test "status todo on a closed PR doesn't reopen it" {
  with_project '[{"id": "P1", "ref": "o/app#250", "kind": "pr", "state": "CLOSED", "status": "Done"}]'
  run "$HOPPER" status o/app#250 todo
  assert_success
  assert_equal "$(routes)" "HopperSetOption"
}

@test "done --pr on a PR item notes it on the PR" {
  with_project "$PR_ITEM"
  run "$HOPPER" "done" o/app#250 --pr 250
  assert_success
  assert_equal "$(routes)" "HopperSetOption
pr-comment"
}

@test "shipped on a PR: Done and the shipping comment on the PR, never closed" {
  with_project "$PR_ITEM"
  answer pr-view '{"state": "MERGED", "comments": []}'
  run "$HOPPER" shipped o/app#250 --commit abc1234
  assert_success
  assert_output 'o/app#250: Done, shipped in abc1234'
  assert_equal "$(routes)" "pr-view
HopperSetOption
pr-comment"
}

@test "shipped on a PR twice: already shipped, nothing written" {
  with_project '[{"id": "P1", "ref": "o/app#250", "kind": "pr", "state": "MERGED", "status": "Done"}]'
  answer pr-view '{"state": "MERGED", "comments": [{"body": "Shipped in abc1234.", "author": {"login": "o"}}]}'
  run "$HOPPER" shipped o/app#250 --commit abc1234
  assert_success
  assert_output 'o/app#250: already shipped (Done, shipping comment found)'
  assert_equal "$(routes)" "pr-view"
}

@test "brief on a PR shows its branches and files" {
  with_project "$PR_ITEM"
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"PR_250"}}}}'
  answer pr-view '{"number": 250, "title": "Bump rails from 7.1.2 to 7.1.3", "url": "https://github.com/o/app/pull/250",
    "state": "OPEN", "body": "Bumps rails.", "labels": [], "author": {"login": "app/dependabot"},
    "createdAt": "2026-12-01T00:00:00Z", "comments": [], "headRefName": "dependabot/bundler/rails-7.1.3",
    "baseRefName": "main", "isDraft": false, "isCrossRepository": false,
    "files": [{"path": "Gemfile.lock", "changeType": "MODIFIED"}]}'
  run "$HOPPER" brief o/app#250
  assert_success
  assert_line 'o/app#250: Bump rails from 7.1.2 to 7.1.3'
  assert_line 'Pull request: dependabot/bundler/rails-7.1.3 -> main'
  assert_line '--- Files (1)'
  assert_line 'modified  Gemfile.lock'
  assert_equal "$(routes | grep -c issue-view)" 0
}

@test "brief on an issue reads it as an issue, as before" {
  with_project '[]'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"I_3"}}}}'
  answer issue-view '{"number": 3, "title": "T", "url": "u", "state": "OPEN", "body": "",
    "labels": [], "author": {"login": "o"}, "createdAt": "x", "comments": []}'
  run "$HOPPER" brief o/app#3
  assert_success
  refute_line --partial 'Pull request:'
  assert_equal "$(routes | grep -c pr-view)" 0
}
