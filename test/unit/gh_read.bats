#!/usr/bin/env bats
# gh_read: which failures of gh are tried again, what is printed, and that writes never are (#149).

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  export TMPDIR="$BATS_TEST_TMPDIR/tmp"
  mkdir -p "$TMPDIR"
  . "$REPO_ROOT/lib/hopper/gh.sh"
}

issue_state() { gh_read issue view "$2" -R "$1" --json state -q .state; } # -> OPEN|CLOSED

tries() { grep -c '^--- call' "$MOCK_GH_LOG" || true; }

# Ask for an issue's state while gh fails with this error: sets status, and TRIES.
fail_with() { # STDERR
  : >"$MOCK_GH_LOG"
  answer_exit issue-view 1 "$1"
  run --separate-stderr issue_state o/app 1
  TRIES="$(tries)"
}

@test "tried again: the connection, timeouts and 5xx" {
  local said
  while IFS= read -r said; do
    fail_with "$said"
    assert_equal "$said: $status after $TRIES" "$said: 75 after 3"
    assert_equal "$stderr" "$said"
  done <<'EOS'
Post "https://api.github.com/graphql": net/http: TLS handshake timeout
Post "https://api.github.com/graphql": dial tcp: lookup api.github.com: no such host
dial tcp 140.82.112.6:443: i/o timeout
dial tcp 140.82.112.6:443: connect: connection refused
read tcp 10.0.0.2:5000->140.82.112.6:443: read: connection reset by peer
dial tcp: lookup api.github.com: Temporary failure in name resolution
connect: network is unreachable
connect: no route to host
write: broken pipe
http2: client connection lost
context deadline exceeded
Post "https://api.github.com/graphql": EOF
unexpected EOF
error connecting to api.github.com
gh: HTTP 502
gh: Server Error (HTTP 503)
gh: Something went wrong while executing your query. This may be the result of a timeout, or it could be a GitHub bug.
EOS
}

@test "not tried again: an answer about the request, and anything else" {
  local said
  while IFS= read -r said; do
    fail_with "$said"
    assert_equal "$said: $status after $TRIES" "$said: 1 after 1"
    assert_equal "$stderr" "$said"
  done <<'EOS'
gh: Not Found (HTTP 404)
gh: Bad credentials (HTTP 401)
gh: timeout (HTTP 403)
gh: timeout (http 403)
gh: Timeout (Http 401)
GraphQL: Could not resolve to a Repository with the name 'o/timeout'. (repository)
not logged in
geoffrey
EOS
}

@test "only the last try's output is printed, byte for byte, and no file stays behind" {
  printf 'a\0b\n\n' >"$MOCK_GH_DIR/api-rest.2.raw"
  answer api-rest.1 'half a page'
  answer_exit api-rest.1 1 'unexpected EOF'
  gh_settings_file o/app main >"$BATS_TEST_TMPDIR/got" 2>"$BATS_TEST_TMPDIR/err"
  cmp "$BATS_TEST_TMPDIR/got" "$MOCK_GH_DIR/api-rest.2.raw"
  [ ! -s "$BATS_TEST_TMPDIR/err" ]
  assert_equal "$(tries)" 2
  fail_with 'gh: HTTP 502'
  assert_equal "$(ls -A "$TMPDIR")" ''
}

@test "an answer that can't be passed on whole is a failure" {
  answer issue-view '{"state":"OPEN"}'
  # stdout is open for reading only, so every write to it fails.
  run issue_state o/app 1
  assert_output OPEN
  local rc=0
  issue_state o/app 1 1</dev/null 2>/dev/null || rc=$?
  assert_equal "$rc" 1
  rc=0
  answer_exit issue-view 1 'gh: HTTP 502'
  issue_state o/app 1 1</dev/null 2>/dev/null || rc=$?
  assert_equal "$rc" 75
  assert_equal "$(ls -A "$TMPDIR")" ''
}

@test "no temporary folder: an error that says so, without asking GitHub" {
  TMPDIR="$BATS_TEST_TMPDIR/none" run issue_state o/app 1
  assert_failure 1
  assert_output --partial "can't make a temporary folder in $BATS_TEST_TMPDIR/none"
  assert_equal "$(tries)" 0
}

@test "writes are sent once" {
  answer_exit HopperCreateProject 1 'gh: HTTP 502'
  run gh_create_project O Hopper
  assert_failure 1
  assert_equal "$(tries)" 1
  answer_exit HopperCreateField 1 'unexpected EOF'
  run gh_create_field P Queue NUMBER null
  assert_failure 1
  assert_equal "$(tries)" 2
  answer_exit run-cancel 1 'unexpected EOF'
  run gh_run_cancel o/app 1
  assert_failure 1
  assert_equal "$(tries)" 3
}

@test "the waits: HOPPER_RETRY_SECONDS and then twice that; 2 when it isn't a whole number below 10000" {
  local set
  sleep() { printf '%s ' "$1" >>"$BATS_TEST_TMPDIR/slept"; }
  for set in 2 5 08 x 10000 99999999999 ''; do
    : >"$BATS_TEST_TMPDIR/slept"
    HOPPER_RETRY_SECONDS="$set" fail_with 'gh: HTTP 502'
    if [ "$set" = 5 ]; then
      assert_equal "$(cat "$BATS_TEST_TMPDIR/slept")" '5 10 '
    else
      assert_equal "$(cat "$BATS_TEST_TMPDIR/slept")" '2 4 '
    fi
  done
}

@test "what gh says ends its line, so the next message starts its own (#154)" {
  local said
  answer_exit issue-view 1
  for said in 'gh: no' $'gh: no\n' $'one\ntwo' ''; do
    printf '%s' "$said" >"$MOCK_GH_DIR/issue-view.err"
    issue_state o/app 1 2>"$BATS_TEST_TMPDIR/said" || true
    printf '%s' "${said%$'\n'}${said:+$'\n'}" >"$BATS_TEST_TMPDIR/want"
    cmp "$BATS_TEST_TMPDIR/want" "$BATS_TEST_TMPDIR/said"
  done
}
