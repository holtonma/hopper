# shellcheck shell=bash
# hopper hold, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="hold"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_until() {
  board
  record 2 '"lane-1"'
  hopper_run hold 2 --until 1
  hopper_run hold 1 --until 2 o/web#9 O/App#2
  hopper_run hold 1 --until 2
  hopper_run hold O/APP#3 --until 1
  hopper_run hold 3 --until 1 2
  hopper_run hold 7 --until o/web#9
  hopper_run hold 1 --until 3
  hopper_run hold 1 --until 1
  hopper_run hold 1 --until 4
  hopper_run hold 1 --until 5
  hopper_run hold 5 --until 1
  hopper_run hold 4 --until 1
  hopper_run hold 6 --until 1
}

case_clear() {
  board
  hopper_run hold 3 --clear
  hopper_run hold 7 --clear
  hopper_run hold 1 --clear
  hopper_run hold 99 --clear
  failing 'HopperUnblock HopperProject' hold 3 --clear
}

case_usage() {
  board
  hopper_run hold
  hopper_run hold 1
  hopper_run hold --until 2
  hopper_run hold 1 --until
  hopper_run hold 1 --until 2 --clear
  hopper_run hold 1 2 --until 3
  hopper_run hold 1 --nope
  hopper_run hold 1 --until x
  hopper_run hold x --until 1
  hopper_run hold 99 --until 1
  hopper_run hold 1 --until 99
}

case_failures() {
  board
  failing 'HopperBlock HopperSetOption' hold 2 --until 1
  no_fields
  hopper_run hold 2 --until 1
  bare_board
  hopper_run hold 2 --until 1
  board
  locked lane-locks/o/app.lock hold 2 --until 1
  no_state /lane-locks/o hold 2 --until 1
}
