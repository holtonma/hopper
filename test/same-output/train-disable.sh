# shellcheck shell=bash
# hopper train disable, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train disable"

case_disable() {
  use_mock_gh
  local dir="$XDG_STATE_HOME/hopper/trains/o/app"
  mkdir -p "$dir/runs/20261210-1"
  echo main | tee "$dir/enabled" "$dir/block" "$dir/stop" >/dev/null
  hopper_run train disable O/App
  hopper_run train disable o/app
  echo main >"$dir/enabled" # without a block list
  hopper_run train disable o/app
  mkdir "$dir/enabled"
  hopper_run train disable o/app
}

case_arguments() {
  use_mock_gh
  hopper_run train disable
  hopper_run train disable --all
  hopper_run train disable o/app --all
  hopper_run train disable o/app --reason x
  hopper_run train disable --reason
  hopper_run train disable o/app o/web
  hopper_run train disable app
  hopper_run train disable -x
}
