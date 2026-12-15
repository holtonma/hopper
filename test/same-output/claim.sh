# shellcheck shell=bash
# hopper claim, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="claim"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_claim() {
  board
  hopper_run claim 1
  hopper_run claim --lane lane-1 3
  hopper_run claim 4 --lane lane-1
  hopper_run claim 5
  hopper_run claim 6
  hopper_run claim o/web#9 --force
  export REX_BLOCK=block:1
  hopper_run claim 1
  export HOPPER_LANE=h REX_PAIR_LANE=2
  hopper_run claim 7
  hopper_run claim 1 --lane block:1
}

case_taken() {
  board '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2", "status": "In Progress", "state": "CLOSED"},
    {"id": "I3", "ref": "o/app#3", "status": "Todo"}]'
  record 1 '"lane-1"'
  record 2 '"lane-1"'
  record 3 '"lane-1"'
  hopper_run claim 1 --lane lane-2
  hopper_run claim 1
  hopper_run claim 1 --lane lane-1
  hopper_run claim 2 --lane lane-2
  record 1 '"lane-1"'
  hopper_run claim 3 --lane lane-2
  hopper_run claim 1 --lane lane-2 --force
  record 1 '"bad name"'
  hopper_run claim 1
  record 1 null
  hopper_run claim 1
}

case_usage() {
  board
  hopper_run claim
  hopper_run claim 1 2
  hopper_run claim 1 --lane
  hopper_run claim 1 --lane 'a b'
  hopper_run claim 1 --lane ''
  hopper_run claim 1 --nope
  hopper_run claim x
  hopper_run claim 99
}

case_failures() {
  board
  failing 'HopperProject HopperSetOption issue-edit' claim 1
  failing 'issue-reopen HopperSetOption' claim 4
  failing pr-edit claim 5
  no_fields
  hopper_run claim 1
  bare_board
  hopper_run claim 4
  mkdir -p "$XDG_STATE_HOME/hopper/lanes/O"
  : >"$XDG_STATE_HOME/hopper/lanes/o/web" # no folder for the records
  board
  hopper_run claim o/web#9
  locked lane-locks/o/app.lock claim 1 --lane lane-1
  locked lanes/o/app.lock claim 1 --lane lane-1
  no_state /lane-locks/o claim 1
}
