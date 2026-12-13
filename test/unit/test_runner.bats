#!/usr/bin/env bats
# scripts/test, which runs the tests several at a time: on small suites in a temp copy.
#
# Bats rewrites every line that starts with @test, also inside a heredoc, and scripts/test
# counts such lines. So the samples are made with sample(), never written out here.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  REPO="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$REPO/scripts" "$REPO/test" "$BATS_TEST_TMPDIR/tmp"
  cp "$REPO_ROOT/scripts/test" "$REPO/scripts/"
  cp "$REPO_ROOT/Makefile" "$REPO/"
  ln -s "$REPO_ROOT/.deps" "$REPO/.deps"
  export RAN="$BATS_TEST_TMPDIR/ran" # the samples' own log
  : >"$RAN"
}

sample() { # FILE NAME-AS-WRITTEN BODY: one more test, with its name in double quotes
  printf '@test "%s" {\n%s\n}\n' "$2" "$3" >>"$REPO/test/$1.bats"
}
many() { # FILE COUNT: tests that pass, named FILE 1 to FILE COUNT
  local i
  for ((i = 1; i <= $2; i++)); do sample "$1" "$1 $i" "echo '$1 $i' >>\"\$RAN\""; done
}
# Become COMMAND in the copy as if from a shell: nothing of this bats run, or of the make that
# started it, reaches the one inside.
become() { # COMMAND...
  # One variable name per word; bats makes one of its own read-only, which does no harm.
  # shellcheck disable=SC2046
  unset $(compgen -v BATS_) 2>/dev/null || true
  unset JOBS MAKEFLAGS MFLAGS MAKEOVERRIDES MAKELEVEL HOPPER_TEST_SHARED
  export TMPDIR="$BATS_TEST_TMPDIR/tmp"
  cd "$REPO" && exec "$@" 3>&-
}
outside() { (become "$@"); }
leftovers() { ls -A "$BATS_TEST_TMPDIR/tmp"; }

@test "every test runs once, numbered through the run, and nothing is left behind" {
  many a 20
  many b 3
  run outside env JOBS=3 scripts/test test
  assert_success
  assert_equal "$(sort "$RAN" | uniq | wc -l | tr -d ' ')" 23
  assert_equal "$(wc -l <"$RAN" | tr -d ' ')" 23
  assert_equal "$(sed -n 's/^ok \([0-9]*\) .*/\1/p' <<<"$output" | tr '\n' ' ')" "$(seq 1 23 | tr '\n' ' ')"
  assert_line '1..23'
  assert_output --partial 'test: 23 tests, 0 failed, '
  assert_equal "$(leftovers)" ''
}

@test "names with anything in them are matched exactly" {
  local name
  # shellcheck disable=SC2016 # names as a test file writes them
  for name in 'state, \$XDG_STATE_HOME by name' 'a (b) [c] {d} | e* f+ g? ^h. i\\j' 'say \"hi\"' \
    'an em dash — and é' 'queue clear' 'queued events: queue add, --front and clear' 'queue' "it's 5%"; do
    sample a "$name" 'echo ran >>"$RAN"'
  done
  # One test to a group, so a name that matched another's would run it twice.
  sed -i.bak 's/^GROUP_SIZE=.*/GROUP_SIZE=1/' "$REPO/scripts/test"
  run outside env JOBS=4 scripts/test test
  assert_success
  assert_equal "$(wc -l <"$RAN" | tr -d ' ')" 8
}

@test "failures at the same time: each one's output in one piece, and both named at the end" {
  # shellcheck disable=SC2016 # for the sample to expand
  local body='for i in 1 2 3 4 5; do echo "NAME line $i"; sleep 0.1; done; false'
  sample a 'a fails' "${body/NAME/a}"
  many a 2
  sample b 'b fails' "${body/NAME/b}"
  run outside env JOBS=2 scripts/test test --print-output-on-failure
  assert_failure 1
  local f
  for f in a b; do
    assert_equal "$(grep -A 4 "^# $f line 1" <<<"$output")" "$(printf "# $f line %s\n" 1 2 3 4 5)"
  done
  assert_equal "$(sed '1,/^Failed/d' <<<"$output" | sed -n 's/^not ok [0-9]* //p' | sort | tr '\n' ,)" 'a fails,b fails,'
  assert_output --partial 'test: 4 tests, 2 failed, '
}

@test "a file that doesn't load fails the run" {
  many a 2
  many b 2
  printf 'no_such_command\n' >>"$REPO/test/b.bats"
  run outside env JOBS=2 scripts/test test
  assert_failure 1
  assert_output --partial 'test/b.bats'
}

@test "a test that is missing, or runs twice, fails the run and names the file" {
  many a 3
  # A bats that loses a test, then one that repeats one.
  rm "$REPO/.deps"
  mkdir -p "$REPO/.deps/bats-core/bin"
  cat >"$REPO/.deps/bats-core/bin/bats" <<'EOF'
#!/bin/bash
[ "$1" != --count ] || { echo 3; exit 0; }
echo "1..$FAKE_RAN"
for ((i = 1; i <= FAKE_RAN; i++)); do echo "ok $i x"; done
EOF
  chmod +x "$REPO/.deps/bats-core/bin/bats"
  local n
  for n in 2 4; do
    run outside env JOBS=2 FAKE_RAN="$n" scripts/test test
    assert_failure 1
    assert_output --partial "a group of 3 tests in test/a.bats ran $n;"
  done
  run outside env JOBS=2 FAKE_RAN=3 scripts/test test
  assert_success
  # Bats finds a test that this script doesn't.
  sed -i.bak 's/echo 3;/echo 4;/' "$REPO/.deps/bats-core/bin/bats"
  run outside env JOBS=2 FAKE_RAN=3 scripts/test test
  assert_failure 1
  assert_output --partial 'bats counts other tests in test than the 3 found here: 4'
}

@test "a group whose worker is killed fails the run" {
  # shellcheck disable=SC2016 # for the sample to expand
  sample a 'kills its group' 'kill -KILL 0'
  many b 2
  run outside env JOBS=2 scripts/test test
  assert_failure 1
  assert_output --partial 'a group of tests in test/a.bats stopped without a result.'
}

# Starts the run with normal signals (bash starts background commands with INT ignored).
# $! must be the run itself, hence become, not outside.
stopped_by() { # SIGNAL EXIT-CODE [BODY: adds the process that must end to $RAN]
  local i runner rc=0 started
  for i in 1 2 3 4 5 6; do
    # shellcheck disable=SC2016 # for the sample to expand
    sample a "long $i" "${3:-sleep 300 & echo \"\$!\" >>\"\$RAN\"; wait}"
  done
  sed -i.bak 's/^GROUP_SIZE=.*/GROUP_SIZE=1/' "$REPO/scripts/test"
  # shellcheck disable=SC2016 # perl's variables
  become env JOBS=2 perl -e '$SIG{INT} = "DEFAULT"; exec @ARGV' scripts/test test >"$BATS_TEST_TMPDIR/out" 2>&1 &
  runner=$!
  for i in {1..300}; do
    [ "$(wc -l <"$RAN")" -lt 2 ] || break
    sleep 0.1
  done
  started="$(wc -l <"$RAN")"
  kill "-$1" "$runner"
  wait "$runner" || rc=$?
  assert_equal "$rc" "$2"
  sleep 1
  assert_equal "$(wc -l <"$RAN")" "$started" # no later test began
  while read -r i; do
    run kill -0 "$i"
    assert_failure
  done <"$RAN"
  assert_equal "$(leftovers)" ''
}

@test "Ctrl-C stops every test, starts no other, and leaves nothing behind" {
  stopped_by INT 130
}

@test "TERM does the same" {
  stopped_by TERM 143
}

@test "Ctrl-C also ends what ignores TERM, after its worker is gone" {
  # shellcheck disable=SC2016 # for the sample to expand
  stopped_by INT 130 "bash -c 'trap \"\" TERM; echo \$\$ >>\"\$RAN\"; while :; do sleep 0.2; done'"
}

@test "make test: a failure shows its output, and JOBS and a quoted BATS_FLAGS work" {
  sample a 'two words' 'true'
  sample a 'other' 'echo "what went wrong"; false'
  run outside make JOBS=2 test
  assert_failure
  assert_line '# what went wrong'
  assert_output --partial ' at a time'
  run outside make JOBS=1 test
  assert_failure
  refute_output --partial ' at a time'
  run outside make JOBS=2 BATS_FLAGS='--filter "two words"' test
  assert_success
  assert_line 'test: running one at a time, because of --filter'
  assert_line 'ok 1 two words'
  refute_output --partial 'other'
}

@test "a JOBS that isn't a number from 1 up is refused, and so is a missing folder" {
  many a 1
  local jobs
  for jobs in 0 x -1 2.5 99999; do
    run outside env JOBS="$jobs" scripts/test test
    assert_failure 2
    assert_output "test: JOBS takes a whole number from 1 to 9999, not: $jobs"
  done
  run outside scripts/test nowhere
  assert_failure 2
  assert_equal "$(cat "$RAN")" ''
}
