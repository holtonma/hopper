# shellcheck shell=bash
# hopper train report, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train report"
# shellcheck source=trains.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/trains.bash"

case_arguments() {
  hopper_run train report
  hopper_run train report ''
  hopper_run train report o/app 20261210-1 x
  hopper_run train report 'O/App#1'
  hopper_run train report --json
  hopper_run train report o/app nope
  hopper_run train report o/app 20261210-1x
  hopper_run train report o/app ../20261210-1
}

case_reports() {
  local id
  hopper_run train report o/app
  for id in 20261210-2 20261210-10 20261211-1; do mkdir -p "$TRAINS/o/app/runs/$id"; done
  hopper_run train report o/app
  printf '# two\n\nno line end é \xff' >"$TRAINS/o/app/runs/20261210-2/report.md"
  hopper_run train report O/App
  printf '# ten\n\n\n' >"$TRAINS/o/app/runs/20261210-10/report.md"
  hopper_run train report o/app
  hopper_run train report o/app ''
  hopper_run train report O/App 20261210-2
  hopper_run train report o/app 20261211-1
  hopper_run train report o/app 20261212-1
}
