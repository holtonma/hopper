#!/usr/bin/env bats
# Handing a command over to hopper's Go program: building it on first use and after a change
# (lib/hopper/go.sh), and what happens when that can't be done (#92).
# shellcheck disable=SC2030,SC2031 # each test is a subshell of its own

load '../helpers'
bats_require_minimum_version 1.5.0

# A copy of hopper with its own cli/ folder, and a fake go on PATH that logs its arguments and
# builds a program that says which build it is and what it was asked.
setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  COPY="$(cd "$BATS_TEST_TMPDIR" && pwd -P)/copy"
  BUILD="$COPY/.build"
  FAKES="$BATS_TEST_TMPDIR/fakes"
  export LOG="$BATS_TEST_TMPDIR/go.log"
  mkdir -p "$COPY/cli/internal" "$FAKES"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$COPY/"
  : >"$COPY/cli/main.go"
  : >"$COPY/cli/internal/x.go"
  find "$COPY/cli" -exec touch -t 202601010000 {} +
  : >"$LOG"
  cat >"$FAKES/go" <<'GO'
#!/bin/bash
printf 'go %s\n' "$*" >>"$LOG"
[ ! -e "$LOG.broken" ] || { echo 'main.go:1: broken' >&2; exit 1; }
echo 'go says something'
[ ! -e "$LOG.slow" ] || sleep 1
[ -z "${LOCK:-}" ] || [ ! -e "$LOCK" ] || echo 'built under the lock' >>"$LOG"
[ ! -e "$LOG.edit" ] || { sleep 1.1; touch "$EDIT"; sleep 1.1; }
while [ "$1" != -o ]; do shift; done
printf '#!/bin/bash\nprintf "built: %%s\\n" "$*"\n' >"$2"
chmod +x "$2"
GO
  chmod +x "$FAKES/go"
  export PATH="$FAKES:$PATH"
}
events() { run --separate-stderr "$COPY/bin/hopper" events "$@"; }
builds() { grep -c '^go ' "$LOG" || true; }
# Run COMMAND as if this machine had no go on PATH.
without_go() { # COMMAND...
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr bash -c 'command() { if [ "${2:-}" = go ]; then return 1; fi; builtin command "$@"; }
    export -f command; exec "$@"' _ "$@"
}

@test "events is handed to the Go program with its arguments, built on first use (#92)" {
  events --since 3 --kind 'a b' --json
  assert_success
  assert_output 'built: events --since 3 --kind a b --json'
  [[ "$stderr" == 'hopper: building its Go program.'*'go says something' ]] || false
  local new
  new="$(sed -n 's/^go build .* -o \([^ ]*\) \.$/\1/p' "$LOG")"
  assert_equal "$(cat "$LOG")" "go build -C $COPY/cli -trimpath -buildvcs=false -o $new ."
  [[ "$new" == "$BUILD/hopper-cli.new."* ]] || false
  assert_equal "$(cd "$BUILD" && printf '%s ' *)" 'go-path hopper-cli '
  events
  assert_equal "$stderr" ''
  assert_equal "$(builds)" 1
}

@test "it is built again only when cli/ changed (#92)" {
  events
  touch -t 203001010000 "$COPY/cli/internal/x.go" # changed
  events
  assert_equal "$(builds)" 2
  touch -t 202601010000 "$COPY/cli/internal/x.go"
  events
  assert_equal "$(builds)" 2
  rm "$COPY/cli/internal/x.go" # deleted
  touch -t 203001010000 "$COPY/cli/internal"
  events
  assert_equal "$(builds)" 3
  touch -t 202601010000 "$COPY/cli/internal"
  mv "$COPY" "$COPY-2" # the program moves with its checkout
  COPY="$COPY-2"
  events
  assert_success
  assert_equal "$(builds)" 3
}

@test "an edit made during a build is built the next time (#92)" {
  export EDIT="$COPY/cli/main.go"
  touch "$LOG.edit"
  events
  assert_success
  rm "$LOG.edit"
  events
  assert_equal "$(builds)" 2
}

@test "a failed build runs nothing, says so, and leaves the last program (#92)" {
  events
  touch -t 203001010000 "$COPY/cli/main.go"
  touch "$LOG.broken"
  events --json
  assert_failure 1
  assert_output ''
  [[ "$stderr" == *'main.go:1: broken'*"hopper: couldn't build hopper's Go program (see above); fix that and run the command again." ]] || false
  assert_equal "$(cd "$BUILD" && printf '%s ' *)" 'go-path hopper-cli '
}

@test "without Go it says how to get it, unless the program is built (#92)" {
  without_go "$COPY/bin/hopper" events
  assert_failure 1
  assert_output ''
  assert_equal "$stderr" 'hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.'
  events
  without_go "$COPY/bin/hopper" events
  assert_success
  assert_equal "$stderr" ''
}

@test "a run with a short PATH builds with the go of the last build (#92)" {
  events
  touch -t 203001010000 "$COPY/cli/main.go"
  without_go "$COPY/bin/hopper" events
  assert_success
  assert_equal "$(builds)" 2
  rm "$FAKES/go"
  without_go "$COPY/bin/hopper" events
  assert_failure 1
  [[ "$stderr" == *'hopper needs Go for this'* ]] || false
}

@test "two first uses at once both work (#92)" {
  touch "$LOG.slow"
  "$COPY/bin/hopper" events one >"$BATS_TEST_TMPDIR/one" 2>/dev/null &
  local other=$!
  events two
  assert_success
  assert_output 'built: events two'
  wait "$other"
  assert_equal "$(cat "$BATS_TEST_TMPDIR/one")" 'built: events one'
  assert_equal "$(cd "$BUILD" && printf '%s ' *)" 'go-path hopper-cli '
}

@test "a checkout that can't be written in says so (#92)" {
  : >"$BUILD"
  events
  assert_failure 1
  assert_equal "$stderr" "hopper: can't write in $BUILD, where hopper builds its Go program; check its permissions."
}

@test "a command whose event can't be recorded still succeeds, and says so (#92)" {
  without_go "$COPY/bin/hopper" train stop o/app --reason why
  assert_success
  assert_output 'stopped o/app: why'
  [[ "$stderr" == *"hopper needs Go for this"*"hopper: couldn't record the stopped event." ]] || false
}

@test "a lane builds the program before it takes the lanes' lock, and claims without it too (#92)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo"}]'
  answer HopperLaneItems '{"data":{"nodes":[]}}'
  export LOCK="$XDG_STATE_HOME/hopper/lanes/o/app.lock"
  run --separate-stderr "$COPY/bin/hopper" lane next o/app --claim --json
  assert_success
  assert_equal "$(builds)" 1
  run grep 'under the lock' "$LOG"
  assert_failure 1
  rm -r "$BUILD"
  without_go "$COPY/bin/hopper" lane next o/app --claim --json
  assert_success
  assert_equal "$(jq -c '[.ref, .claimed]' <<<"$output")" '["o/app#1",true]'
  [[ "$stderr" == *"couldn't record the claimed event"* ]] || false
  [ ! -e "$LOCK" ]
}

@test "shell commands hand their events to the Go program (#92)" {
  events
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\nprintf "[%%s]" "$@" >>"$LOG.asked"\n' >"$BUILD/hopper-cli"
  # shellcheck disable=SC2016 # no expansion is the point
  run "$COPY/bin/hopper" train stop o/app --reason 'a "b" $c'
  assert_success
  # shellcheck disable=SC2016
  assert_equal "$(cat "$LOG.asked")" '[events-append][stopped][o/app][][departures stopped for o/app: a "b" $c][][]'
}

@test "help and other commands need no Go program (#92)" {
  local args
  for args in 'events --help' 'events --json -h' --version 'train status --all'; do
    # shellcheck disable=SC2086 # one word per argument
    without_go "$COPY/bin/hopper" $args
    assert_success
    assert_equal "$stderr" ''
  done
  without_go "$COPY/bin/hopper" events --help
  assert_line --partial 'hopper events [--since N]'
  [ ! -e "$BUILD" ]
}

@test "how shell commands append is no command of hopper's own (#92)" {
  run "$HOPPER" events append
  assert_failure 2
  assert_output 'hopper: unknown option for events: append (see hopper --help)'
  use_mock_gh
  run "$HOPPER" events-append k o/app '' text '' ''
  assert_failure 2
  assert_output 'hopper: unknown command: events-append (see hopper --help)'
  [ ! -e "$XDG_STATE_HOME/hopper/events.jsonl" ]
}

@test "doctor says whether events can run, and never fails for it (#92)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[]'
  run "$COPY/bin/hopper" doctor
  assert_success
  assert_line 'ok       events (built on first use)'
  without_go "$COPY/bin/hopper" doctor
  assert_success
  assert_line 'note     hopper events, and so notifications, need Go (brew install go, or https://go.dev/dl)'
  events
  run "$COPY/bin/hopper" doctor
  assert_line 'ok       events (built)'
}

@test "in shell, only the statusline and the map's display read the events log (#92)" {
  # The log is a record: a command that decides something must ask GitHub (#56). The rest of
  # the proof is cli/rules_test.go.
  run bash -c 'cd "$1" && grep -rnE "events_file|events\.jsonl" bin lib | grep -vE "^lib/hopper/events\.sh:"' _ "$REPO_ROOT"
  assert_equal "${#lines[@]}" 2
  assert_line --partial 'lib/hopper/cmd_depart.sh:'
  assert_line --regexp '^lib/hopper/cmd_map\.sh:.* --events "\$\(events_file\)" '
  run sed -n '/^cmd_train_statusline()/,/^}/p' "$REPO_ROOT/lib/hopper/cmd_depart.sh"
  assert_line --partial 'events_file'
}
