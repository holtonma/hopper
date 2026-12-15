# shellcheck shell=bash
# hopper queue clear, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="queue clear"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_clear() {
  board
  hopper_run queue clear
  board '[{"id": "I1", "ref": "o/app#1"}]'
  hopper_run queue clear
}

case_usage() {
  board
  hopper_run queue clear 1
  hopper_run queue nope
  hopper_run queue show
  hopper_run queue --all
}

case_failures() {
  board
  failing 'HopperProject HopperClear' queue clear
  no_fields
  hopper_run queue clear
  bare_board
  hopper_run queue clear
  board
  locked board.lock queue clear
  no_state '' queue clear
}
