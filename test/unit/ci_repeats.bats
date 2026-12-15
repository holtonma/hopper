#!/usr/bin/env bats
# scripts/ci-repeats: does a push to main repeat the run of a train's release PR? (#247)

load '../helpers'

setup() {
  use_temp_home
  use_mock_gh
  export GITHUB_REPOSITORY=o/app
  export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  mkdir "$BATS_TEST_TMPDIR/repo"
  cd "$BATS_TEST_TMPDIR/repo" || return 1
  git init -q -b main .
  save a
  git switch -q -c release/2026-12-15-1
  save b
  RELEASE="$(git rev-parse HEAD)"
  git switch -q main
}

save() { # FILE: a commit that adds it
  echo "$1" >"$1"
  git add "$1"
  git commit -q -m "$1"
}

merge() { # merges the release branch, as GitHub does, and sets MERGE
  git merge -q --no-ff -m merge release/2026-12-15-1
  MERGE="$(git rev-parse HEAD)"
}

runs() { # [JQ EDIT]: what GitHub lists, one good run of the release PR unless edited
  answer api-rest "$(jq -nc --arg sha "$RELEASE" '{workflow_runs: [{head_sha: $sha, event: "pull_request",
    conclusion: "success", head_branch: "release/2026-12-15-1", head_repository: {full_name: "o/app"}}]}
    | '"${1:-.}")"
}

repeats() { run "$REPO_ROOT/scripts/ci-repeats" "$@"; }

@test "ci-repeats: true for a train's merge whose release PR passed" {
  merge
  runs
  repeats "$MERGE"
  assert_success
  assert_output true
  grep -qx "arg=repos/o/app/actions/workflows/ci.yml/runs?head_sha=$RELEASE&event=pull_request&status=success" "$MOCK_GH_LOG"
}

@test "ci-repeats: false for a commit that isn't a merge, without asking GitHub" {
  runs
  repeats "$RELEASE"
  assert_success
  assert_output false
  [ ! -s "$MOCK_GH_LOG" ]
}

@test "ci-repeats: false when main had moved, so the merge has other files" {
  save c
  merge
  runs
  repeats "$MERGE"
  assert_success
  assert_output false
}

@test "ci-repeats: false when main had moved, even if the files are the same" {
  save c
  git rm -q c
  git commit -q -m 'remove c'
  merge
  git diff --quiet "$RELEASE" "$MERGE"
  runs
  repeats "$MERGE"
  assert_success
  assert_output false
}

@test "ci-repeats: false when the merge itself changed a file" {
  merge
  echo other >b
  git commit -q --amend -a -m merge
  runs
  repeats "$(git rev-parse HEAD)"
  assert_success
  assert_output false
}

@test "ci-repeats: false without a good run of the train's own release PR" {
  local edit
  merge
  for edit in '.workflow_runs = []' \
    '.workflow_runs[0].conclusion = "failure"' \
    '.workflow_runs[0].event = "push"' \
    '.workflow_runs[0].head_sha = "0123"' \
    '.workflow_runs[0].head_branch = "fix"' \
    '.workflow_runs[0].head_repository = null' \
    '.workflow_runs[0].head_repository.full_name = "x/app"'; do
    runs "$edit"
    repeats "$MERGE"
    assert_success
    assert_output false
  done
}

@test "ci-repeats: false when GitHub or git can't answer, and it says so" {
  merge
  answer_exit api-rest 1 'HTTP 502'
  repeats "$MERGE"
  assert_success
  assert_line false
  assert_line "ci-repeats: can't read the CI runs of $RELEASE, so the tests run again."
  rm "$MOCK_GH_DIR/api-rest.exit" "$MOCK_GH_DIR/api-rest.err"
  answer api-rest 'not JSON'
  repeats "$MERGE"
  assert_success
  assert_line false
  assert_line "ci-repeats: can't understand GitHub's list of the CI runs of $RELEASE, so the tests run again."
  repeats 0123456789abcdef0123456789abcdef01234567
  assert_success
  assert_line false
}

@test "ci-repeats: refuses anything but one full SHA" {
  repeats
  assert_failure 2
  repeats main
  assert_failure 2
  GITHUB_REPOSITORY='' repeats "$RELEASE"
  assert_failure 2
}
