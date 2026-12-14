# shellcheck shell=bash
# hopper queue, showing it, for scripts/same-output. What changes the queue hasn't moved.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=queue

board() {
  use_mock_gh
  write_config owner=o project=1
  with_project '[
    {"id": "I1", "ref": "o/app#1", "title": "One", "priority": "P3", "status": "Todo", "queue": 3},
    {"id": "I2", "ref": "o/web#2", "title": "Two", "queue": 1, "labels": ["x"]},
    {"id": "I3", "ref": "o/app#3", "title": "Same place", "queue": 3, "status": "In Progress"},
    {"id": "I4", "ref": "o/app#4", "title": "Between", "queue": 1.75, "blocked_by": [{"ref": "o/web#2"}]},
    {"id": "I5", "ref": "o/app#5", "title": "Before", "queue": -1.5},
    {"id": "I6", "ref": "o/app#6", "queue": 2, "status": "Done"},
    {"id": "I7", "ref": "o/app#7", "queue": 2, "archived": true},
    {"id": "I8", "ref": "o/app#8"},
    {"id": "P9", "ref": "o/app#9", "kind": "pr", "title": "PR", "queue": 1234567}]'
}

case_show() {
  board
  hopper_run queue
  hopper_run queue --json
  sed -i.bak -E 's/"number": (1|3)$/"number": \1.0/' "$MOCK_GH_DIR/HopperProject.out"
  hopper_run queue
  hopper_run queue --json
  with_project '[]'
  hopper_run queue
  hopper_run queue --json
}

case_usage() {
  board
  hopper_run queue ''
  hopper_run queue --json --json
  hopper_run queue --json x
  hopper_run queue --all
  hopper_run queue show
  hopper_run queue --help
  hopper_run queue --json -h
  hopper_run queue clear x
  rm "$XDG_CONFIG_HOME/hopper/config"
  hopper_run queue
}

case_changing_it() {
  board
  hopper_run queue clear
  hopper_run queue rm o/app#1
  hopper_run queue add --front o/app#8
}
