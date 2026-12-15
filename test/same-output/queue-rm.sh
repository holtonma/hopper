# shellcheck shell=bash
# hopper queue rm, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="queue rm"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_rm() {
  board
  hopper_run queue rm 2
  hopper_run queue rm 1 3 O/app#5
  hopper_run queue rm 3
  hopper_run queue rm 3 7
  hopper_run queue rm 1 1
  hopper_run queue rm 2 1 5 o/web#9
}

case_failures() {
  board
  hopper_run queue rm
  hopper_run queue rm x
  hopper_run queue rm 1 99
  failing 'HopperProject HopperClear HopperSetNumber' queue rm 2
  no_fields
  hopper_run queue rm 2
  bare_board
  hopper_run queue rm 2
  board
  locked board.lock queue rm 2
  no_state '' queue rm 2
}
