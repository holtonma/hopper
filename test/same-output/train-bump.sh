# shellcheck shell=bash
# hopper train bump, for scripts/same-output (#344).
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train bump"
# shellcheck source=train-open.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/train-open.bash"

case_arguments() {
  board
  hopper_run train bump
  hopper_run train bump o/app
  hopper_run train bump o/app 302
  hopper_run train bump o/app 302 --train
  hopper_run train bump o/app 302 --train "$ID"
  hopper_run train bump o/app 302 --train "$ID" --reason
  hopper_run train bump o/app 302 --reason r
  hopper_run train bump o/app 302 3 --train "$ID" --reason r
  hopper_run train bump o/app -x
  hopper_run train bump app 302 --train "$ID" --reason r
  hopper_run train bump o/app x --train "$ID" --reason r
  hopper_run train bump o/app 302 --train x --reason r
  hopper_run train bump o/app 302 --train "$ID" --reason ''
  hopper_run train bump '' o/app 302 --train "$ID" --reason r
  hopper_run train bump o/other 302 --train "$ID" --reason r
  repo_folder o/app
  hopper_run train bump o/app 302 --train "$ID" --reason r
}

case_bump() {
  board
  repo_folder o/app
  open_train
  hopper_run train bump o/app 999 --train "$ID" --reason r
  hopper_run train bump --reason "$(printf 'races with 301\nmore')" O/App --train "$ID" 0302
  open_train '.phase = "ci" | .settings.notify.push = true | .bumped = null'
  hopper_run train bump o/app 301 --train "$ID" --reason 'after CI'
  open_train '.phase = "gate" | del(.settings)'
  hopper_run train bump o/app 301 --train "$ID" --reason -x --reason last
}

# The board can't be written: the bump is only noted.
case_board_fails() {
  board
  repo_folder o/app
  open_train
  answer_exit HopperProject 1 'down'
  hopper_run train bump o/app 302 --train "$ID" --reason r
}

case_odd_states() {
  board
  repo_folder o/app
  mkdir -p "$TRAINS/o/app/runs/$ID"
  printf 'not json\n' >"$TRAINS/o/app/runs/$ID/state.json"
  hopper_run train bump o/app 302 --train "$ID" --reason r
  differs stderr "jq: parse error: Invalid numeric literal at line 1, column 4
hopper: o/app#302 isn't a car of train $ID." "hopper: o/app#302 isn't a car of train $ID." "jq said why it couldn't read the state; Go has no jq"
}
