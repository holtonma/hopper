# shellcheck shell=bash
# hopper train followups, for scripts/same-output (#344).
# shellcheck disable=SC2034,SC2016 # read by scripts/same-output; jq programs are single-quoted on purpose
COMMAND="train followups"
# shellcheck source=train-open.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/train-open.bash"

FOLLOW_ITEMS='[{"id": "I40", "ref": "o/app#40", "status": "In Progress"}, {"id": "I51", "ref": "o/app#51", "status": "Todo"},
  {"id": "I52", "ref": "o/app#52", "status": "Todo", "queue": 3}, {"id": "I1", "ref": "o/app#1", "status": "Todo", "queue": 1}]'

# Train ID, shipped with two findings, and its report; GitHub's answers for filing them.
shipped_train() { # [JQ-EDIT]
  board "$FOLLOW_ITEMS"
  repo_folder o/app
  open_train '.status = "shipped" | .findings = [
    {key: "diff-1.1", severity: "Medium", title: "In both", text: "1. **Medium — In both**\n   `a.txt:1`: it fails.",
     where: ["a.txt:1"], cars: ["o/app#301"]},
    {key: "round-1.1", severity: "Low", title: "the docs `lag`", text: "x ```` y\n@someone $(touch x)", where: [],
     cars: ["o/app#301", "o/app#302"]}] | '"${1:-.}"
  printf '# Train\n\n- a\n\n\n## Follow-ups\n\nold\n' >"$TRAINS/o/app/runs/$ID/report.md"
  answer HopperViewer '{"data": {"viewer": {"login": "o"}}}'
  answer api-rest '[]'
  answer issue-create.1 'https://github.com/o/app/issues/51'
  answer issue-create.2 'https://github.com/o/app/issues/52'
  answer HopperPullState '{"data": {"repository": {"pullRequest": {"number": 301, "body": "## Verify\r\n\nLook.\n## Next\nno"}}}}'
}

case_arguments() {
  board
  hopper_run train followups
  hopper_run train followups ''
  hopper_run train followups o/app "$ID" x
  hopper_run train followups app
  hopper_run train followups o/app 12
  hopper_run train followups o/app
  hopper_run train followups o/app "$ID"
  repo_folder o/app
  open_train
  hopper_run train followups o/app "$ID"
  hopper_run train followups O/App
  open_train '.status = "reverted" | .findings = [{key: "k", title: "t", text: "t"}]'
  hopper_run train followups o/app "$ID"
  hopper_run train followups o/app ''
  open_train '.status = "shipped"'
  hopper_run train followups o/app "$ID"
  open_train '.status = "shipped" | .findings = [{key: "k", queued: true}]'
  hopper_run train followups o/app
}

# An interrupted run filed the first: GitHub gave its text other line ends. Another account's mark doesn't count.
case_file() {
  local mark="<!-- hopper follow-up: o/app $ID"
  shipped_train
  answer api-rest "$(jq -nc --arg m "$mark" '[
    {number: 41, html_url: "https://github.com/o/app/issues/41", user: {login: "O"}, body: "x\r\n\($m) diff-1.1 -->  \r\n\r\n"},
    {number: 40, html_url: "https://github.com/o/app/issues/40", user: {login: "o"}, body: "x\n\($m) diff-1.1 -->"},
    {number: 39, html_url: "https://github.com/o/app/issues/39", user: {login: "mallory"}, body: "\($m) round-1.1 -->"},
    {number: 38, html_url: "https://github.com/o/app/pull/38", pull_request: {}, user: {login: "o"}, body: "\($m) round-1.1 -->"}]')"
  hopper_run train followups O/App
  hopper_run train followups o/app
  hopper_run train followups o/app "$ID"
}

case_on_the_board_already() {
  shipped_train '.findings[0].issue = "o/app#52" | .findings[1].issue = "o/app#40"'
  hopper_run train followups o/app "$ID"
}

case_no_report() {
  shipped_train '.findings[0].issue = "o/app#51" | .findings[1].issue = "o/app#52" | .findings[1].queued = true'
  rm "$TRAINS/o/app/runs/$ID/report.md"
  hopper_run train followups o/app
}

case_failures() {
  shipped_train
  answer_exit HopperViewer 1 'viewer down'
  hopper_run train followups o/app
  answer_exit HopperViewer 0
  answer_exit api-rest 1 'list down'
  hopper_run train followups o/app
  answer_exit api-rest 0
  answer_exit issue-create.1 1 'create down'
  hopper_run train followups o/app
  answer issue-create.2 'not a URL'
  hopper_run train followups o/app
  answer issue-create.3 'https://github.com/o/app/issues/51'
  answer issue-create.4 'https://github.com/o/app/issues/99'
  hopper_run train followups o/app
  hopper_run train followups o/app
}

case_two_trains() {
  shipped_train '.created = "then"'
  train_state o/app 20270106-2 "$(jq -c '.id = "20270106-2" | .findings = [.findings[0] | .issue = "o/app#52"]' \
    "$TRAINS/o/app/runs/$ID/state.json")"
  hopper_run train followups o/app
  differs stderr "jq: error (at <stdin>:1): date \"then\" does not match format \"%Y-%m-%dT%H:%M:%SZ\"
hopper: can't list your issues in o/app, so nothing was filed; run hopper train followups o/app $ID again." \
    "hopper: can't list your issues in o/app, so nothing was filed; run hopper train followups o/app $ID again." \
    "jq said why the train's created isn't a time; Go has no jq"
}
