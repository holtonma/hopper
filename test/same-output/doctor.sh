# shellcheck shell=bash
# hopper doctor, for scripts/same-output: its checks, and the lines about repos with release trains (#99, #347).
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

case_setup() {
  use_mock_gh
  hopper_run doctor
  hopper_run doctor x
  write_config owner=o project=1
  answer_exit HopperProject 1 'gh: no'
  hopper_run doctor
  answer_exit HopperProject 0
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  hopper_run doctor
  with_project '[]' "$(jq 'map(select(.name != "Queue"))' <<<"$STD_FIELDS")"
  hopper_run doctor
  with_project '[]' "$(jq 'map(if .name == "Queue" then .dataType = "TEXT" else . end)' <<<"$STD_FIELDS")"
  hopper_run doctor
  write_config owner=o project=x
  hopper_run doctor
  write_config owner=o project=1
  answer auth-status "  - Token scopes: 'gist', 'repo'"
  hopper_run doctor
}
