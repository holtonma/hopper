# shellcheck shell=bash
# hopper set, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="set"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_set() {
  board
  hopper_run set 1 --priority p0
  hopper_run set --priority P3 O/APP#2
  hopper_run set 6 --priority P1
  hopper_run set 99 --priority P1
  failing 'HopperSetOption HopperProject' set 1 --priority P2
  no_fields
  hopper_run set 1 --priority P2
  bare_board
  hopper_run set 1 --priority P2
}

case_usage() {
  board
  hopper_run set
  hopper_run set 1
  hopper_run set --priority P1
  hopper_run set 1 --priority
  hopper_run set 1 --priority high
  hopper_run set 1 2 --priority P1
  hopper_run set 1 --nope
  hopper_run set x --priority P1
}
