# shellcheck shell=bash
# hopper train budget, for scripts/same-output. The file it writes is compared too.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; always is in trains.bash
COMMAND="train budget"
# shellcheck source=trains.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/trains.bash"

case_arguments() {
  repo_folder o/app "$always"
  hopper_run train budget
  hopper_run train budget o/app
  hopper_run train budget o/app ''
  hopper_run train budget o/app 1 2
  hopper_run train budget 'o/app#1' 1
  hopper_run train budget 3 o/app
  hopper_run train budget o/app x
  hopper_run train budget o/app 1.5
  hopper_run train budget o/app -1
  hopper_run train budget o/app --x
  hopper_run train budget --clear
  hopper_run train budget o/app 1 --clear
  hopper_run train budget o/app nope --clear
  hopper_run train budget o/none 1
}

case_set_and_clear() {
  local n
  repo_folder o/app "$always | .trains.per_day = 10 | .windows.timezone = \"Pacific/Kiritimati\""
  for n in 3 0 10 11 99 08 003; do
    hopper_run train budget O/App "$n"
    hopper_run train status o/app --json
  done
  hopper_run train budget --clear O/App
  hopper_run train budget o/app --clear
  hopper_run train budget 2 --clear
  hopper_run train status o/app
}

case_damaged_settings() {
  repo_folder o/app
  echo nope >"$TRAINS/o/app/settings.json"
  hopper_run train budget o/app 1
  differs_like stderr '*' "hopper: the settings kept for o/app can't be read; run hopper train check o/app first." "jq's errors are now one sentence"
}
