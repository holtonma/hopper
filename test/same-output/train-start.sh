# shellcheck shell=bash
# hopper train start, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train start"

case_start() {
  use_mock_gh
  local trains="$XDG_STATE_HOME/hopper/trains"
  mkdir -p "$trains/o/app"
  echo why | tee "$trains/o/app/stop" >"$trains/stop-all"
  hopper_run train start O/App
  hopper_run train start o/app
  hopper_run train start --all
  hopper_run train start --all
  hopper_run events --json
}

case_arguments() {
  use_mock_gh
  hopper_run train start
  hopper_run train start o/app --reason x
  hopper_run train start o/app --reason ''
  hopper_run train start o/app --all
  hopper_run train start o/app o/web
  hopper_run train start app
  hopper_run train start -x
}
