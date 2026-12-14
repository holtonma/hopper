# shellcheck shell=bash
# hopper list, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=list

# Everything that a board can have. Priorities and the queue deliberately disagree.
board() {
  use_mock_gh
  write_config owner=o project=1
  with_project '[
    {"id": "I1", "ref": "o/app#1", "title": "Low thing", "priority": "P3", "status": "Todo", "queue": 2},
    {"id": "I2", "ref": "o/app#2", "title": "Urgent \"é\" \\ <b>   \u007f 🚂", "priority": "p0", "labels": ["security"]},
    {"id": "I3", "ref": "o/web#3", "title": "tab\there\nline", "status": "Todo", "labels": ["Café", "a, b"]},
    {"id": "I4", "ref": "O/App#4", "title": "Also P0", "priority": "P0", "status": "In Progress", "queue": 1.5},
    {"id": "I5", "ref": "o/app#5", "title": "Old scheme", "priority": "High", "labels": ["Security", "kelvin"]},
    {"id": "I6", "ref": "o/app#6", "priority": "P0", "status": "Done", "queue": 1},
    {"id": "I7", "ref": "o/app#7", "priority": "P1", "status": "Todo", "state": "CLOSED"},
    {"id": "D1", "ref": "o/app#99", "draft": true},
    {"id": "I8", "ref": "o/app#8", "priority": "P0", "archived": true, "queue": 1},
    {"id": "P9", "ref": "o/app#9", "title": "A PR", "kind": "pr", "priority": "P1", "status": "In review", "queue": 2},
    {"id": "P10", "ref": "o/app#10", "kind": "pr", "priority": "P1", "state": "MERGED"},
    {"id": "I11", "ref": "o/app#11", "title": "Waits", "priority": "P1", "status": "todo", "queue": 10.25,
     "blocked_by": [{"ref": "O/app#2"}, {"ref": "o/app#7", "state": "CLOSED"}, null, {"ref": "o/web#3"}]},
    {"id": "I12", "ref": "o/app#12", "title": "Waits no more", "blocked_by": [{"ref": "o/app#7", "state": "CLOSED"}]},
    {"id": "I13", "ref": "o/app#13", "title": "", "status": "Needs you", "labels": ["many"], "label_count": 150, "queue": -0.5},
    {"id": "I14", "ref": "o/app#14", "title": "Busy", "status": "In progress", "blocked_by": [{"ref": "o/app#2"}]}
  ]'
}

both() { # OPTIONS...
  hopper_run list "$@"
  hopper_run list "$@" --json
}

case_boards() {
  board
  both
  both --all
  both --done
  both --all --done
  # GitHub writes 2 as 2.0.
  sed -i.bak 's/"number": 2$/"number": 2.0/' "$MOCK_GH_DIR/HopperProject.out"
  both --all
}

case_filters() {
  board
  local s
  both --label security
  both --label SECURITY --label kelvin
  both --all --label 'café'
  both --all --label 'CAFÉ'
  both --all --label 'Kelvin'
  both --all --label 'a, b'
  both --label ''
  both --repo O/WEB
  both --repo o/none
  for s in todo TODO in-progress 'In Progress' needs-you 'needs you' in-review 'in review' 'done' waiting $'todo\n'; do
    both --all --status "$s"
    both --all --status "$s" --done
  done
  for s in 0 1 3 003 08 100 99999999999999999999999; do both --all --limit "$s"; done
  both --status todo --status 'done' --limit 1 --limit 2 --done --repo o/web --repo o/app
}

case_usage() {
  board
  hopper_run list --nope
  hopper_run list o/app
  hopper_run list ''
  hopper_run list --label
  hopper_run list --all --limit
  hopper_run list --limit x
  hopper_run list --limit ''
  hopper_run list --limit -1
  hopper_run list --limit 1.5
  hopper_run list --status nope
  hopper_run list --status ''
  hopper_run list --repo app
  hopper_run list --repo ''
  hopper_run list --repo a/b/c
  hopper_run list --all --repo o/app
  hopper_run list --repo o/app --all --json
  hopper_run list --json --help
  hopper_run list -h
}

case_two_options_in_one_word() {
  board
  hopper_run list --all '--label --repo' x
  local why="the shell took two option names in one word for an option, and ignored it"
  differs_like stdout 'p0  o/app#2*' '' "$why"
  differs_like stderr '*' 'hopper: unknown option for list: --label --repo (see hopper list --help)' "$why"
  differs code 0 2 "$why"
  rm -rf "$MOCK_GH_DIR" "$MOCK_GH_LOG" # the shell went on to read the board, and the calls are compared too
}

case_pages() {
  use_mock_gh
  write_config owner=o project=1
  answer HopperProject.1 "$(project_page '[{"id": "I1", "ref": "o/app#1", "priority": "P2"}, {"id": "D", "ref": "o/app#3", "draft": true}]' "$STD_FIELDS" true 'C=1')"
  answer HopperProject.2 "$(project_page '[{"id": "I2", "ref": "o/app#2", "priority": "P1"}, {"id": "I4", "ref": "o/app#4", "priority": "P2"}]')"
  hopper_run list --json
  with_project '[]'
  both
}

case_config() {
  board
  export HOPPER_OWNER=else HOPPER_PROJECT=7
  hopper_run list --limit 1
  unset HOPPER_OWNER HOPPER_PROJECT
  write_config owner=o project=x
  hopper_run list
  write_config owner=o
  hopper_run list --all
  rm "$XDG_CONFIG_HOME/hopper/config"
  hopper_run list
}

case_no_repo() {
  board
  answer_exit repo-view 1 'not a repo'
  both
  answer_exit repo-view 0
  answer repo-view '{"nameWithOwner":""}'
  both
}

case_github_fails() {
  board
  answer HopperProject '{"data":{"repositoryOwner":{"projectV2":null}}}'
  hopper_run list
  answer HopperProject '{"data":{"repositoryOwner":null}}'
  hopper_run list
  answer_exit HopperProject 1 'gh: not logged in'
  hopper_run list --json
}

# Each read is tried 3 times (#149).
case_github_unreachable() {
  board
  export HOPPER_RETRY_SECONDS=0
  answer_exit HopperProject 1 'gh: HTTP 502'
  hopper_run list --all
  hopper_run next --all
  hopper_run queue
  answer_exit repo-view 1 'gh: HTTP 502'
  hopper_run list
}

case_half_a_board() {
  board
  local why="a board that GitHub didn't give whole is an error, never a shorter list (#93)"
  answer HopperProject "$(project_page '[{"id": "I1", "ref": "o/app#1"}]' "$STD_FIELDS" true)"
  # The shell took null for the next cursor, and the mock ends that with an answer of its own.
  answer HopperProject.2 "$(project_page '[]')"
  hopper_run list --all
  differs stdout '-  o/app#1  Issue o/app#1  (Todo)' '' "$why"
  differs stderr '' "hopper: can't read all of project 1 of o: GitHub says there are more items, but not where. Try again, or check: hopper doctor" "$why"
  differs code 0 1 "$why"
  rm -rf "$MOCK_GH_DIR" "$MOCK_GH_LOG" # the shell asked for page null, and the calls are compared too
}

# Labels that GitHub didn't give: the shell couldn't read the board either, and said something else.
case_missing_labels() {
  use_mock_gh
  write_config owner=o project=1
  with_project '[{"id": "I1", "ref": "o/app#1", "labels": ["bug"]}]'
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
    hopper_run list --all $options
    differs stderr 'hopper: project 1 of o was not found. Check: hopper doctor' \
      "hopper: can't read all of project 1 of o: the labels of o/app#1 are missing. Try again, or check: hopper doctor" \
      "a board that GitHub didn't give whole is an error that says so (#93)"
  done
}
