# shellcheck shell=bash
# hopper status, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="status"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_every_status() {
  local n s
  board
  for n in 1 3 4 5; do
    for s in todo in-progress needs-you in-review 'done' 'Needs You'; do
      record "$n" '"lane-1"'
      hopper_run status "$n" "$s"
      hopper_run status "$n" "$s" --comment "$(printf 'One\n\ttwo \140x\140 é')"
    done
  done
  hopper_run status 6 'done' --no-close
  hopper_run status 1 'done' --no-close
  hopper_run status --no-close 1 --comment x 'done'
  hopper_run status 7 todo
  hopper_run status 2 needs-you --comment "$(printf 'é%.0s' {1..201})"
  hopper_run status 2 needs-you --comment "$(printf 'x%.0s' {1..200})"
}

case_usage() {
  board
  hopper_run status
  hopper_run status 1
  hopper_run status 1 nope
  hopper_run status 1 waiting
  hopper_run status 1 todo x
  hopper_run status 1 todo --comment
  hopper_run status 1 todo --no-close
  hopper_run status 1 todo --nope
  hopper_run status x todo
  hopper_run status 99 todo
}

case_failures() {
  board
  failing 'HopperProject HopperSetOption issue-comment' status 1 needs-you --comment x
  failing pr-comment status 5 needs-you --comment x
  failing 'issue-reopen issue-comment' status 4 todo --comment x
  failing issue-close status 1 'done'
  answer issue-view '{"state": "CLOSED"}'
  failing issue-close status 1 'done'
  failing 'issue-comment HopperSetOption' status 1 'done' --comment x
  no_fields
  hopper_run status 1 todo
  bare_board
  hopper_run status 4 todo
}

case_locks() {
  board
  locked lane-locks/o/app.lock status 1 needs-you
  locked lanes/o/app.lock status 1 todo
  no_state /lane-locks/o status 1 todo
}
