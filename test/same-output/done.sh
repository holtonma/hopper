# shellcheck shell=bash
# hopper done, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="done"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_done() {
  board
  record 1 '"lane-1"'
  hopper_run 'done' 1
  hopper_run 'done' 1 --pr 12
  hopper_run 'done' 2 --pr '#12'
  hopper_run 'done' --pr https://github.com/o/app/pull/3 3
  hopper_run 'done' 5
  hopper_run 'done' 5 --pr 5
  hopper_run 'done' 1 --pr ''
}

case_usage() {
  board
  hopper_run 'done'
  hopper_run 'done' 1 2
  hopper_run 'done' 1 --pr
  hopper_run 'done' 1 --pr 0
  hopper_run 'done' 1 --pr x
  hopper_run 'done' 1 --pr '#'
  hopper_run 'done' 1 --pr 'https://x y'
  hopper_run 'done' 1 --pr http://x
  hopper_run 'done' 1 --nope
  hopper_run 'done' x --pr x
  hopper_run 'done' 99
}

case_failures() {
  board
  failing 'HopperProject HopperSetOption HopperClear HopperSetNumber issue-comment' 'done' 2 --pr 12
  no_fields
  hopper_run 'done' 1
  bare_board
  hopper_run 'done' 1
  board
  locked lane-locks/o/app.lock 'done' 1
  no_state /lane-locks/o 'done' 1
}
