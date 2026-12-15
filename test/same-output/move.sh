# shellcheck shell=bash
# hopper move, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="move"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_move() {
  board
  hopper_run move 5 --top
  hopper_run move 5 --before 3
  hopper_run move 3 --before 5
  hopper_run move 5 --before 1
  hopper_run move 2 --before O/app#3
  hopper_run move 1 --after 2
  hopper_run move 1 --after 3
  hopper_run move 7 --after 3
  hopper_run move o/web#9 --after 4
}

case_usage() {
  board
  hopper_run move
  hopper_run move 1
  hopper_run move --top
  hopper_run move 1 --before
  hopper_run move 1 --after x
  hopper_run move 1 --top --before 2
  hopper_run move 1 --before 2 --top
  hopper_run move 1 --before O/APP#1
  hopper_run move 1 2 --top
  hopper_run move 1 --nope
  hopper_run move 99 --top
  hopper_run move 1 --before 99
}

case_failures() {
  board
  failing 'HopperMove HopperProject' move 1 --top
  failing 'HopperMove HopperSetOption' move 1 --after 2
  failing HopperClear move 1 --after 3
  no_fields
  hopper_run move 1 --after 2
  bare_board
  hopper_run move 1 --after 3
  hopper_run move 1 --after 2
  board
  locked board.lock move 1 --top
  no_state '' move 1 --top
}
