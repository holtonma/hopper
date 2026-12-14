# shellcheck shell=bash
# hopper next, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=next

board() { # ITEMS
  use_mock_gh
  write_config owner=o project=1
  with_project "$1"
}

both() { # OPTIONS...
  hopper_run next "$@"
  hopper_run next "$@" --json
}

case_the_queue_first() {
  board '[
    {"id": "I1", "ref": "o/app#1", "title": "é \"q\"", "priority": "P3", "status": "Todo", "queue": 3, "labels": ["a", "B"]},
    {"id": "I2", "ref": "o/app#2", "priority": "P0"},
    {"id": "I3", "ref": "o/web#3", "priority": "P1", "status": "Todo", "queue": 2},
    {"id": "I4", "ref": "o/app#4", "priority": "P0", "status": "In Progress", "queue": 1},
    {"id": "I5", "ref": "o/app#5", "status": "Todo", "queue": 0.5, "archived": true},
    {"id": "I6", "ref": "o/app#6", "status": "Todo", "queue": 0.5, "blocked_by": [{"ref": "o/app#1"}]},
    {"id": "I7", "ref": "o/app#7", "status": "Todo", "queue": 3},
    {"id": "P8", "ref": "o/pulls#8", "kind": "pr", "priority": "P2"}]'
  both
  both --all
  both --repo O/WEB
  both --repo o/pulls
  both --label b
  both --label b --label a --all
  both --label nope
  both --all --label nope
  both --repo o/none
}

case_then_the_backlog() {
  board '[
    {"id": "I1", "ref": "o/app#1", "priority": "P2", "status": "TODO"},
    {"id": "I2", "ref": "o/app#2", "priority": "P1", "status": "Needs you", "queue": 1},
    {"id": "I3", "ref": "o/app#3", "priority": "p1"},
    {"id": "I4", "ref": "o/app#4", "priority": "P1"}]'
  both
  both --all
  board '[]'
  both
  both --all
  answer_exit repo-view 1
  both
}

case_usage_and_errors() {
  board '[]'
  hopper_run next --status todo
  hopper_run next --limit 1
  hopper_run next --done
  hopper_run next x
  hopper_run next --label
  hopper_run next --repo x
  hopper_run next --all --repo o/app
  hopper_run next --help
  answer_exit HopperProject 1 'boom'
  hopper_run next
  rm "$XDG_CONFIG_HOME/hopper/config"
  hopper_run next
}

# Labels that GitHub didn't give: the shell couldn't read the board either, and said something else.
case_missing_labels() {
  board '[{"id": "I1", "ref": "o/app#1", "labels": ["bug"]}]'
  local page change
  page="$(cat "$MOCK_GH_DIR/HopperProject.out")"
  for change in 'del(.labels)' '.labels = null' 'del(.labels.nodes)' '.labels.nodes = null'; do
    answer HopperProject "$(jq ".data.repositoryOwner.projectV2.items.nodes[0].content |= ($change)" <<<"$page")"
    missing
  done
  answer HopperProject "$(jq '.data.repositoryOwner.projectV2.items.nodes[0].content.labels = {totalCount: 0, nodes: []}' <<<"$page")"
  both --all
  both --all --label bug
}

missing() {
  local options
  for options in '' '--label bug' '--json'; do
    # shellcheck disable=SC2086 # two words
    hopper_run next --all $options
    differs stderr 'hopper: project 1 of o was not found. Check: hopper doctor' \
      "hopper: can't read all of project 1 of o: the labels of o/app#1 are missing. Try again, or check: hopper doctor" \
      "a board that GitHub didn't give whole is an error that says so (#93)"
  done
}

case_missing_fields() {
  local page change
  board '[]'
  page="$(cat "$MOCK_GH_DIR/HopperProject.out")"
  for change in '.fields = null' 'del(.fields)' '.fields.nodes = null'; do
    answer HopperProject "$(jq ".data.repositoryOwner.projectV2 |= ($change)" <<<"$page")"
    hopper_run next --all
    differs stderr 'hopper: project 1 of o was not found. Check: hopper doctor' \
      "hopper: can't read all of project 1 of o: the project's fields are missing. Try again, or check: hopper doctor" \
      "a board that GitHub didn't give whole is an error that says so (#93)"
  done
  answer HopperProject "$(jq '.data.repositoryOwner.projectV2.fields.nodes = []' <<<"$page")"
  hopper_run next --all
}

case_a_label_without_a_name() {
  board '[{"id": "I1", "ref": "o/app#1", "labels": ["bug"]}]'
  local why="a board that GitHub didn't give whole is an error, never a shorter list (#93)"
  local new="hopper: can't read all of project 1 of o: a label of o/app#1 has no name. Try again, or check: hopper doctor"
  answer HopperProject "$(jq '.data.repositoryOwner.projectV2.items.nodes[0].content.labels.nodes = [null]' "$MOCK_GH_DIR/HopperProject.out")"
  hopper_run next --all
  differs stdout '-  o/app#1  Issue o/app#1  []  (Todo)' '' "$why"
  differs stderr '' "$new" "$why"
  differs code 0 1 "$why"
  hopper_run next --all --label bug
  differs_like stderr 'jq: error*' "$new" "$why" # in jq's own words, and then exit 0
  differs code 0 1 "$why"
}
