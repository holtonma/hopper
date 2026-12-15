#!/usr/bin/env bats
# init, doctor, install-skill.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  answer HopperViewer '{"data":{"viewer":{"login":"o"}}}'
}

OWNER_WITH_PROJECT='{"data":{"repositoryOwner":{"id":"U_o","projectsV2":{"nodes":[
  {"id":"P_x","number":2,"title":"Other"},{"id":"P_h","number":5,"title":"Hopper"}]}}}}'

field() { # NAME -> the field from STD_FIELDS
  jq -c --arg n "$1" '.[] | select(.name == $n)' <<<"$STD_FIELDS"
}

inputs() { # OP -> the variables of each --input request to OP
  sed -n "s/^input=//p" "$MOCK_GH_LOG" | jq -c --arg op "$1" 'select(.query == $op) | .variables'
}

@test "init: missing project scope says how to fix it and changes nothing" {
  answer auth-status "  - Token scopes: 'gist', 'repo'"
  run "$HOPPER" init
  assert_failure 1
  assert_output --partial 'gh auth refresh -s project'
  [ ! -e "$XDG_CONFIG_HOME/hopper/config" ]
}

@test "init: not logged in" {
  answer_exit auth-status 1
  run "$HOPPER" init
  assert_failure 1
  assert_output --partial 'gh auth login'
}

@test "init: finds the project by title; complete fields need no writes" {
  answer HopperOwner "$OWNER_WITH_PROJECT"
  with_project '[]'
  run "$HOPPER" init
  assert_success
  assert_output --partial 'found project "Hopper" (#5) of o'
  assert_equal "$(count_op HopperCreateProject)" 0
  assert_equal "$(inputs HopperCreateField)" ""
  assert_equal "$(inputs HopperUpdateOptions)" ""
  run cat "$XDG_CONFIG_HOME/hopper/config"
  assert_output 'owner=o
project=5'
  grep -q '^arg=number=5$' "$MOCK_GH_LOG"
}

@test "init: creates the project and the missing fields" {
  answer HopperOwner '{"data":{"repositoryOwner":{"id":"U_o","projectsV2":{"nodes":[]}}}}'
  answer HopperCreateProject '{"data":{"createProjectV2":{"projectV2":{"id":"P_n","number":7}}}}'
  # A new project has GitHub's Status (Todo, In Progress, Done) and no Priority or Queue.
  with_project '[]' '[{"id": "F_ST", "name": "Status", "dataType": "SINGLE_SELECT", "options": [
    {"id": "s1", "name": "Todo", "color": "GREEN", "description": "x"},
    {"id": "s2", "name": "In Progress", "color": "YELLOW", "description": ""},
    {"id": "s3", "name": "Done", "color": "PURPLE", "description": ""}]}]'
  run "$HOPPER" init --title Hopper
  assert_success
  assert_output --partial 'created project "Hopper" (#7) for o'
  assert_equal "$(inputs HopperCreateField | jq -c '[.name, .type, (.options | if . then map(.name) else null end)]')" \
    '["Priority","SINGLE_SELECT",["P0","P1","P2","P3"]]
["Queue","NUMBER",null]'
  # Existing Status options keep their IDs, colors and descriptions; only the two are added.
  assert_equal "$(inputs HopperUpdateOptions | jq -c .options)" \
    '[{"id":"s1","name":"Todo","color":"GREEN","description":"x"},{"id":"s2","name":"In Progress","color":"YELLOW","description":""},{"id":"s3","name":"Done","color":"PURPLE","description":""},{"name":"Needs you","color":"RED","description":"Waiting on a person"},{"name":"In review","color":"BLUE","description":""}]'
  assert_output --partial 'added to Status: Needs you, In review'
  run cat "$XDG_CONFIG_HOME/hopper/config"
  assert_output 'owner=o
project=7'
}

@test "init: a High/Medium/Low Priority gets P0-P3 added, old options kept" {
  answer HopperOwner "$OWNER_WITH_PROJECT"
  with_project '[{"id": "I1", "ref": "o/app#1", "priority": "High"}]' "$(jq -c '
    map(if .name == "Priority" then .options = [
      {"id": "h", "name": "High", "color": "RED", "description": ""},
      {"id": "m", "name": "Medium", "color": "YELLOW", "description": ""},
      {"id": "l", "name": "Low", "color": "GRAY", "description": ""}] else . end)' <<<"$STD_FIELDS")"
  run "$HOPPER" init
  assert_success
  assert_equal "$(inputs HopperUpdateOptions | jq -c '[.field, (.options | map(.id // .name))]')" \
    '["F_PRI",["h","m","l","P0","P1","P2","P3"]]'
  [ -f "$XDG_CONFIG_HOME/hopper/config" ]
}

@test "init: a partial P0-P3 set gets only the missing ones" {
  answer HopperOwner "$OWNER_WITH_PROJECT"
  with_project '[]' "$(jq -c 'map(if .name == "Priority" then .options |= (map(select(.name == "P0" or .name == "P2")) | map(if .name == "P2" then .name = "p2" else . end)) else . end)' <<<"$STD_FIELDS")"
  run "$HOPPER" init
  assert_success
  assert_equal "$(inputs HopperUpdateOptions | jq -c '.options | map(.id // .name)')" \
    '["o_p0","o_p2","P1","P3"]'
}

@test "init: a text Queue or text Priority stops init without writing anything" {
  for name in Queue Priority; do
    rm -f "$XDG_CONFIG_HOME/hopper/config" "$MOCK_GH_DIR"/.count.*
    : >"$MOCK_GH_LOG"
    answer HopperOwner "$OWNER_WITH_PROJECT"
    with_project '[]' "$(jq -c --arg n "$name" 'map(if .name == $n then {id, name, dataType: "TEXT"} else . end)' <<<"$STD_FIELDS")"
    run "$HOPPER" init
    assert_failure 1
    assert_output --partial "The $name field is TEXT, but Hopper needs"
    assert_output --partial 'Nothing was changed.'
    [ ! -e "$XDG_CONFIG_HOME/hopper/config" ]
    assert_equal "$(inputs HopperCreateField)$(inputs HopperUpdateOptions)" ""
  done
}

@test "init: keeps root and checkout lines already in the config" {
  write_config 'root=~/src' 'owner=old' 'project=1'
  answer HopperOwner "$OWNER_WITH_PROJECT"
  with_project '[]'
  run "$HOPPER" init --owner o
  assert_success
  run cat "$XDG_CONFIG_HOME/hopper/config"
  assert_output 'root=~/src
owner=o
project=5'
}

@test "doctor: all good" {
  write_config owner=o project=5
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  run "$HOPPER" doctor
  assert_success
  assert_output --partial 'ok       gh auth (project scope)'
  assert_output --partial '(1 items)'
  assert_output --partial 'ok       fields: Priority, Status, Queue'
}

@test "doctor: says whether GitHub requires the CI checks of repos with trains, and never fails for it (#106)" {
  local trains="$XDG_STATE_HOME/hopper/trains" unread
  write_config owner=o project=5
  with_project '[]'
  run "$HOPPER" doctor
  assert_success
  refute_output --partial 'CI checks'

  mkdir -p "$trains/o/app" "$trains/o/off"
  echo main >"$trains/o/app/enabled"
  answer HopperDefaultBranch '{"data": {"repository": {"defaultBranchRef": {"name": "main"}}}}'
  cat >"$MOCK_GH_DIR/api-rest.sh" <<'EOF'
case "$*" in
  */rules/branches/*) echo '[]' ;;
  */branches/*) cat "$HOME/branch" ;;
  *) cat "$HOME/settings" ;;
esac
EOF
  cp "$REPO_ROOT/test/fixtures/train/conductor.json" "$HOME/settings"
  echo '{"protection": {"enabled": true, "required_status_checks": {"enforcement_level": "everyone", "contexts": ["lint", "test"]}}}' >"$HOME/branch"
  run "$HOPPER" doctor
  assert_success
  assert_line 'ok       o/app: GitHub requires its CI checks on main'
  refute_output --partial 'o/off'

  echo '{"protection": {"enabled": true, "required_status_checks": {"enforcement_level": "everyone", "contexts": ["lint"]}}}' >"$HOME/branch"
  run "$HOPPER" doctor
  assert_success
  assert_line "warning  o/app: GitHub doesn't require test on main, so a PR can be merged without it; add it to the branch protection of main"

  unread="warning  o/app: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check o/app"
  echo '{"version": 2}' >"$HOME/settings"
  run "$HOPPER" doctor
  assert_success
  assert_line "$unread"
  answer_exit HopperDefaultBranch 1 'gh: Not Found (HTTP 404)'
  run "$HOPPER" doctor
  assert_success
  assert_line "$unread"
}

@test "doctor: warns when a repo's trains need perl and it is missing, and never fails for it (#230)" {
  local trains="$XDG_STATE_HOME/hopper/trains" example="$REPO_ROOT/test/fixtures/train/conductor.json"
  local want='warning  o/app: perl is missing, and deploy.rerun_failed_ci needs it; install perl (apt install perl), or turn the setting off'
  write_config owner=o project=5
  with_project '[]'
  mkdir -p "$trains/o/app"
  echo main >"$trains/o/app/enabled"
  answer HopperDefaultBranch '{"data": {"repository": {"defaultBranchRef": {"name": "main"}}}}'
  cat >"$MOCK_GH_DIR/api-rest.sh" <<'EOF'
case "$*" in
  */rules/branches/* | */branches/*) exit 1 ;;
  *) cat "$HOME/settings" ;;
esac
EOF
  cp "$example" "$HOME/settings"
  without_perl "$HOPPER" doctor
  assert_success
  refute_output --partial perl

  # Also when GitHub's rules can't be read.
  jq '.deploy += {on_merge: "deploy.yml", rerun_failed_ci: true}' "$example" >"$HOME/settings"
  without_perl "$HOPPER" doctor
  assert_success
  assert_line "$want"
  run "$HOPPER" doctor
  assert_success
  refute_output --partial perl
}

@test "doctor: no config, and fields that need init" {
  run "$HOPPER" doctor
  assert_failure 1
  assert_output --partial 'problem  no project configured'
  write_config owner=o project=5
  with_project '[]' "$(jq -c 'map(select(.name != "Queue"))' <<<"$STD_FIELDS")"
  run "$HOPPER" doctor
  assert_failure 1
  assert_output --partial 'fields need setting up: Queue. Run: hopper init'
}

@test "install-skill: links, is idempotent, and won't replace another skill" {
  run "$HOPPER" install-skill
  assert_success
  [ -L "$HOME/.claude/skills/hopper" ]
  [ -f "$HOME/.claude/skills/hopper/SKILL.md" ]
  run "$HOPPER" install-skill
  assert_success
  assert_output --partial 'already installed'
  rm "$HOME/.claude/skills/hopper"
  mkdir -p "$HOME/.claude/skills/hopper"
  run "$HOPPER" install-skill
  assert_failure 1
  assert_output --partial 'a different skill'
}

@test "install-skill --copy, then replacing its own copy" {
  export CLAUDE_CONFIG_DIR="$HOME/cc"
  run "$HOPPER" install-skill --copy
  assert_success
  [ ! -L "$HOME/cc/skills/hopper" ]
  [ -f "$HOME/cc/skills/hopper/SKILL.md" ]
  run "$HOPPER" install-skill
  assert_success
  [ -L "$HOME/cc/skills/hopper" ]
}

@test "help: overall and per command; unknown command" {
  run "$HOPPER" --help
  assert_success
  assert_output --partial 'hopper next'
  refute_output --partial 'review-id'
  run "$HOPPER" queue --help
  assert_success
  assert_line '  hopper queue add [--front] REF... | rm REF... | clear'
  run "$HOPPER" name --help
  assert_success
  assert_line '  hopper name REF                               a short session name for it: repo-keywords'
  run "$HOPPER" frob
  assert_failure 2
  run "$HOPPER" frob --help
  assert_failure 2
  assert_output --partial 'unknown command: frob'
  run "$HOPPER" events --help
  assert_success
}

@test "install-skill records hopper's path as bin= for the plugin's guard, keeping other lines" {
  mkdir -p "$XDG_CONFIG_HOME/hopper"
  printf 'owner=o\nbin=/old/hopper\nproject=1\n' >"$XDG_CONFIG_HOME/hopper/config"
  run "$HOPPER" install-skill
  assert_success
  run "$HOPPER" install-skill
  assert_success
  assert_equal "$(cat "$XDG_CONFIG_HOME/hopper/config")" "owner=o
project=1
bin=$(cd -P "$REPO_ROOT" && pwd -P)/bin/hopper"
}
