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
