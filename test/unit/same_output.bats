#!/usr/bin/env bats
# scripts/same-output, which compares an old and a new version of moved commands (#92): on this
# checkout, and on small fake hoppers.
# shellcheck disable=SC2016,SC2030,SC2031 # the fakes' scripts are theirs to expand; tests are subshells

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  SAME="$REPO_ROOT/scripts/same-output"
  OLD="$BATS_TEST_TMPDIR/old"
  NEW="$BATS_TEST_TMPDIR/new"
  CASES="$BATS_TEST_TMPDIR/cases.sh"
}

# A hopper in DIR that has moved COMMANDS... to Go; its script is on stdin.
fake_hopper() { # DIR COMMANDS...
  local dir="$1"
  shift
  mkdir -p "$dir/bin" "$dir/lib/hopper"
  { printf '#!/bin/bash\n' && cat; } >"$dir/bin/hopper"
  chmod +x "$dir/bin/hopper"
  printf 'go_command() { case " %s " in *" $1 "*) ;; *) return 1 ;; esac; }\n' "$*" >"$dir/lib/hopper/go.sh"
}
compare() { run "$SAME" --old "$OLD" --new "$NEW" "$CASES" "$@"; }

@test "same-output: this checkout equals a copy, and differs from a changed one" {
  # Not the cases that wait.
  sed '/^case_waiting()/,/^}/d' "$REPO_ROOT/test/same-output/events.sh" >"$CASES"
  mkdir -p "$NEW"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$REPO_ROOT/cli" "$NEW/"
  OLD="$REPO_ROOT"
  # Built already: here HOME is empty, so Go would compile everything again.
  mkdir "$NEW/.build"
  cp "$REPO_ROOT/.build/hopper-cli" "$NEW/.build/"
  compare
  assert_success
  assert_line --regexp '^same-output: [0-9]+ cases, [0-9]+ commands, 0 expected differences, 0 other differences$'
  sed -i.bak 's/the events log, for the conductor/the events book, for the conductor/' "$NEW/bin/hopper"
  compare
  assert_failure 1
  assert_line --partial 'DIFFERENT  case_usage_errors'
  assert_output --partial 'the events book, for the conductor'
}

@test "same-output: builds an unbuilt version before comparing, and reports a failed build" {
  fake_hopper "$OLD" <<<'echo same'
  fake_hopper "$NEW" <<<'[ -e "$(dirname "$0")/../built" ] || echo "building" >&2; echo same'
  mkdir "$NEW/cli"
  printf 'cli_ready() { echo building >&2; : >"$HOPPER_HOME/built"; }\n' >>"$NEW/lib/hopper/go.sh"
  printf 'COMMAND=x\ncase_one() { hopper_run x; }\n' >"$CASES"
  compare
  assert_success
  assert_line 'building'
  assert_line 'same-output: 1 cases, 1 commands, 0 expected differences, 0 other differences'
  printf 'cli_ready() { echo no >&2; return 1; }\n' >>"$NEW/lib/hopper/go.sh"
  compare
  assert_failure 2
  assert_output --partial "couldn't build $(cd "$NEW" && pwd -P)/cli"
}

@test "same-output: an expected difference passes only as the case says it, and covers nothing else" {
  fake_hopper "$OLD" <<<'echo "old $1"; [ "$1" != two ] || echo err >&2'
  fake_hopper "$NEW" x <<<'echo "new $1"; [ "$1" != two ] || echo err >&2'
  printf '%s\n' 'COMMAND=x' 'case_one() { hopper_run one; differs stdout "old one" "new one" "a reason"' \
    'hopper_run two; differs_like stdout "o*two" "new two" "another"; }' >"$CASES"
  compare
  assert_success
  assert_line 'expected   case_one, hopper one, stdout: a reason'
  assert_line 'same-output: 1 cases, 2 commands, 2 expected differences, 0 other differences'

  # The same call fails too, and another one changes.
  fake_hopper "$NEW" x <<<'echo "new $1"; [ "$1" != one ] || exit 3'
  compare
  assert_failure 1
  assert_line 'DIFFERENT  case_one, hopper one, code: old (-) and new (+):'
  assert_line 'DIFFERENT  case_one, hopper two, stderr: old (-) and new (+):'
  assert_line --partial '2 expected differences, 2 other differences'

  # Another text than the case says, on either side.
  fake_hopper "$NEW" x <<<'echo "newer $1"; [ "$1" != two ] || echo err >&2'
  compare
  assert_failure 1
  assert_line --partial 'the new version gave something else than the case says'
  fake_hopper "$NEW" x <<<'echo "new $1"; echo; [ "$1" != two ] || echo err >&2' # one line end more
  compare
  assert_failure 1
  fake_hopper "$OLD" <<<'echo "older $1"; [ "$1" != two ] || echo err >&2'
  compare
  assert_failure 1
  assert_line --partial 'the old version gave something else than the case says'
}

@test "same-output: a difference that isn't there any more is an error" {
  fake_hopper "$OLD" <<<'echo new'
  fake_hopper "$NEW" x <<<'echo new'
  printf '%s\n' 'COMMAND=x' 'case_one() { hopper_run x; differs stdout old new "a reason"; }' >"$CASES"
  compare
  assert_failure 1
  assert_line --partial 'is the same in both, but the case says it differs: a reason'
}

@test "same-output: a command that had moved before must be equal, while one that moves now may differ" {
  fake_hopper "$OLD" moved <<<'if [ "$1" = moved ]; then echo "moved new"; else echo "$1 old"; fi'
  fake_hopper "$NEW" moved moving <<<'echo "$1 new"'
  printf '%s\n' 'COMMAND=moved' 'case_moved() { hopper_run moved; differs stdout "moved old" "moved new" "of its own move"; }' >"$CASES"
  printf '%s\n' 'COMMAND=moving' 'case_moving() { hopper_run moving; differs stdout "moving old" "moving new" "of this move"; }' >"$CASES.2"
  compare "$CASES.2"
  assert_success
  refute_output --partial 'of its own move'
  assert_line 'expected   case_moving, hopper moving, stdout: of this move'
  fake_hopper "$NEW" moved moving <<<'echo "$1 new"; [ "$1" != moved ] || echo more'
  compare "$CASES.2"
  assert_failure 1
  assert_line 'DIFFERENT  case_moved, hopper moved, stdout: old (-) and new (+):'
}

@test "same-output: files and calls to gh are compared, and times are not" {
  local now='$(date -u +%Y-%m-%dT%H:%M:%SZ)'
  fake_hopper "$OLD" <<<"echo 2026-01-01T00:00:00Z | tee \"\$XDG_STATE_HOME.file\"; gh repo view"
  fake_hopper "$NEW" x <<<"echo $now | tee \"\$XDG_STATE_HOME.file\"; gh repo view"
  printf '%s\n' 'COMMAND=x' 'case_one() { use_mock_gh; hopper_run x; }' >"$CASES"
  compare
  assert_success
  fake_hopper "$NEW" x <<<"echo $now | tee \"\$XDG_STATE_HOME.file\"; gh repo view; gh repo view >/dev/null"
  compare
  assert_failure 1
  assert_line 'DIFFERENT  case_one: the files or the calls to gh differ, old (<) and new (>):'
  fake_hopper "$NEW" x <<<"echo $now | tee \"\$XDG_STATE_HOME.file\"; gh repo view; echo x >\"\$HOME/x\""
  compare
  assert_failure 1
}

@test "same-output: a case can't reach the real HOME or state (#92)" {
  # As for a developer with these set: `train stop` there would stop real departures.
  local real="$BATS_TEST_TMPDIR/real"
  mkdir -p "$real/state/hopper" "$real/config/hopper"
  echo sentinel | tee "$real/state/hopper/events.jsonl" >"$real/config/hopper/config"
  printf '%s\n' 'COMMAND=events' 'case_one() { hopper_run train stop o/app; hopper_run train stop --all; hopper_run events; }' >"$CASES"
  XDG_STATE_HOME="$real/state" XDG_CONFIG_HOME="$real/config" HOME="$real" run "$SAME" --old "$REPO_ROOT" "$CASES"
  assert_success
  assert_line 'same-output: 1 cases, 3 commands, 0 expected differences, 0 other differences'
  assert_equal "$(cd "$real" && find . -type f | sort)" $'./config/hopper/config\n./state/hopper/events.jsonl'
  assert_equal "$(cat "$real/state/hopper/events.jsonl" "$real/config/hopper/config")" $'sentinel\nsentinel'
}

@test "same-output: a case that breaks off, and a file without a command, are errors" {
  fake_hopper "$OLD" <<<'echo x'
  fake_hopper "$NEW" <<<'echo x'
  printf '%s\n' 'COMMAND=x' 'case_one() { hopper_run x; exit 0; }' >"$CASES"
  compare
  assert_failure 2
  assert_output --partial 'broke off'
  printf '%s\n' 'case_one() { hopper_run x; }' >"$CASES"
  compare
  assert_failure 2
  assert_output --partial "doesn't say COMMAND="
}

@test "same-output: a time near the run may be a little off, and any other time may not (#99)" {
  # A hopper that answers with a time OFFSET seconds from now, and with one long ago.
  clock() { # DIR OFFSET LONG-AGO [ZONE]
    fake_hopper "$1" <<EOF2
until=\$((\$(date +%s) + $2))
shown="\$(TZ="${4:-UTC}" date -d "@\$until" '+%a %H:%M %Z' 2>/dev/null || TZ="${4:-UTC}" date -r "\$until" '+%a %H:%M %Z')"
printf '{\n  "then": %s,\n  "until": %s,\n  "until_local": "%s"\n}\n' $3 "\$until" "\$shown"
EOF2
  }
  printf 'COMMAND=x\ncase_one() { hopper_run x; }\n' >"$CASES"
  clock "$OLD" 300 1700000000
  clock "$NEW" 310 1700000000
  compare
  assert_success
  clock "$NEW" 600 1700000000
  compare
  assert_failure 1
  assert_output --partial 'these times differ'
  clock "$NEW" 300 1700000001
  compare
  assert_failure 1
  assert_output --partial '+  "then": 1700000001,'
  clock "$NEW" 300 1700000000 Asia/Kolkata # the right time, but not where the old one says it
  compare
  assert_failure 1
  assert_output --partial 'ITS UNTIL'
}
