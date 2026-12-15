#!/usr/bin/env bats
# How the train guard is started (lib/hopper/guard.sh, plugin/bin/hopper-guard): whatever goes wrong
# must end in exit 2, because Claude Code goes ahead on every other code (#94).
# shellcheck disable=SC2030,SC2031 # each test is a subshell of its own

load '../helpers'
bats_require_minimum_version 1.5.0

# A copy of hopper with its own cli/ folder, and a fake go on PATH that builds $PROGRAM.
setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  COPY="$(cd "$BATS_TEST_TMPDIR" && pwd -P)/copy"
  BUILD="$COPY/.build"
  FAKES="$BATS_TEST_TMPDIR/fakes"
  export LOG="$BATS_TEST_TMPDIR/go.log" PROGRAM="$BATS_TEST_TMPDIR/program"
  mkdir -p "$COPY/cli" "$FAKES"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$COPY/"
  : >"$COPY/cli/main.go"
  touch -t 202601010000 "$COPY/cli" "$COPY/cli/main.go"
  cat >"$FAKES/go" <<'GO'
#!/bin/bash
[ ! -e "$LOG.broken" ] || { echo 'main.go:1: broken' >&2; exit 1; }
while [ -e "$LOG.slow" ]; do sleep 0.1; done
while [ "$1" != -o ]; do shift; done
cp "$PROGRAM" "$2"
GO
  chmod +x "$FAKES/go"
  export PATH="$FAKES:$PATH"
  # shellcheck disable=SC2016 # for the program to expand
  program 'echo "asked: $*" >&2; cat >&2'
}

program() { # BASH-TEXT
  printf '#!/bin/bash\n%s\n' "$1" >"$PROGRAM"
  chmod +x "$PROGRAM"
}

guard() { run --separate-stderr "$COPY/bin/hopper" train guard "$@" <<<'the input'; }

# Run the guard as if this machine had no go on PATH.
guard_without_go() {
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr bash -c 'command() { if [ "${2:-}" = go ]; then return 1; fi; builtin command "$@"; }
    export -f command; exec "$@"' _ "$COPY/bin/hopper" train guard <<<'the input'
}

refused_unchecked() {
  assert_equal "$status" 2
  assert_output ''
  [[ "$stderr" == *"hopper: the release-train guard couldn't check this command; ask the owner."* ]] || false
}

@test "the other train commands in Go keep their exit codes, and the guard's failures still end in 2 (#94)" {
  local code
  for code in 1 3; do
    rm -rf "$BUILD"
    program "exit $code"
    run --separate-stderr "$COPY/bin/hopper" train validate
    assert_equal "$status" "$code"
    guard
    refused_unchecked
  done
}

@test "the guard's program gets stdin and the arguments, and its 0 and 2 come through (#94)" {
  guard
  assert_success
  assert_output ''
  assert_equal "$stderr" $'asked: train-guard\nthe input' # nothing about the build
  guard extra 'a b'
  assert_equal "$stderr" $'asked: train-guard extra a b\nthe input'
  rm -r "$BUILD"
  program 'echo "hopper: no" >&2; exit 2'
  guard
  assert_equal "$status" 2
  assert_equal "$stderr" 'hopper: no'
}

@test "a program that fails in any other way refuses (#94)" {
  local how
  # shellcheck disable=SC2016 # for the program to expand
  for how in 'exit 1' 'exit 3' 'exit 127' 'kill -KILL $$' 'kill -TERM $$' 'kill -SEGV $$'; do
    rm -rf "$BUILD"
    program "$how"
    guard
    refused_unchecked
  done
}

@test "a program that can't be run refuses (#94)" {
  guard
  printf 'not a program' >"$BUILD/hopper-cli"
  printf '\177ELF' >"$BUILD/hopper-cli"
  guard
  refused_unchecked
}

@test "no Go and no build refuses, and says what to do (#94)" {
  guard_without_go
  refused_unchecked
  [[ "$stderr" == *'hopper needs Go for this: install it'* ]] || false
  guard
  guard_without_go # built: Go isn't needed
  assert_success
}

@test "a failed build refuses, also when there is an older program (#94)" {
  guard
  touch -t 203001010000 "$COPY/cli/main.go"
  touch "$LOG.broken"
  guard
  refused_unchecked
  [[ "$stderr" == *'main.go:1: broken'* ]] || false
}

@test "a checkout that can't be written in refuses (#94)" {
  : >"$BUILD"
  guard
  refused_unchecked
}

@test "a slow build refuses in time, goes on, and leaves nothing behind (#94)" {
  export TMPDIR="$BATS_TEST_TMPDIR/tmp"
  mkdir "$TMPDIR"
  sed 's/^GUARD_BUILD_SECONDS=45 /GUARD_BUILD_SECONDS=1 /' "$REPO_ROOT/lib/hopper/guard.sh" >"$COPY/lib/hopper/guard.sh"
  run grep -c '^GUARD_BUILD_SECONDS=1 ' "$COPY/lib/hopper/guard.sh"
  assert_output 1
  touch "$LOG.slow"
  guard # run waits for every copy of its pipes, so this also proves that the build holds none
  assert_equal "$status" 2
  assert_equal "$stderr" 'hopper: hopper is building its guard; run the command again in a minute.'
  rm "$LOG.slow"
  wait_for_file "$BUILD/go-path"
  guard
  assert_success
  assert_equal "$(find "$TMPDIR" -type f)" ''
}

@test "without its own shell files, train guard refuses (#94)" {
  rm "$COPY/lib/hopper/guard.sh"
  guard
  assert_equal "$status" 2
  rm "$COPY/lib/hopper/go.sh"
  guard
  assert_equal "$status" 2
  rm "$COPY/lib/hopper/cmd_train.sh"
  guard
  refused_unchecked
  rm -r "${COPY:?}/lib"
  guard
  refused_unchecked
}

@test "train guard --help is help (#94)" {
  guard --help
  assert_success
  assert_line --partial 'hopper train guard'
}

@test "hopper-guard: a hopper that fails in any way refuses (#94)" {
  local how
  # shellcheck disable=SC2016 # for the program to expand
  for how in 'exit 1' 'exit 2' 'exit 126' 'kill -KILL $$'; do
    program "$how"
    HOPPER_BIN="$PROGRAM" run "$REPO_ROOT/plugin/bin/hopper-guard" <<<'the input'
    assert_equal "$status" 2
  done
  program 'exit 0'
  HOPPER_BIN="$PROGRAM" run "$REPO_ROOT/plugin/bin/hopper-guard" <<<'the input'
  assert_success
}
