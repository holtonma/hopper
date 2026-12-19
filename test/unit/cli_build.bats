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

@test "lane next, checkout-state, worktree and worktree prune are handed over (#97, #282)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  local args all=('lane next o/app --claim --json' 'lane next' 'checkout-state' 'checkout-state . --json' 'worktree'
    'worktree o/app#1 --dir .' 'worktree prune' 'worktree prune --remove x' 'worktree prune --report')
  for args in "${all[@]}"; do
    # shellcheck disable=SC2086 # one word per argument
    without_go "$COPY/bin/hopper" $args
    assert_failure 1
    assert_output ''
    assert_equal "$args: $stderr" "$args: hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again."
  done
  # A build that fails is tried once, and nothing is read, locked or written.
  touch "$LOG.broken"
  for args in "${all[@]}"; do
    : >"$LOG"
    # shellcheck disable=SC2086 # one word per argument
    run --separate-stderr "$COPY/bin/hopper" $args
    assert_failure 1
    [[ "$stderr" == *"couldn't build hopper's Go program"* ]] || false
    assert_equal "$(builds)" 1
  done
  assert_equal "$(calls)" ''
  [ ! -e "$XDG_STATE_HOME/hopper" ]
  rm "$LOG.broken"
  for args in "${all[@]}"; do
    # shellcheck disable=SC2086 # one word per argument
    run --separate-stderr "$COPY/bin/hopper" $args
    assert_success
    assert_output "built: $args"
  done
  rm -r "$BUILD"
  without_go "$COPY/bin/hopper" lane
  assert_success
  assert_line --partial 'hopper lane next OWNER/REPO'
  without_go "$COPY/bin/hopper" lane nope
  assert_failure 2
  assert_equal "$stderr" 'hopper: unknown lane command: nope (see hopper lane --help)'
}

@test "cli/ changing while a lane has the lock builds nothing under it, and the claim is recorded (#179)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Todo"}]'
  answer HopperLaneItems '{"data":{"nodes":[]}}'
  # The real program: the fake one takes no lock.
  mkdir -p "$BUILD"
  cp "$REPO_ROOT/.build/hopper-cli" "$BUILD/hopper-cli"
  # The board is read under the lock: that is when the source changes.
  export SOURCE="$COPY/cli/main.go"
  export LOCK="$XDG_STATE_HOME/hopper/lane-locks/o/app.lock"
  cp "$MOCK_GH_DIR/HopperProject.out" "$BATS_TEST_TMPDIR/page"
  export PAGE="$BATS_TEST_TMPDIR/page"
  # shellcheck disable=SC2016 # for the mock to expand
  echo '[ ! -e "$LOCK" ] || touch -t 203001010000 "$SOURCE"; cat "$PAGE"' >"$MOCK_GH_DIR/HopperProject.sh"
  run --separate-stderr "$COPY/bin/hopper" lane next o/app --claim --json
  assert_success
  assert_equal "$(builds) $stderr" "0 "
  assert_equal "$(jq -r .kind "$XDG_STATE_HOME/hopper/events.jsonl")" claimed
  [ "$SOURCE" -nt "$BUILD/hopper-cli" ] || false
  # The next command builds before it does anything.
  events
  assert_equal "$(builds)" 1
}

@test "the commands that change the board are handed over, and change nothing without the program (#96)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In Progress"}, {"id": "I2", "ref": "o/app#2"}]'
  local args all=('add 3' 'set 1 --priority P1' 'move 1 --top' 'claim o/app#1' 'status o/app#1 needs-you --comment x'
    'done o/app#1' 'shipped o/app#1' 'hold o/app#1 --until o/app#2' 'queue add --front o/app#1' 'queue rm 1'
    'queue clear' 'queue nope')
  for args in "${all[@]}"; do
    # shellcheck disable=SC2086 # one word per argument
    without_go "$COPY/bin/hopper" $args
    assert_failure 1
    assert_equal "$args: $stderr" "$args: hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again."
  done
  touch "$LOG.broken"
  run --separate-stderr "$COPY/bin/hopper" claim o/app#1
  assert_failure 1
  [[ "$stderr" == *"couldn't build hopper's Go program"* ]] || false
  assert_equal "$(calls)" ''
  [ ! -e "$XDG_STATE_HOME/hopper" ]
  rm "$LOG.broken"
  for args in "${all[@]}"; do
    # shellcheck disable=SC2086 # one word per argument
    run --separate-stderr "$COPY/bin/hopper" $args
    assert_success
    assert_output "built: $args"
  done
}

@test "shell commands hand their events to the Go program (#92)" {
  events
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\nprintf "[%%s]" "$@" >>"$LOG.asked"\n' >"$BUILD/hopper-cli"
  # shellcheck disable=SC2016 # for the inner shell to expand
  run bash -c '. "$1/lib/hopper/events.sh"; events_append stopped o/app "" "$2" "" "" "$(event_reason manual)"' _ "$COPY" \
    'departures stopped for o/app: a "b" $c'
  assert_success
  # shellcheck disable=SC2016
  assert_equal "$(cat "$LOG.asked")" '[events-append][stopped][o/app][][departures stopped for o/app: a "b" $c][][][{"reason":"manual"}]'
  # An event with no further fields has no seventh argument.
  rm "$LOG.asked"
  # shellcheck disable=SC2016 # for the inner shell to expand
  run bash -c '. "$1/lib/hopper/events.sh"; events_append started o/app "" "departures may resume for o/app" "" false' _ "$COPY"
  assert_success
  assert_equal "$(cat "$LOG.asked")" '[events-append][started][o/app][][departures may resume for o/app][][false]'
}

@test "help and other commands need no Go program (#92)" {
  local args
  for args in 'events --help' 'events --json -h' --version 'train status --help'; do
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

@test "train validate, window, settings, enable, disable, start, status, report, budget, check, next and note are handed over, and the rest isn't (#93, #243, #307, #99)" {
  local sub
  for sub in validate window settings enable disable start status report budget check next note; do
    run --separate-stderr "$COPY/bin/hopper" train "$sub" 'a b' --json
    assert_success
    assert_output "built: train $sub a b --json"
  done
  assert_equal "$(builds)" 1
  rm -r "$BUILD"
  run "$COPY/bin/hopper" train validate --help
  assert_output --partial 'hopper train validate [FILE] [--json]'
  use_mock_gh
  run "$COPY/bin/hopper" train abandon o/app
  assert_failure 2
  assert_output --partial 'hopper: usage: hopper train abandon'
  run "$COPY/bin/hopper" train nope validate
  assert_failure 2
  assert_output 'hopper: unknown train command: nope (see hopper train --help)'
  assert_equal "$(builds)" 1
}

@test "lane collisions is handed over, and an unknown lane command isn't (#256)" {
  run --separate-stderr "$COPY/bin/hopper" lane collisions o/app --json
  assert_success
  assert_output 'built: lane collisions o/app --json'
  run "$COPY/bin/hopper" lane collisions --help
  assert_output --partial 'hopper lane collisions [OWNER/REPO] [--days N] [--json]'
  run "$COPY/bin/hopper" lane nope
  assert_failure 2
  assert_output 'hopper: unknown lane command: nope (see hopper lane --help)'
}

# o/app is enabled, and GitHub has its valid settings, with a window that is always open.
with_train_settings() {
  write_config owner=o project=1
  use_mock_gh
  with_project '[]'
  SETTINGS="$(jq -c '.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]
    | .windows.blackouts = []' "$REPO_ROOT/test/fixtures/train/conductor.json")"
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer HopperCars '{"data":{"repository":{"defaultBranchRef":{"name":"main"},"pullRequests":{"nodes":[]}}}}'
  answer api-rest "$SETTINGS"
  TRAINS="$XDG_STATE_HOME/hopper/trains/o/app"
  mkdir -p "$TRAINS"
  echo main >"$TRAINS/enabled"
  echo bin/deploy >"$TRAINS/block"
}

@test "without the Go program, settings count as broken: no train departs and no repo is enabled (#93)" {
  with_train_settings
  local broken args
  for broken in build program; do
    if [ "$broken" = build ]; then
      touch "$LOG.broken"
    else # it is built, and breaks off
      mkdir -p "$BUILD"
      printf '#!/bin/bash\nexit 2\n' >"$BUILD/hopper-cli"
      chmod +x "$BUILD/hopper-cli"
    fi
    # The program does all of it: check and next (#99), and enable (#243).
    for args in 'check o/app --json' 'next o/app' 'enable o/web'; do
      # shellcheck disable=SC2086 # one word per argument
      run --separate-stderr "$COPY/bin/hopper" train $args
      assert_output ''
      if [ "$broken" = build ]; then
        assert_failure 1
        [[ "$stderr" == *"hopper: couldn't build hopper's Go program (see above); fix that and run the command again." ]] || false
      else
        assert_failure 2
      fi
    done
    # Assemble and depart are still shell, and ask it for the gate.
    for args in 'assemble o/app' 'train-gate'; do
      if [ "$args" = train-gate ]; then # what depart_gate asks first
        # shellcheck disable=SC2016 # for the inner shell to expand
        run --separate-stderr bash -c 'HOPPER_HOME="$1"; for f in common go cmd_read cmd_train; do . "$1/lib/hopper/$f.sh"; done
          train_gate o/app; echo went on' _ "$COPY"
      else
        # shellcheck disable=SC2086 # one word per argument
        run --separate-stderr "$COPY/bin/hopper" train $args
      fi
      assert_failure 1
      assert_output ''
    done
    [ ! -e "$XDG_STATE_HOME/hopper/trains/o/web" ]
  done
  assert_equal "$(cat "$TRAINS/block")" bin/deploy
}

# An answer that isn't the gate's whole one stops assemble, depart and a redeploy (#99).
@test "what the gate found is taken whole, or the command stops (#99)" {
  mkdir -p "$BUILD"
  local says good='{"gate": {"ok": true}, "cars": [], "hard": [], "default_branch": "main", "checkout": "/x", "settings": "{}",
    "send_back": [1], "excluded": [2], "board": {"project_id": "P"}}'
  gate() { # SAYS [EXIT-CODE]
    printf '%s' "$1" >"$BUILD/says"
    printf '#!/bin/bash\n[ "$*" = "train-gate o/app" ] || exit 9\ncat "%s"\nexit %s\n' "$BUILD/says" "${2:-0}" >"$BUILD/hopper-cli"
    chmod +x "$BUILD/hopper-cli"
    # shellcheck disable=SC2016 # for the inner shell to expand
    run --separate-stderr bash -uc 'HOPPER_HOME="$1"; PROJECT=""
      for f in common go cmd_read cmd_train; do . "$1/lib/hopper/$f.sh"; done
      train_gate o/app
      echo "$GATE_JSON $GATE_CARS $GATE_HARD $GATE_DEF $GATE_CO $GATE_SETTINGS $GATE_SEND_BACK $GATE_EXCLUDED $PROJECT" | tr -d " \n"' _ "$COPY"
  }
  gate "$good"
  assert_success
  assert_output '{"ok":true}[][]main/x{}[1][2]{"project_id":"P"}'
  for says in '' '{' 5 "$good$good" "$(jq -c '.board.project_id = ""' <<<"$good")" "$(jq -c 'del(.board)' <<<"$good")" \
    "$(jq -c 'del(.cars)' <<<"$good")" "$(jq -c '.gate = null' <<<"$good")"; do
    gate "$says"
    assert_failure 1
    assert_output ''
    assert_equal "$says: $stderr" "$says: hopper: couldn't read what the gate found for o/app; run hopper train check o/app."
  done
  gate "$good" 1 # it said why on stderr
  assert_failure 1
  assert_output ''
}

@test "the reading commands are handed over (#95)" {
  use_mock_gh
  write_config owner=o project=1
  with_project '[]'
  local args
  for args in 'list --all' 'next --json' 'brief 1' 'name o/app#1' 'where o/app' 'queue' 'queue --json' 'queue --json x'; do
    # shellcheck disable=SC2086 # one word per argument
    run "$COPY/bin/hopper" $args
    assert_success
    assert_line "built: $args"
  done
  rm -r "$BUILD"
  without_go "$COPY/bin/hopper" list --json --help
  assert_success
  assert_equal "$stderr" ''
  without_go "$COPY/bin/hopper" list
  assert_failure 1
  assert_equal "$stderr" 'hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.'
}

@test "worktree and train worktree need the Go program, and say so (#95)" {
  use_mock_gh
  git init -q "$HOME/git/app"
  git -C "$HOME/git/app" remote add origin git@github.com:o/app.git
  local args
  for args in 'worktree o/app#1' 'train worktree o/app'; do
    # shellcheck disable=SC2086 # one word per argument
    without_go "$COPY/bin/hopper" $args
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" 'hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.'
  done
}

@test "desk and train note need the Go program, and say so (#98, #283)" {
  local args
  # The last line is what another machine's brief shows of desk machine.
  for args in 'desk brief --json' 'desk machine --json' 'desk note x' 'desk cursor' 'train note o/app'; do
    # shellcheck disable=SC2086 # one word per argument
    without_go "$COPY/bin/hopper" $args
    assert_failure 1
    assert_output ''
    assert_equal "$stderr" 'hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.'
  done
}

@test "a note can say --help; only the word after note asks for it (#283)" {
  local what
  for what in 'desk note' 'train note'; do
    # shellcheck disable=SC2086 # one word per argument
    run --separate-stderr "$COPY/bin/hopper" $what 'see --help' --help -h
    assert_success
    assert_output "built: $what see --help --help -h"
    # shellcheck disable=SC2086
    run "$COPY/bin/hopper" $what --help x
    assert_success
    assert_output --partial "hopper $what "
  done
}

@test "wake panes is for hopper desk only, not a command (#98)" {
  without_go "$COPY/bin/hopper" wake panes 10
  assert_failure 2
  assert_equal "$stderr" 'hopper: unknown wake command: panes (see hopper wake --help)'
}

# It is newer than cli/, so nothing builds it again.
@test "a Go program that is there but can't run isn't taken for a missing checkout (#95)" {
  with_train_settings
  git init -q "$HOME/git/app"
  git -C "$HOME/git/app" remote add origin git@github.com:o/app.git
  mkdir -p "$BUILD"
  printf '#!/nowhere/interpreter\n' >"$BUILD/hopper-cli"
  chmod +x "$BUILD/hopper-cli"
  run --separate-stderr "$COPY/bin/hopper" train worktree o/app
  assert_failure 1
  assert_output ''
  [[ "$stderr" == *"$BUILD/hopper-cli"* ]] || false
  [[ "$stderr" != *'clone it'* ]] || false

  assert_equal "$(builds)" 0

  # One that stops without a word.
  printf '#!/bin/bash\nexit 9\n' >"$BUILD/hopper-cli"
  run --separate-stderr "$COPY/bin/hopper" train worktree o/app
  assert_failure 1
  assert_equal "$stderr" 'hopper: hopper where o/app stopped with exit code 9 and said nothing.'
  # And ones that answer with something else than a path.
  local says
  for says in '' 'git/app'; do
    printf '#!/bin/bash\necho "%s"\n' "$says" >"$BUILD/hopper-cli"
    run --separate-stderr "$COPY/bin/hopper" train worktree o/app
    assert_failure 1
    assert_equal "$stderr" "hopper: hopper where o/app didn't give the path of a checkout."
  done
}

@test "the status line and the session-start summary never build the program: they run what is there (#307)" {
  # shellcheck disable=SC2016 # for the inner shell to expand
  line() { run --separate-stderr bash -c 'echo "{\"cwd\": \"/x\"}" | "$1" train statusline' _ "$COPY/bin/hopper"; }
  summary() { HOPPER_NO_BUILD=1 run --separate-stderr "$COPY/bin/hopper" train status --all; }
  silent() { # COMMAND: nothing on stdout or stderr
    "$1"
    assert_output ''
    assert_equal "$stderr" ''
  }
  # Without a program.
  silent line
  assert_success
  silent summary
  assert_success
  # With an outdated one, which gets the JSON too.
  mkdir -p "$BUILD"
  # shellcheck disable=SC2016 # for the program to expand
  printf '#!/bin/bash\necho "old: $*"; [ "$2" = status ] || cat; echo noise >&2; exit 7\n' >"$BUILD/hopper-cli"
  chmod +x "$BUILD/hopper-cli"
  touch -t 202001010000 "$BUILD/hopper-cli"
  line
  assert_success
  assert_output $'old: train statusline\n{"cwd": "/x"}'
  assert_equal "$stderr" ''
  summary
  assert_output 'old: train status --all'
  assert_equal "$stderr" ''
  # A broken one.
  printf '\177ELF nonsense' >"$BUILD/hopper-cli"
  silent line
  assert_success
  silent summary
  assert_equal "$(builds)" 0
}

@test "HOPPER_NO_BUILD is for train status alone: nothing else runs an outdated program (#307)" {
  mkdir -p "$BUILD"
  printf '#!/bin/bash\necho old\n' >"$BUILD/hopper-cli"
  chmod +x "$BUILD/hopper-cli"
  touch -t 202001010000 "$BUILD/hopper-cli"
  HOPPER_NO_BUILD=1 run --separate-stderr "$COPY/bin/hopper" train validate x
  assert_output 'built: train validate x'
  assert_equal "$(builds)" 1
}

@test "train status and map --json build the program, and say what to install without Go (#307)" {
  local needs='hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.'
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "o/app#1"}]'
  without_go "$COPY/bin/hopper" train status o/app
  assert_failure 1
  assert_equal "$stderr" "$needs"
  without_go "$COPY/bin/hopper" map --json
  assert_failure 1
  assert_output ''
  assert_equal "$stderr" "$needs"
  # The map asks the program for each repo, and shows what it says.
  run --separate-stderr "$COPY/bin/hopper" map --json
  assert_failure 1 # the fake program's answer is no JSON
  assert_equal "$(builds)" 1
  # shellcheck disable=SC2016 # for the program to expand
  printf '#!/bin/bash\n[ "$*" = "train-status o/app" ] && echo "{\\"enabled\\": true, \\"window\\": {\\"open\\": true}, \\"today\\": 1, \\"budget\\": 2}"\n' >"$BUILD/hopper-cli"
  run --separate-stderr "$COPY/bin/hopper" map --json
  assert_success
  assert_equal "$(jq -c '.repos[0] | [.signal, .budget]' <<<"$output")" '["go",{"today":1,"per_day":2}]'
}

@test "doctor says whether events and trains can run, and never fails for it (#92)" {
  write_config owner=o project=1
  use_mock_gh
  with_project '[]'
  run "$COPY/bin/hopper" doctor
  assert_success
  assert_line 'ok       events and trains (built on first use)'
  without_go "$COPY/bin/hopper" doctor
  assert_success
  assert_line 'note     hopper list, next, queue, brief, name, where, add, set, move, claim, status, done, shipped, hold, lane next, checkout-state, worktree, desk, events, notifications and release trains need Go (brew install go, or https://go.dev/dl)'
  assert_line 'note     the train guard needs Go too: where its hook is installed, it blocks every command until then'
  events
  run "$COPY/bin/hopper" doctor
  assert_line 'ok       events and trains (built)'
}

@test "in shell, only the map's display reads the events log (#92)" {
  # The log is a record: a command that decides something must ask GitHub (#56). The rest of
  # the proof is cli/rules_test.go.
  run bash -c 'cd "$1" && grep -rnE "events_file|events\.jsonl" bin lib | grep -vE "^lib/hopper/events\.sh:"' _ "$REPO_ROOT"
  assert_equal "${#lines[@]}" 1
  assert_line --regexp '^lib/hopper/cmd_map\.sh:.* --events "\$\(events_file\)" '
}

# The kill switch (#243).
stopped_by_shell() { # what hopper train stop O/App --reason why must do, whatever the program is like
  rm -rf "$XDG_STATE_HOME/hopper/trains"
  run --separate-stderr "$@" "$COPY/bin/hopper" train stop O/App --reason why
  assert_success
  assert_output 'stopped O/App: why'
  assert_equal "$(sed -E '2s/^20[0-9-]+T[0-9:]+Z$/TIME/' "$XDG_STATE_HOME/hopper/trains/o/app/stop")" $'why\nTIME'
}

@test "train stop works whatever is wrong with the Go program (#243)" {
  local body
  without_go "$COPY/bin/hopper" train stop --all
  assert_success
  assert_output 'stopped all repos'
  [ -f "$XDG_STATE_HOME/hopper/trains/stop-all" ]
  touch "$LOG.broken"
  stopped_by_shell env
  [[ "$stderr" == *"couldn't record the stopped event." ]] || false
  rm "$LOG.broken"
  mkdir -p "$BUILD"
  # Newer than cli/, so nothing builds it again.
  # shellcheck disable=SC2016 # for the programs to expand
  for body in 'exit 2' 'echo "stopped O/App: why"; exit 1' 'echo odd; echo noise >&2' 'kill -9 $$' 'exit 126'; do
    printf '#!/bin/bash\n[ "$1" = train ] || exit 0\n%s\n' "$body" >"$BUILD/hopper-cli"
    chmod +x "$BUILD/hopper-cli"
    stopped_by_shell env
    assert_equal "$body: $(grep -c noise <<<"$stderr")" "$body: $([ "$body" = "${body/noise/}" ] && echo 0 || echo 1)"
  done
  : >"$BUILD/hopper-cli" # bash runs it as a script with nothing in it
  stopped_by_shell env
  printf '\177ELF nonsense' >"$BUILD/hopper-cli"
  stopped_by_shell env
  # It needs neither gh nor jq.
  mkdir "$BATS_TEST_TMPDIR/few"
  local tool
  for tool in bash cat date dirname find head mkdir mv readlink rm tr; do ln -s "$(command -v "$tool")" "$BATS_TEST_TMPDIR/few/$tool"; done
  stopped_by_shell env PATH="$BATS_TEST_TMPDIR/few"
}

@test "train stop stops before it builds anything (#243)" {
  events
  touch -t 203001010000 "$COPY/cli/main.go" # outdated
  : >"$LOG"
  # shellcheck disable=SC2016 # for the fake go to expand
  sed -i.bak '1a\
[ ! -f "$XDG_STATE_HOME/hopper/trains/o/app/stop" ] || echo "stopped already" >>"$LOG"
' "$FAKES/go"
  run "$COPY/bin/hopper" train stop o/app
  assert_success
  assert_line 'stopped o/app' # the fake program, built for the event, talks too
  assert_equal "$(head -n 1 "$LOG") $(builds)" 'stopped already 1'
}

# Run train stop ARGS by the Go program itself and by the shell, and compare all that they did.
both_stop() { # ARGS...
  local by
  for by in go shell; do
    rm -rf "$XDG_STATE_HOME/hopper"
    if [ "$by" = go ]; then
      run --separate-stderr "$REPO_ROOT/.build/hopper-cli" train stop "$@"
    else
      # shellcheck disable=SC2016 # for the inner shell to expand
      run --separate-stderr bash -c 'HOPPER_HOME="$1"; shift
        for f in common go events cmd_train; do . "$HOPPER_HOME/lib/hopper/$f.sh"; done
        cmd_train_stop "$@"' _ "$REPO_ROOT" "$@"
    fi
    {
      printf '%s\n' "$status" "$output" "$stderr"
      [ ! -d "$XDG_STATE_HOME/hopper" ] || (cd "$XDG_STATE_HOME/hopper" && find . -type f | sort && find . -type f -exec cat {} +)
    } | sed -E 's/20[0-9]{2}-[0-9-]+T[0-9:]+Z/TIME/g' >"$BATS_TEST_TMPDIR/$by"
  done
  diff "$BATS_TEST_TMPDIR/go" "$BATS_TEST_TMPDIR/shell"
  assert_equal "$status" "$WANT"
}

@test "train stop: the Go program and the shell do the same (#243)" {
  run "$HOPPER" train stop o/app # builds it when it must be
  run "$HOPPER" train stop o/once
  assert_success
  # One event, so it was the program: had it failed, the shell would have written another.
  assert_equal "$(jq -r 'select(.repo == "o/once") | .kind' "$XDG_STATE_HOME/hopper/events.jsonl")" stopped
  WANT=0
  both_stop O/App
  both_stop o/app --reason 'a "b" <c>'
  both_stop o/app --reason ''
  both_stop o/app --reason $'two\nlines'
  both_stop --all
  both_stop --all --reason 'for now'
  WANT=2
  both_stop
  both_stop --reason x
  both_stop o/app --all
  both_stop o/app o/web
  both_stop o/app --reason
  both_stop 'o/app#1'
  both_stop ''
  both_stop o/app -x
}
