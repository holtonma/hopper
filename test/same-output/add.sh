# shellcheck shell=bash
# hopper add, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="add"
# shellcheck source=changes.bash
. "${BASH_SOURCE[0]%/*}/changes.bash"

case_refs() {
  board
  hopper_run add 11
  hopper_run add '#12' o/web#13 --priority p1
  hopper_run add 1 2 5 6
  hopper_run add O/APP#1 --priority P3
  hopper_run add 6 11 --priority P0
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"I_new","fieldValueByName":{"name":"In Progress"}}}}}'
  hopper_run add 14
  hopper_run add 14 --priority P2
}

case_bulk() {
  board
  answer api-rest '[{"number": 1}, {"number": 21}, {"number": 22, "pull_request": {}}, {"number": 23}]'
  hopper_run add --repo o/app --open
  hopper_run add --priority P2 --repo O/App --open
  failing 'HopperAdd HopperAdd.2 HopperItemId.2 HopperSetOption.2' add --repo o/app --open
  answer api-rest '[{"number": 5, "user": {"login": "dependabot[bot]"}}, {"number": 31, "user": {"login": "dependabot[bot]"}}, {"number": 32, "user": {"login": "x"}}]'
  hopper_run add --repo o/app --dependabot
  answer api-rest '[]'
  hopper_run add --repo o/app --dependabot --open
  failing api-rest add --repo o/app --open
  failing api-rest add --repo o/app --dependabot
}

case_usage() {
  board
  hopper_run add
  hopper_run add ''
  hopper_run add 1 0
  hopper_run add 11 o/app#x
  hopper_run add a/b/c#1
  hopper_run add --priority
  hopper_run add 11 --priority P4
  hopper_run add --repo
  hopper_run add --repo x --open
  hopper_run add --repo o/app
  hopper_run add --open
  hopper_run add --repo o/app --open 1
  hopper_run add --nope
  hopper_run add 11 --help
  answer_exit repo-view 1
  hopper_run add 11
  mv "$XDG_CONFIG_HOME/hopper/config" "$XDG_CONFIG_HOME/hopper/no-config"
  hopper_run add o/app#11
}

case_failures() {
  board
  failing 'HopperItemId HopperAdd HopperSetOption HopperProject' add 11 12 --priority P1
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":null}}}'
  hopper_run add 11
  no_fields
  hopper_run add 11
  bare_board
  hopper_run add 11
  hopper_run add 1 --priority P1
}

# The item is on the board, and a later write fails (#229).
case_half_added() {
  local was
  board
  answer api-rest '[{"number": 1}, {"number": 21}, {"number": 23}]'
  for was in null '{"name": "todo"}' '{"name": "Backlog"}' '{"name": "In Progress"}'; do
    answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"I_new","fieldValueByName":'"$was"'}}}}'
    failing 'HopperSetOption.1 HopperSetOption.2 HopperSetOption.3 HopperSetOption.4' add 11 12 --priority P1
    failing 'HopperSetOption.1 HopperSetOption.2' add 11 12
    failing 'HopperSetOption.1 HopperSetOption.2 HopperSetOption.4' add --repo o/app --open --priority P2
    failing 'HopperSetOption.1 HopperSetOption.2' add --repo o/app --open
  done
  failing HopperSetOption add 1 6 --priority P0
}

case_no_priority() {
  board "$ITEMS" "$(jq 'map(select(.name != "Priority"))' <<<"$STD_FIELDS")"
  hopper_run add 11 --priority P0
  hopper_run add 1 --priority P0
  hopper_run add 11
  board "$ITEMS" "$(jq 'map(if .name == "Priority" then .options |= map(select(.name != "P0")) else . end)' <<<"$STD_FIELDS")"
  hopper_run add 11 --priority P0
  hopper_run add 1 --priority P0
  hopper_run add 11 --priority P1
}

case_locks() {
  board
  locked lane-locks/o/app.lock add 11
  locked lanes/o/app.lock add 11
  no_state /lane-locks/o add 11
}
