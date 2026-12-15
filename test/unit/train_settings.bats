#!/usr/bin/env bats
# hopper train validate and hopper train window: the settings file, offline.

load '../helpers'

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() { use_temp_home; }

# The example with a jq edit applied, written to a temp file whose path is printed.
variant() { # JQ-EDIT
  jq "$1" "$EXAMPLE" >"$BATS_TEST_TMPDIR/c.json"
  printf '%s' "$BATS_TEST_TMPDIR/c.json"
}

@test "validate: the example is valid" {
  run "$HOPPER" train validate "$EXAMPLE"
  assert_success
  assert_output ok
  run "$HOPPER" train validate "$EXAMPLE" --json
  assert_success
  assert_equal "$(jq -c . <<<"$output")" '{"ok":true,"errors":[]}'
}

@test "validate: lanes.reviewers is one list, instead of reviewer and fallback (#218)" {
  run "$HOPPER" train validate "$(variant '.lanes = {count: 5, reviewers: ["agy", "codex", "agy-claude", "claude"]}')"
  assert_success
  assert_output ok
}

@test "validate: the default file is .hopper/conductor.json at the repo root" {
  git init -q "$HOME/app"
  mkdir -p "$HOME/app/.hopper" "$HOME/app/sub"
  cp "$EXAMPLE" "$HOME/app/.hopper/conductor.json"
  cd "$HOME/app/sub"
  run "$HOPPER" train validate
  assert_success
  rm "$HOME/app/.hopper/conductor.json"
  run "$HOPPER" train validate
  assert_failure 1
  assert_output --partial "no settings file"
}

@test "validate: each rule has its own message, and all problems are listed" {
  local f
  while IFS='|' read -r edit msg; do
    f="$(variant "$edit")"
    run "$HOPPER" train validate "$f"
    assert_failure 1
    assert_output --partial "$msg"
  done <<'CASES'
.version = 2|version must be 1
.colour = 1|settings: unknown key "colour"
del(.ci)|settings: missing "ci"
.lanes.count = 0|lanes.count must be a whole number from 1 to 20
.lanes.count = 2.5|lanes.count must be a whole number from 1 to 20
.lanes.reviewer = "Codex!"|lanes.reviewer must be a reviewer name
.lanes.fallback = "agy"|lanes.fallback must be a list of reviewer names
.lanes.reviewers = ["agy"]|use lanes.reviewers alone
.lanes = {count: 1}|lanes: missing "reviewers"
.lanes = {count: 1, reviewers: []}|lanes.reviewers must be a non-empty list of reviewer names
.lanes = {count: 1, reviewers: ["agy", "codex", "agy"]}|the reviewer agy is there more than once
.lanes = {count: 1, reviewers: ["agy", "gemini"]}|gemini is not a reviewer that rex-pair has; use agy, agy-claude, claude, codex
.lanes.fallback = ["codex"]|the reviewer codex is there more than once
.trains.per_day = 51|trains.per_day must be a whole number from 1 to 50
.trains.every_hours = 0|trains.every_hours must be a number above 0
.windows.timezone = "Mars/Olympus"|not a time zone this machine knows: Mars/Olympus
.windows.timezone = "../../etc/passwd"|not a time zone this machine knows: ../../etc/passwd
.windows.open = []|windows.open must be a non-empty list
.windows.open[0].days = ["monday"]|windows.open[0].days must be a non-empty list of mon
.windows.open[0].from = "20:00"|windows.open[0]: from must be before to
.windows.open[0].to = "8pm"|windows.open[0]: from and to must be HH:MM
.windows.blackouts[0].to = "2027-04-01T00:00"|windows.blackouts[0]: from must be before to
.windows.blackouts[0].from = "April 8"|windows.blackouts[0]: from and to must be YYYY-MM-DDTHH:MM
.tests = ["make check"]|tests must be a non-empty list of commands
.ci.required = []|ci.required must be a non-empty list of check names
.deploy.command = "bin/deploy"|deploy.command must be a list of words
.deploy.verify.health_url = "http://x"|deploy.verify.health_url must be an https:// URL
.deploy.verify.pages = ["ftp://x"]|deploy.verify.pages must be a list of https:// URLs
.deploy.verify.grace_minutes = 0|deploy.verify.grace_minutes must be a whole number from 1 to 180
.deploy.verify.grace_minutes = 181|deploy.verify.grace_minutes must be a whole number from 1 to 180
.deploy.verify.grace_minutes = "3"|deploy.verify.grace_minutes must be a whole number from 1 to 180
.post_deploy = [["git", ""]]|post_deploy must be a list of commands
.exclusions.paths = "app/*"|exclusions.paths must be a list of path patterns
.exclusions.dependabot_major = "yes"|exclusions.dependabot_major must be true or false
.exclusions.migrations.forbid = [1]|exclusions.migrations.forbid must be a list of words
.guard.block = [""]|guard.block must be a list of command texts
.notify.push = "yes"|notify.push must be true or false
CASES
  f="$(variant '.version = 2 | .lanes.count = 99')"
  run "$HOPPER" train validate "$f" --json
  assert_failure 1
  assert_equal "$(jq -r '.errors | length' <<<"$output")" 2
}

@test "validate: env takes folders for PATH and variables, both optional (#54)" {
  local edit
  while IFS= read -r edit; do
    run "$HOPPER" train validate "$(variant ".env = $edit")"
    assert_success
    assert_output ok
  done <<'CASES'
{"path_prepend": ["~/.asdf/shims", "/opt/x y/bin"], "set": {"ANDROID_HOME": "~/sdk", "_A1": "", "KEY_FILE": "a=b"}}
{"path_prepend": ["~/bin"]}
{"set": {"CI": "1"}}
{"path_prepend": [], "set": {}}
{}
CASES
}

@test "validate: env refuses bad shapes, secrets and reserved names, and never shows a value (#54)" {
  local edit msg
  while IFS='|' read -r edit msg; do
    run "$HOPPER" train validate "$(variant ".env = $edit")"
    assert_failure 1
    assert_output --partial "$msg"
    refute_output --partial hunter2
  done <<'CASES'
[]|env must be an object
{"path": []}|env: unknown key "path"
{"path_prepend": "~/bin"}|env.path_prepend must be a list of folders
{"path_prepend": ["bin"]}|env.path_prepend must be a list of folders
{"path_prepend": ["~x/bin"]}|env.path_prepend must be a list of folders
{"path_prepend": ["/a:/b"]}|env.path_prepend must be a list of folders
{"path_prepend": ["/a\n"]}|env.path_prepend must be a list of folders
{"set": ["A=1"]}|env.set must be an object
{"set": {"lower": "hunter2"}}|env.set: "lower" must be a name like
{"set": {"A=B": "hunter2"}}|env.set: "A=B" must be a name like
{"set": {"FOO\n": "hunter2"}}|env.set: "FOO\n" must be a name like
{"set": {"FOO": "hunter2\n"}}|env.set: the value of "FOO" must be one line of text
{"set": {"FOO": 1}}|env.set: the value of "FOO" must be one line of text
{"set": {"PATH": "hunter2"}}|use env.path_prepend
{"set": {"API_KEY": "hunter2"}}|API_KEY looks like a secret
{"set": {"DEPLOY_TOKEN": "hunter2"}}|DEPLOY_TOKEN looks like a secret
{"set": {"DB_PASSWORD": "hunter2"}}|DB_PASSWORD looks like a secret
{"set": {"MY_SECRET": "hunter2"}}|MY_SECRET looks like a secret
{"set": {"HOME": "/x"}}|HOME is reserved
{"set": {"HOPPER_X": "1"}}|HOPPER_X is reserved
{"set": {"HOPPER_SLOT": "1"}}|HOPPER_SLOT is reserved
{"set": {"GH_HOST": "x"}}|GH_HOST is reserved
{"set": {"GIT_DIR": "/x"}}|GIT_DIR is reserved
{"set": {"XDG_STATE_HOME": "/x"}}|XDG_STATE_HOME is reserved
{"set": {"BASH_ENV": "/x"}}|BASH_ENV is reserved
{"set": {"UID": "0"}}|UID is reserved
CASES
}

@test "validate: not JSON, or not an object" {
  printf '{nope' >"$BATS_TEST_TMPDIR/bad.json"
  run "$HOPPER" train validate "$BATS_TEST_TMPDIR/bad.json"
  assert_failure 1
  assert_output 'the settings are not valid JSON'
  printf '[1]' >"$BATS_TEST_TMPDIR/bad.json"
  run "$HOPPER" train validate "$BATS_TEST_TMPDIR/bad.json"
  assert_output 'the settings must be a JSON object'
}

# Epoch seconds for a New York local time (EST in January, EDT in April).
@test "window: open inside, closed before and after, on the wrong day, and in a blackout" {
  # 2027-01-06 is a Wednesday. 15:00Z is 10:00 in New York.
  run "$HOPPER" train window "$EXAMPLE" --at 1799247600
  assert_success
  assert_output open
  # 12:30Z is 07:30 local: before the window.
  run "$HOPPER" train window "$EXAMPLE" --at 1799238600
  assert_output 'closed: outside the deploy windows (wed 07:30 America/New_York)'
  # 01:30Z Thursday is 20:30 Wednesday local: after it, and still Wednesday there.
  run "$HOPPER" train window "$EXAMPLE" --at 1799285400
  assert_output 'closed: outside the deploy windows (wed 20:30 America/New_York)'
  # 2027-01-09 is a Saturday: 15:00Z.
  run "$HOPPER" train window "$EXAMPLE" --at 1799506800
  assert_output 'closed: outside the deploy windows (sat 10:00 America/New_York)'
  # 2027-04-09 (Friday) 14:00Z is 10:00 EDT, inside the Masters blackout.
  run "$HOPPER" train window "$EXAMPLE" --at 1807279200
  assert_output 'closed: blackout (Masters) until 2027-04-11T20:00 America/New_York'
}

@test "window: a window may end at 24:00 to cover the whole day" {
  run "$HOPPER" train window "$(variant '.windows.open = [{"days": ["wed"], "from": "00:00", "to": "24:00"}]')" --at 1799283540
  assert_output open # 23:59 local
}

@test "window: bad arguments and invalid settings" {
  run "$HOPPER" train window "$EXAMPLE"
  assert_failure 2
  run "$HOPPER" train window "$EXAMPLE" --at soon
  assert_failure 2
  run "$HOPPER" train window "$(variant '.version = 3')" --at 1
  assert_failure 1
}

@test "validate: the departure keys (#17), valid and invalid" {
  run "$HOPPER" train validate "$(variant '.deploy.on_merge = "deploy-production.yml"
    | .deploy.rollback = ["gh", "workflow", "run", "deploy.yml", "-f", "sha={sha}"]
    | .deploy.command = ["bin/deploy", "--sha", "{sha}"]
    | .deploy.timeout_minutes = 20 | .deploy.verify.grace_minutes = 180 | .ci.timeout_minutes = 90
    | .trains.review = false | .trains.bump_after_failed = 3 | .trains.hold_on = "any"')"
  assert_success
  run "$HOPPER" train validate "$(variant '.deploy.on_merge = "../x.sh"
    | .deploy.rollback = "bin/rollback"
    | .deploy.timeout_minutes = 0 | .ci.timeout_minutes = 241
    | .trains.review = "yes" | .trains.bump_after_failed = 6 | .trains.hold_on = "low"')"
  assert_failure 1
  assert_line 'deploy.on_merge must be a workflow file name like deploy.yml'
  assert_line 'deploy.rollback must be a list of words, with {sha} for the commit to go back to'
  assert_line 'deploy.timeout_minutes must be a whole number from 1 to 180'
  assert_line 'ci.timeout_minutes must be a whole number from 1 to 240'
  assert_line 'trains.review must be true or false'
  assert_line 'trains.hold_on must be "danger" or "any"'
  assert_line 'trains.bump_after_failed must be a whole number from 1 to 5'
}

@test "validate: merge rules are exact paths with a known rule, and need the train's review (#66)" {
  run "$HOPPER" train validate "$(variant '.trains.merge_rules = {"db/schema.rb": "rails-schema"}')"
  assert_success
  run "$HOPPER" train validate "$(variant '.trains.merge_rules = {} | .trains.review = false')"
  assert_success
  run "$HOPPER" train validate "$(variant '.trains.merge_rules = {"/x": "rails-schema", "a/../b": "rails-schema", "": "rails-schema",
    "a//b": "rails-schema", "a\nb": "rails-schema", "ok.md": "union", "n.md": 1} | .trains.review = false')"
  assert_failure 1
  local p
  for p in /x a/../b '' a//b 'a\nb'; do
    assert_line "trains.merge_rules: \"$p\" must be the path of one file in the repo, like db/schema.rb"
  done
  assert_line 'trains.merge_rules: the rule of "ok.md" must be rails-schema'
  assert_line 'trains.merge_rules: the rule of "n.md" must be rails-schema'
  assert_line "trains.merge_rules needs trains.review: only the train's review reads what the rules merged"
  run "$HOPPER" train validate "$(variant '.trains.merge_rules = ["db/schema.rb"] | .trains.review = false')"
  assert_failure 1
  assert_output 'trains.merge_rules must be an object of paths and rules, like {"db/schema.rb": "rails-schema"}'
}

@test "validate: {sha} is the only placeholder, and needs words before it" {
  run "$HOPPER" train validate "$(variant '.deploy.command = ["{sha}"] | .deploy.rollback = ["-f", "{sha}"]')"
  assert_failure 1
  assert_line 'deploy.command needs words before its {sha}'
  assert_line 'deploy.rollback needs words before its {sha}'
  run "$HOPPER" train validate "$(variant '.deploy.command = ["bin/deploy", "{ref}"]')"
  assert_failure 1
  assert_line 'deploy.command: the only placeholder is {sha}'
}

@test "block strings: cut at {sha}, trailing flags dropped, rollback added; check and enable agree" {
  local s
  s="$(jq -c '.deploy.command = ["gh", "workflow", "run", "deploy-production.yml", "-R", "o/app", "-f", "sha={sha}"]
    | .deploy.rollback = ["bin/rollback", "--field", "to={sha}"] | .guard.block = ["kamal deploy"]' "$EXAMPLE")"
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; block_strings "$2"' _ "$REPO_ROOT" "$s"
  assert_success
  assert_output 'gh workflow run deploy-production.yml -R o/app
bin/rollback
kamal deploy'
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"
    block_strings "$(jq -c ".deploy.command = [\"bin/deploy\", \"-F\", \"x={sha}\"]" <<<"$2")"' _ "$REPO_ROOT" "$s"
  assert_line --index 0 'bin/deploy'
}

@test "dependabot_major false is honored (regression: jq's // treated false as missing)" {
  run bash -c 'grep -c "dependabot_major != false" "$1/lib/hopper/cmd_train.sh"' _ "$REPO_ROOT"
  assert_output 1
}

@test "train review IDs keep the train ID whole, shortening only the repo" {
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; . "$1/lib/hopper/cmd_depart.sh"
    train_review_id "o/$(printf "r%.0s" $(seq 60))" 20261210-12' _ "$REPO_ROOT"
  assert_success
  [ "${#output}" -le 64 ]
  [[ "$output" == train-o-r*r-20261210-12 ]]
}

@test "validate: deploy.rerun_failed_ci needs deploy.on_merge (#110)" {
  run "$HOPPER" train validate "$(variant '.deploy += {on_merge: "deploy.yml", rerun_failed_ci: true}')"
  assert_success
  run "$HOPPER" train validate "$(variant 'del(.deploy.on_merge) | .deploy.rerun_failed_ci = false')"
  assert_success
  run "$HOPPER" train validate "$(variant 'del(.deploy.on_merge) | .deploy.rerun_failed_ci = true')"
  assert_failure 1
  assert_output 'deploy.rerun_failed_ci needs deploy.on_merge: CI is re-run only while that workflow waits for it'
  run "$HOPPER" train validate "$(variant '.deploy += {on_merge: "deploy.yml", rerun_failed_ci: "yes"}')"
  assert_failure 1
  assert_output 'deploy.rerun_failed_ci must be true or false'
}

@test "validate: deploy.none stands alone, and is never assumed (#86)" {
  local key edit
  run "$HOPPER" train validate "$(variant '.deploy = {none: true}')"
  assert_success
  for key in command verify on_merge rerun_failed_ci rollback timeout_minutes; do
    # shellcheck disable=SC2016 # $d is jq's
    edit='(.deploy + {on_merge: "d.yml", rerun_failed_ci: true, rollback: ["x"], timeout_minutes: 5}) as $d | .deploy = {none: true, KEY: $d.KEY}'
    run "$HOPPER" train validate "$(variant "${edit//KEY/$key}")"
    assert_failure 1
    assert_output "deploy.none can't be combined with deploy.$key; remove deploy.$key (or deploy.none, when the repo has somewhere to deploy)"
  done
  run "$HOPPER" train validate "$(variant '.deploy.none = false')"
  assert_failure 1
  assert_output 'deploy.none must be true; leave it out for a repo that deploys'
  run "$HOPPER" train validate "$(variant 'del(.deploy)')"
  assert_output 'settings: missing "deploy"'
  run "$HOPPER" train validate "$(variant '.deploy = {}')"
  assert_line 'deploy: missing "command"'
  assert_line 'deploy: missing "verify"'
}

@test "block strings: with deploy.none, only guard.block (#86)" {
  run bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; block_strings "$2"' _ "$REPO_ROOT" \
    "$(jq -c '.deploy = {none: true}' "$EXAMPLE")"
  assert_success
  assert_output 'kamal deploy'
}
