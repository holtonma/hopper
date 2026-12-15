# shellcheck shell=bash
# hopper train stop, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train stop"

# When the Go program fails, hopper's shell does it, so a wrong program looks right here:
# test/unit/cli_build.bats asks the program itself.

case_stop() {
  use_mock_gh
  hopper_run train stop O/App --reason 'a <reason> & "more"'
  hopper_run train stop o/app
  hopper_run train stop --reason 'all of them' --all
  hopper_run train stop --all --all
  hopper_run train stop o/web --reason ''
  hopper_run train stop o/api --reason $'two\nlines é\n\n'
  hopper_run train stop o/old --reason --all
  hopper_run train stop o/bad --reason $'\xff'
  hopper_run events --json
}

case_arguments() {
  use_mock_gh
  hopper_run train stop
  hopper_run train stop --reason x
  hopper_run train stop o/app --reason
  hopper_run train stop o/app --all
  hopper_run train stop o/app o/web
  hopper_run train stop 'o/app#1'
  hopper_run train stop ''
  hopper_run train stop o/app -x
}

case_cannot_write() {
  use_mock_gh
  mkdir -p "$XDG_STATE_HOME/hopper"
  : >"$XDG_STATE_HOME/hopper/trains"
  hopper_run train stop o/app
  differs_like stderr "*hopper: can't create *" "hopper: can't create $XDG_STATE_HOME/hopper/trains/o/app" \
    "without mkdir's own message before ours"
}
