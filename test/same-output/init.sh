# shellcheck shell=bash
# hopper init, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="init"

OWNER='{"data":{"repositoryOwner":{"id":"U_o","projectsV2":{"nodes":[
  {"id":"P_x","number":2,"title":"Other"},{"id":"P_h","number":5,"title":"Hopper"},{"id":"P_g","number":3,"title":"Hopper"}]}}}}'
NEW_STATUS='[{"id": "F_ST", "name": "Status", "dataType": "SINGLE_SELECT", "options": [
  {"id": "s1", "name": "Todo", "color": "GREEN", "description": "x"},
  {"id": "s2", "name": "In Progress", "color": "YELLOW", "description": ""},
  {"id": "s3", "name": "Done", "color": "PURPLE", "description": ""}]}]'

case_found() {
  use_mock_gh
  answer HopperViewer '{"data":{"viewer":{"login":"o"}}}'
  answer HopperOwner "$OWNER"
  with_project '[]'
  hopper_run init
  write_config '# mine' 'owner=x' 'project=9' 'bin=/b' '' 'last'
  hopper_run init --owner o
  hopper_run init --title Other --owner o
}

case_created() {
  use_mock_gh
  answer HopperViewer '{"data":{"viewer":{"login":"me"}}}'
  answer HopperOwner '{"data":{"repositoryOwner":{"id":"U_o","projectsV2":{"nodes":[]}}}}'
  answer HopperCreateProject '{"data":{"createProjectV2":{"projectV2":{"id":"P_n","number":7}}}}'
  with_project '[]' "$NEW_STATUS"
  hopper_run init --title 'My "board"'
  with_project '[]' "$(jq '.[0].options |= .[:1]' <<<"$NEW_STATUS")"
  hopper_run init
}

case_fields() {
  use_mock_gh
  answer HopperOwner "$OWNER"
  with_project '[]' '[{"id": "F", "name": "Priority", "dataType": "TEXT"}, {"id": "G", "name": "Queue", "dataType": "SINGLE_SELECT", "options": []}]'
  hopper_run init --owner o
  with_project '[]' "$(jq 'map(select(.name != "Queue"))' <<<"$STD_FIELDS")"
  answer_exit HopperCreateField 1 'gh: no'
  hopper_run init --owner o
  with_project '[]' "$(jq 'map(if .name == "Priority" then .options |= .[:2] else . end)' <<<"$STD_FIELDS")"
  answer_exit HopperUpdateOptions 1 'gh: no'
  hopper_run init --owner o
}

case_fails() {
  use_mock_gh
  hopper_run init --owner
  hopper_run init --title
  hopper_run init --title ''
  hopper_run init --x
  answer_exit HopperViewer 1 'gh: no'
  hopper_run init
  answer HopperViewer '{"data":{}}'
  answer_exit HopperViewer 0
  hopper_run init
  answer_exit HopperOwner 1 'gh: no'
  hopper_run init --owner o
  answer_exit HopperOwner 0
  answer HopperOwner '{"data":{"repositoryOwner":{"projectsV2":{"nodes":[]}}}}'
  hopper_run init --owner o
  answer HopperOwner '{"data":{"repositoryOwner":{"id":"U_o","projectsV2":{"nodes":[]}}}}'
  answer_exit HopperCreateProject 1 'gh: no'
  hopper_run init --owner o
  answer HopperOwner "$OWNER"
  answer_exit HopperProject 1 'gh: no'
  hopper_run init --owner o
  answer_exit auth-status 1 'not logged in'
  hopper_run init --owner o
  answer_exit auth-status 0
  answer auth-status "  - Token scopes: 'gist', 'repo'"
  hopper_run init --owner o
}
