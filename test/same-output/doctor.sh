# shellcheck shell=bash
# The lines of hopper doctor about repos with release trains, for scripts/same-output. doctor itself is shell; it
# asks the Go program for them (#99).
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="doctor"
# shellcheck source=gate.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/gate.bash"

case_trains() {
  gate
  github
  hopper_run doctor
  rules test
  hopper_run doctor
  rules none
  hopper_run doctor
  settings '.ci.required = ["none"]'
  hopper_run doctor
  echo '{}' >"$MOCK_GH_DIR/rules"
  hopper_run doctor
  settings '.version = 2'
  hopper_run doctor
  echo 'gh: no' >"$MOCK_GH_DIR/settings.fails"
  hopper_run doctor
  answer_exit HopperDefaultBranch 1 'gh: no'
  repo_folder o/web
  hopper_run doctor
  no_git
}
