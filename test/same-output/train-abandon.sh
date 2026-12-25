# shellcheck shell=bash
# hopper train abandon, for scripts/same-output (#344).
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train abandon"
# shellcheck source=train-open.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/train-open.bash"

case_arguments() {
  board
  hopper_run train abandon
  hopper_run train abandon o/app
  hopper_run train abandon o/app "$ID" x
  hopper_run train abandon app "$ID"
  hopper_run train abandon 'o/app#1' "$ID"
  hopper_run train abandon o/app 12
  hopper_run train abandon o/app "$ID"x
  hopper_run train abandon o/app --json
  hopper_run train abandon o/other "$ID"
  repo_folder o/app
  hopper_run train abandon O/App "$ID"
}

case_abandon() {
  board
  repo_folder o/app
  open_train
  hopper_run train abandon O/App "$ID"
  hopper_run train abandon o/app "$ID"
  open_train '.status = "shipped"'
  hopper_run train abandon o/app "$ID"
}

case_merged() {
  board
  repo_folder o/app
  open_train '.merge = "abc"'
  hopper_run train abandon o/app "$ID"
  open_train '.phase = "merge"'
  hopper_run train abandon o/app "$ID"
  open_train '.merge = false | .phase = "ci"'
  hopper_run train abandon o/app "$ID"
}

# The review sent it back when one of its own cars was bumped before CI; one bumped while it was assembled was
# never its car. A PR that won't close is only noted.
case_cause() {
  board
  repo_folder o/app
  answer_exit pr-close 1 'not found'
  open_train '.bumped = [{pr: "o/app#302", item: "o/app#4", reason: "r"}]'
  hopper_run train abandon o/app "$ID"
  open_train '.bumped = [{pr: "o/app#399", item: "o/app#9", reason: "r"}]'
  hopper_run train abandon o/app "$ID"
  open_train '.bumped = [{pr: "o/app#302"}] | .phase = "ci" | .settings.notify.push = true'
  hopper_run train abandon o/app "$ID"
}

case_odd_states() {
  board
  repo_folder o/app
  mkdir -p "$TRAINS/o/app/runs/$ID"
  printf 'not json\n' >"$TRAINS/o/app/runs/$ID/state.json"
  hopper_run train abandon o/app "$ID"
  differs stderr "jq: parse error: Invalid numeric literal at line 1, column 4
jq: parse error: Invalid numeric literal at line 1, column 4
hopper: train $ID of o/app is already ." "hopper: train $ID of o/app is already ." "jq said why it couldn't read the state; Go has no jq"
  printf '{"status": null}\n' >"$TRAINS/o/app/runs/$ID/state.json"
  hopper_run train abandon o/app "$ID"
}
