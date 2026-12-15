#!/usr/bin/env bats
# hopper's own release-train settings, and the site its trains verify.

load '../helpers'

SETTINGS="$REPO_ROOT/.hopper/conductor.json"
SHA=0123456789abcdef0123456789abcdef01234567

setup() { use_temp_home; }

@test "own trains: the committed settings are valid" {
  run "$HOPPER" train validate "$SETTINGS"
  assert_success
  assert_output ok
}

@test "own trains: every guard file exists and is excluded" {
  local p
  for p in 'plugin/hooks/*' plugin/bin/hopper-guard lib/hopper/guard.sh; do
    run jq -e --arg p "$p" '.exclusions.paths | index($p) != null' "$SETTINGS"
    assert_success
  done
  [ -f "$REPO_ROOT/plugin/hooks/hooks.json" ]
  [ -f "$REPO_ROOT/plugin/bin/hopper-guard" ]
  [ -f "$REPO_ROOT/lib/hopper/guard.sh" ]
}

@test "own trains: the deploy workflow exists" {
  [ -f "$REPO_ROOT/.github/workflows/$(jq -r .deploy.on_merge "$SETTINGS")" ]
}

@test "own trains: a busy queue for Mac runners doesn't end a good train (#247)" {
  run jq -e '.ci.timeout_minutes >= 90' "$SETTINGS"
  assert_success
}

@test "own trains: nothing needs the Mac checks on main, which CI leaves out there (#247)" {
  run jq -e '(.deploy.none // false) == false and (.deploy.rerun_failed_ci // false) == false' "$SETTINGS"
  assert_success
}

@test "build-site: writes the commit, health and an index page" {
  run "$REPO_ROOT/scripts/build-site" "$SHA" "$BATS_TEST_TMPDIR/site"
  assert_success
  assert_equal "$(cat "$BATS_TEST_TMPDIR/site/version")" "$SHA"
  assert_equal "$(cat "$BATS_TEST_TMPDIR/site/health")" ok
  grep -q "$SHA" "$BATS_TEST_TMPDIR/site/index.html"
}

@test "build-site: refuses a short commit and an existing folder" {
  run "$REPO_ROOT/scripts/build-site" abc1234 "$BATS_TEST_TMPDIR/site"
  assert_equal "$status" 2
  [ ! -e "$BATS_TEST_TMPDIR/site" ]
  mkdir "$BATS_TEST_TMPDIR/site"
  run "$REPO_ROOT/scripts/build-site" "$SHA" "$BATS_TEST_TMPDIR/site"
  assert_equal "$status" 1
}
