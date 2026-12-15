# shellcheck shell=bash
# hopper queue add, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="queue add"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_add() {
  board
  hopper_run queue add 3 7
  hopper_run queue add 3 1 O/APP#3 5
  hopper_run queue add 6
  board '[{"id": "I1", "ref": "o/app#1", "queue": -2}, {"id": "I2", "ref": "o/app#2", "queue": -5}]'
  hopper_run queue add 1
  board '[{"id": "I1", "ref": "o/app#1", "queue": -2}, {"id": "I2", "ref": "o/app#2"}]'
  hopper_run queue add 2
}

case_front() {
  board
  hopper_run queue add --front 3
  hopper_run queue add --front 2
  hopper_run queue add --front 1 5 1
  hopper_run queue add --front O/app#2 1
}

case_usage() {
  board
  hopper_run queue add
  hopper_run queue add --front
  hopper_run queue add 1 --front
  hopper_run queue add 3 x
  hopper_run queue add 3 99
  hopper_run queue add --front 3 99
}

case_failures() {
  board
  failing 'HopperProject HopperSetNumber' queue add 3 7
  failing HopperSetNumber queue add --front 3
  no_fields
  hopper_run queue add 3
  bare_board
  hopper_run queue add 3
  board
  locked board.lock queue add 3
  no_state '' queue add 3
}
