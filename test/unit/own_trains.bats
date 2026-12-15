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

@test "own trains: the guard's Go code and its library are excluded too (#94)" {
  local p
  for p in 'cli/internal/guard/*' cli/go.mod cli/go.sum; do
    run jq -e --arg p "$p" '.exclusions.paths | index($p) != null' "$SETTINGS"
    assert_success
  done
  [ -f "$REPO_ROOT/cli/internal/guard/guard.go" ]
  [ -f "$REPO_ROOT/cli/go.sum" ]
}

@test "own trains: the deploy workflow exists" {
  [ -f "$REPO_ROOT/.github/workflows/$(jq -r .deploy.on_merge "$SETTINGS")" ]
}

# The Nth step of the deploy workflow that uses ACTION, one trimmed line each, without comments.
pages_step() { # ACTION N
  awk -v action="uses: $1@" -v n="$2" '
    function flush() { if (index(step, action) && ++seen == n) printf "%s", step; step = "" }
    /^ *#/ { next }
    /^      - / { flush() }
    { sub(/^ *(- )?/, ""); step = step $0 "\n" }
    END { flush() }' "$REPO_ROOT/.github/workflows/pages.yml"
}

# shellcheck disable=SC2016 # the expression is GitHub's, not the shell's
@test "own trains: each attempt of the deploy has its own artifact (#251)" {
  local name='github-pages-${{ github.run_attempt }}'
  # A re-run uploads again, and deploy-pages fails when the run has two artifacts of one name.
  pages_step actions/upload-pages-artifact 1 | grep -qxF "name: $name"
  pages_step actions/deploy-pages 1 | grep -qxF "artifact_name: $name"
  pages_step actions/deploy-pages 2 | grep -qxF "artifact_name: $name"
  run pages_step actions/upload-pages-artifact 2
  assert_output ''
}

@test "own trains: a failed deploy is tried once more, and then fails the run (#251)" {
  local first second
  first="$(pages_step actions/deploy-pages 1)"
  second="$(pages_step actions/deploy-pages 2)"
  grep -qxF 'id: deploy' <<<"$first"
  grep -qxF 'continue-on-error: true' <<<"$first"
  grep -qxF "if: steps.deploy.outcome == 'failure'" <<<"$second"
  run grep -F continue-on-error <<<"$second"
  assert_failure
  assert_equal "$(grep '^uses:' <<<"$second")" "$(grep '^uses:' <<<"$first")"
  run pages_step actions/deploy-pages 3
  assert_output ''
}

@test "own trains: both tries of the deploy fit in the time a train waits for it (#251)" {
  local n ms total=0
  for n in 1 2; do
    ms="$(pages_step actions/deploy-pages "$n" | sed -n 's/^timeout: //p')"
    [ -n "$ms" ]
    total=$((total + ms))
  done
  [ "$total" -lt $(($(jq .deploy.timeout_minutes "$SETTINGS") * 60000)) ]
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
