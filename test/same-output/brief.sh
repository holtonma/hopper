# shellcheck shell=bash
# hopper brief, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=brief

ISSUE='{"number": 2, "title": "Urgent \"é\" 100%d", "url": "https://github.com/o/app/issues/2", "state": "OPEN",
  "body": "Fix it.\r\nCarefully.\t%s \\n 🚂\n\n", "labels": [{"name": "security"}, {"name": "b, c"}],
  "author": {"login": "alice"}, "createdAt": "2026-12-01", "comments": [
  {"author": {"login": "bob"}, "createdAt": "2026-12-02", "body": "Seen it.\n"},
  {"author": null, "createdAt": null, "body": ""}, {"author": {"login": ""}, "createdAt": "", "body": "x"}]}'
PULL='{"number": 2, "title": "A PR", "url": "u", "state": "MERGED", "body": null, "labels": [], "author": {"login": "app/dependabot"},
  "createdAt": "d", "comments": [], "headRefName": "fix", "baseRefName": "main", "isDraft": true, "isCrossRepository": true,
  "files": [{"path": "a b.go", "changeType": "ADDED"}, {"path": "é", "changeType": null}, {"path": "c"}]}'

board() {
  use_mock_gh
  write_config owner=o project=1
  with_project '[
    {"id": "I1", "ref": "o/app#1", "priority": "P1", "status": "In Progress"},
    {"id": "I2", "ref": "O/App#2", "priority": "P0", "blocked_by": [{"ref": "o/app#1"}, {"ref": "o/web#3"}]},
    {"id": "I3", "ref": "o/app#3", "archived": true, "status": "Needs you"}]'
  answer issue-view "$ISSUE"
  answer pr-view "$PULL"
}

pull() { answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"P"}}}}'; }

case_issues() {
  board
  hopper_run brief 2
  hopper_run brief '#1'
  hopper_run brief o/app#3
  hopper_run brief o/web#7
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"I"}}}}'
  hopper_run brief 2
  answer issue-view '{"title": "T", "url": "u", "state": "CLOSED", "labels": [], "comments": []}'
  hopper_run brief 2
}

case_pulls() {
  board
  pull
  hopper_run brief 2
  answer pr-view "$(jq -c '.isDraft = false | .isCrossRepository = false | .files = null | .headRefName = null | .body = "b"' <<<"$PULL")"
  hopper_run brief 2
  answer_exit pr-view 1 'no such PR'
  hopper_run brief 2
}

case_kind_unknown() {
  board
  answer_exit HopperItemId 1 'gh: not told to the user'
  hopper_run brief 2
  answer_exit HopperItemId 0
  answer HopperItemId '{"data":{"repository":null}}'
  hopper_run brief 2
}

# Each read is tried 3 times (#149).
case_github_unreachable() {
  board
  export HOPPER_RETRY_SECONDS=0
  answer_exit HopperProject 1 'gh: HTTP 502'
  hopper_run brief 2
  answer_exit HopperItemId 1 'gh: HTTP 502'
  hopper_run brief 2
  answer_exit issue-view 1 'gh: HTTP 502'
  hopper_run brief 2
  hopper_run name 2
}

case_config() {
  board
  rm "$XDG_CONFIG_HOME/hopper/config"
  hopper_run brief 2
  write_config owner=o project=
  hopper_run brief 2
  HOPPER_PROJECT=1 hopper_run brief 2
  write_config owner=o project=x
  hopper_run brief 2
  write_config owner=o project=1
  answer_exit HopperProject 1 'no board'
  hopper_run brief 2
  answer_exit HopperProject 0
  answer HopperProject '{"data":{"repositoryOwner":{"projectV2":null}}}'
  hopper_run brief 2
}

case_usage() {
  board
  hopper_run brief
  hopper_run brief 1 2
  local ref
  for ref in '' x 0 01 -1 '#' 'o/app' 'app#1' 'o/app#1#2' 'a/b/c#1' 'o/a b#1'; do hopper_run brief "$ref"; done
  hopper_run brief --help
  answer_exit repo-view 1
  hopper_run brief 2
  answer_exit issue-view 1 'could not resolve'
  hopper_run brief o/app#2
}

case_odd_answers() {
  board
  local why="an answer that isn't an issue is an error; the shell printed nothing, or what jq said"
  answer issue-view ''
  hopper_run brief 2
  differs stderr '' "hopper: can't read o/app#2: gh's answer isn't what hopper expects (unexpected end of JSON input). Try again, or update gh." "$why"
  differs code 0 1 "$why"
  answer issue-view 'nope'
  hopper_run brief 2
  differs_like stderr 'jq: *' "hopper: can't read o/app#2: gh's answer isn't what hopper expects (invalid character 'o' in literal null (expecting 'u')). Try again, or update gh." "$why"
  differs_like code '[2-5]' 1 "$why"
  rm -rf "$MOCK_GH_DIR" "$MOCK_GH_LOG" # the shell went on to read the board, and the calls are compared too
}

case_huge_number() {
  board
  hopper_run brief o/app#99999999999999999999
  local why="no issue has a number of 20 digits"
  differs_like stdout 'o/app#99999999999999999999: *' '' "$why"
  differs stderr '' 'hopper: not an issue ref: o/app#99999999999999999999 (use 12, #12 or owner/repo#12)' "$why"
  differs code 0 2 "$why"
  rm -rf "$MOCK_GH_DIR" "$MOCK_GH_LOG" # the shell asked GitHub for it, and the calls are compared too
}
