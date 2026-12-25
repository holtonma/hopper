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
  cp "$REPO_ROOT/scripts/test" "$REPO_ROOT/scripts/test-parts" "$REPO/scripts/"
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
  export TMPDIR="$BATS_TEST_TMPDIR/tmp" # first, because the next line unsets what it is made of
  # One variable name per word; bats makes one of its own read-only, which does no harm.
  # shellcheck disable=SC2046
  unset $(compgen -v BATS_) 2>/dev/null || true
  unset JOBS PART RESULTS HOPPER_FAILED_TESTS HOPPER_RETRY_TESTS MAKEFLAGS MFLAGS MAKEOVERRIDES MAKELEVEL HOPPER_TEST_SHARED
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

# ---- Parts (PART, RESULTS and scripts/test-parts) ----------------------------------------

part_of() { # K/N [JOBS]: that part, with its results in part-K.tsv
  outside env JOBS="${2:-2}" PART="$1" RESULTS="$BATS_TEST_TMPDIR/part-${1%/*}.tsv" scripts/test test
}
results() { # LINES... "GROUP GROUPS FILE TESTS SECONDS", tab-separated in $BATS_TEST_TMPDIR/r
  printf '%s\n' "$@" | tr ' ' '\t' >"$BATS_TEST_TMPDIR/r"
}

@test "parts: together they run every test once, and test-parts accepts them" {
  many a 20 # groups 1 to 4
  many b 8  # groups 5 and 6
  many c 1  # group 7
  local k
  for k in 1 2 3; do
    run part_of "$k/3"
    assert_success
    assert_output --partial "at a time, part $k of 3"
  done
  assert_equal "$(wc -l <"$RAN" | tr -d ' ')" 29
  assert_equal "$(sort -u "$RAN" | wc -l | tr -d ' ')" 29
  assert_equal "$(cut -f 1-4 "$BATS_TEST_TMPDIR/part-1.tsv" | sort | tr '\t\n' ' ,')" \
    '1 7 test/a.bats 6,4 7 test/a.bats 2,7 7 test/c.bats 1,'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR"/part-{1,2,3}.tsv
  assert_success
  assert_line --partial '29 tests in 7 groups from 3 files, each group in exactly one part'
  # The check that a part is missing, or there twice.
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR"/part-{1,3}.tsv
  assert_failure 1
  assert_line 'test-parts: group 2 of 7 ran in no part.'
  assert_line 'test-parts: group 5 of 7 ran in no part.'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR"/part-{1,2,3,3}.tsv
  assert_failure 1
  assert_line 'test-parts: group 3 of 7 (test/a.bats) ran 2 times.'
}

@test "parts: JOBS=1 runs only its part, and results work without PART" {
  many a 9
  run part_of 2/2 1
  assert_success
  assert_equal "$(tr '\n' , <"$RAN")" 'a 7,a 8,a 9,'
  : >"$RAN"
  run outside env JOBS=1 RESULTS="$BATS_TEST_TMPDIR/all" scripts/test test
  assert_success
  refute_output --partial ', part'
  assert_equal "$(wc -l <"$RAN" | tr -d ' ')" 9
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/all"
  assert_success
}

@test "parts: a failing test fails its part, and the tests don't see PART or RESULTS" {
  many a 6
  # shellcheck disable=SC2016 # for the sample to expand
  sample a 'sees nothing' '[ -z "${PART+x}${RESULTS+x}" ]'
  sample a 'fails' 'false'
  run part_of 1/2
  assert_success
  run part_of 2/2
  assert_failure 1
  assert_output --partial 'test: 2 tests, 1 failed, '
}

@test "parts: what can't work is refused before a test runs, and leaves the results file alone" {
  many a 13 # 3 groups
  local part file="$BATS_TEST_TMPDIR/kept"
  echo kept >"$file"
  for part in 0/4 5/4 1 a/b 1/0 01/4 1/100 1/2/3 -1/2; do
    run outside env PART="$part" RESULTS="$file" scripts/test test
    assert_failure 2
    assert_output "test: PART takes a part and the number of parts (at most 99), such as 2/4, not: $part"
  done
  for part in 1/4 4/4; do
    run outside env PART="$part" RESULTS="$file" scripts/test test
    assert_failure 2
    assert_output 'test: 4 parts are too many for the 3 groups of tests in test; use fewer.'
  done
  for part in '' 1/2; do
    run outside env PART="$part" RESULTS="$file" scripts/test test --filter a
    assert_failure 2
    assert_output "test: PART and RESULTS don't work with --filter; leave one of them out."
  done
  assert_equal "$(cat "$file")" kept
  run outside env RESULTS="$BATS_TEST_TMPDIR/nowhere/r" scripts/test test
  assert_failure 2
  assert_output --partial "can't write RESULTS to "
  assert_equal "$(cat "$RAN")" ''
  assert_equal "$(leftovers)" ''
}

@test "parts: the folder may be written as ./test or test/" {
  many a 2
  local dir
  for dir in ./test test/ .//test// test; do
    run outside env RESULTS="$BATS_TEST_TMPDIR/r" scripts/test "$dir"
    assert_success
    assert_equal "$(cut -f 3 "$BATS_TEST_TMPDIR/r")" 'test/a.bats'
    run outside scripts/test-parts "$dir" "$BATS_TEST_TMPDIR/r"
    assert_success
  done
  # These are the current folder, never the root of the disk.
  rm "$REPO/.deps" # so that bats' own tests aren't found there
  for dir in . ./ .// .///; do
    run outside scripts/test-parts "$dir" "$BATS_TEST_TMPDIR/r"
    assert_failure 1
    assert_line 'test-parts: no part ran ./test/a.bats.'
  done
  mkdir -p "$REPO/.deps/bats-core/bin"
  # shellcheck disable=SC2016 # for the fake bats to expand
  printf '#!/bin/bash\necho "${@: -1}" >>"$RAN"\n' >"$REPO/.deps/bats-core/bin/bats"
  chmod +x "$REPO/.deps/bats-core/bin/bats"
  for dir in . ./ .// .///; do
    : >"$RAN"
    run outside env JOBS=1 scripts/test "$dir"
    assert_equal "$(cat "$RAN")" .
  done
}

@test "test-parts: wrong results fail, and say what is wrong" {
  many a 2
  results '1 1 test/a.bats 2 3'
  many b 2 # a file that no group has
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 1
  assert_line 'test-parts: no part ran test/b.bats.'

  results '1 2 test/a.bats 2 3' '2 3 test/b.bats 2 3'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 1
  assert_line --partial 'the parts disagree on the number of groups'

  local line
  for line in '1 1 test/a.bats 2' '1 1 test/a.bats 2 x' '0 1 test/a.bats 2 3' '2 1 test/a.bats 2 3' '1 1  2 3' 'x'; do
    results "$line"
    run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
    assert_failure 1
    assert_line --partial "r, line 1 isn't a result of scripts/test"
  done

  # Every file covered, and one more group: without a file, or with one that isn't there.
  results '1 3 test/a.bats 2 3' '2 3 test/b.bats 2 3' '3 3  1 3'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 1
  assert_line --partial "r, line 3 isn't a result of scripts/test"
  results '1 3 test/a.bats 2 3' '2 3 test/b.bats 2 3' '3 3 test/c.bats 1 3'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 1
  assert_line "test-parts: the results name test/c.bats, which isn't a test file here."

  # A folder that can't be looked into: what is in it would be missed.
  results '1 2 test/a.bats 2 3' '2 2 test/b.bats 2 3'
  mkdir "$BATS_TEST_TMPDIR/bin"
  printf '#!/bin/bash\nprintf "test/a.bats\\ntest/b.bats\\n"\nexit 1\n' >"$BATS_TEST_TMPDIR/bin/find"
  chmod +x "$BATS_TEST_TMPDIR/bin/find"
  run outside env PATH="$BATS_TEST_TMPDIR/bin:$PATH" scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 2
  assert_output --partial "can't list the test files in test"

  : >"$BATS_TEST_TMPDIR/r"
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_failure 1
  assert_line 'test-parts: the files have no results.'
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/missing"
  assert_failure 2
  run outside scripts/test-parts test
  assert_failure 2
}

@test "test-parts: the 10 slowest files, slowest first, with their groups added up" {
  local i lines=('1 13 test/f1.bats 6 100' '2 13 test/f1.bats 1 50')
  many f1 1
  for i in {2..12}; do
    many "f$i" 1
    lines+=("$((i + 1)) 13 test/f$i.bats 1 $((i * 10))")
  done
  results "${lines[@]}"
  run outside scripts/test-parts test "$BATS_TEST_TMPDIR/r"
  assert_success
  assert_equal "$(grep -o 'test/f.*' <<<"$output" | tr '\n' ' ')" \
    "$(printf 'test/f%s.bats ' 1 12 11 10 9 8 7 6 5 4)"
  assert_equal "$(grep 'test/f1.bats' <<<"$output" | tr -s ' ')" ' 150 7 test/f1.bats'
}

# ---- the failed tests, once more (#187) ------------------------------------------------------

# Samples that pass and, until $RAN.fixed is there, two that fail.
failing_suite() {
  many a 8
  # shellcheck disable=SC2016 # for the sample to expand
  local body='echo x >>"$RAN"; echo start >>"$RAN.order"; sleep 0.3; echo end >>"$RAN.order"; [ -e "$RAN.fixed" ]'
  # shellcheck disable=SC2016 # as a test file has it
  sample a 'is $5 (or .*) [x] \"quoted\"' "$body"
  sample b 'b fails' "$body"
  many b 2
  LIST="$BATS_TEST_TMPDIR/list"
}

@test "once more: the list has the failed tests, and only those run again, one at a time" {
  failing_suite
  run outside env JOBS=4 HOPPER_FAILED_TESTS="$LIST" scripts/test test
  assert_failure 1
  # shellcheck disable=SC2016 # as the test file has it
  assert_equal "$(sort "$LIST")" "$(printf 'test/a.bats\t%s\ntest/b.bats\t%s' 'is $5 (or .*) [x] \"quoted\"' 'b fails')"
  run outside env JOBS=4 HOPPER_RETRY_TESTS="$LIST" scripts/test test
  assert_failure 1
  assert_output --partial 'test: 2 tests, 2 failed, '
  touch "$RAN.fixed"
  : >"$RAN"
  rm "$RAN.order"
  run outside env JOBS=4 HOPPER_RETRY_TESTS="$LIST" scripts/test test
  assert_success
  assert_output --partial 'test: 2 tests, 0 failed, '
  assert_output --partial ', 1 at a time'
  assert_equal "$(paste -sd, - <"$RAN")" x,x
  assert_equal "$(paste -sd, - <"$RAN.order")" start,end,start,end
  assert_equal "$(leftovers)" ''
}

@test "once more: JOBS=1 writes the list too; a part, or a flag for the whole run, writes none" {
  failing_suite
  run outside env JOBS=1 HOPPER_FAILED_TESTS="$LIST" scripts/test test
  assert_failure 1
  assert_equal "$(wc -l <"$LIST" | tr -d ' ')" 2
  rm "$LIST"
  run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test --filter 'b fails'
  assert_failure 1
  assert_line --partial 'not ok 1 b fails'
  [ ! -e "$LIST" ]
  run outside env HOPPER_FAILED_TESTS="$LIST" PART=1/1 scripts/test test
  assert_failure 1
  [ ! -e "$LIST" ]
}

@test "once more: another problem beside the failed tests empties the list" {
  failing_suite
  many c 2
  printf 'no_such_command\n' >>"$REPO/test/c.bats"
  echo 'from before' >"$LIST"
  run outside env JOBS=2 HOPPER_FAILED_TESTS="$LIST" scripts/test test
  assert_failure 1
  [ -e "$LIST" ]
  [ ! -s "$LIST" ]
}

@test "once more: a setup_file or teardown_file that fails isn't taken for its file's only test" {
  local which
  LIST="$BATS_TEST_TMPDIR/list"
  for which in setup_file teardown_file; do
    rm -f "$REPO/test/a.bats"
    many a 1
    printf '%s() { false; }\n' "$which" >>"$REPO/test/a.bats"
    rm -f "$LIST"
    run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test
    assert_failure 1
    assert_output --partial "$which failed"
    [ -e "$LIST" ]
    [ ! -s "$LIST" ]
  done
}

@test "once more: a test is told from a setup_file by whether it started, not by its name" {
  LIST="$BATS_TEST_TMPDIR/list"
  sample a 'setup_file failed' 'false'
  many a 2
  run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test --print-output-on-failure
  assert_failure 1
  assert_equal "$(cat "$LIST")" $'test/a.bats\tsetup_file failed'
  assert_line 'not ok 1 setup_file failed'
  refute_line --regexp '^(begin|suite) '
  # The same name, and now it is the setup_file that fails.
  rm "$REPO/test/a.bats" "$LIST"
  sample a 'setup_file failed' 'true'
  printf 'setup_file() { false; }\n' >>"$REPO/test/a.bats"
  run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test
  assert_failure 1
  [ -e "$LIST" ]
  [ ! -s "$LIST" ]
}

@test "once more: a failed test that is skipped the second time hasn't passed (audit 3)" {
  LIST="$BATS_TEST_TMPDIR/list"
  many a 2
  # shellcheck disable=SC2016 # for the sample to expand
  local where again='if [ -e "$RAN.again" ]; then skip "unavailable"; fi'
  for where in test file; do
    rm -f "$REPO/test/b.bats" "$RAN.again" "$LIST"
    if [ "$where" = test ]; then
      sample b 'b' "$again; false"
    else
      sample b 'b' 'false'
      printf 'setup_file() { %s; }\n' "$again" >>"$REPO/test/b.bats"
    fi
    run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test
    assert_failure 1
    assert_equal "$(cat "$LIST")" $'test/b.bats\tb'
    touch "$RAN.again"
    run outside env HOPPER_RETRY_TESTS="$LIST" scripts/test test
    assert_failure 1
    assert_line --partial '# skip unavailable'
    assert_output --partial "was skipped when it ran again, so nothing shows that it passes: b"
    # In a whole run, a skipped test is no failure.
    run outside scripts/test test
    assert_success
  done
}

@test "once more: a name with # skip in it is no skipped test, unless it is skipped (audit 4)" {
  LIST="$BATS_TEST_TMPDIR/list"
  local name flag
  for name in 'accepts # skip directive' 'ends in # skip'; do
    for flag in '' --timing; do
      rm -f "$REPO/test/a.bats" "$RAN.again" "$RAN.skip" "$LIST"
      # shellcheck disable=SC2016 # for the sample to expand
      sample a "$name" 'if [ -e "$RAN.skip" ]; then skip; fi; [ -e "$RAN.again" ]'
      run outside env HOPPER_FAILED_TESTS="$LIST" scripts/test test ${flag:+"$flag"}
      assert_failure 1
      assert_equal "$(cat "$LIST")" $'test/a.bats\t'"$name"
      touch "$RAN.again"
      run outside env HOPPER_RETRY_TESTS="$LIST" scripts/test test ${flag:+"$flag"}
      assert_success
      assert_line --partial "ok 1 $name"
      refute_line --regexp '^(begin|suite) '
      touch "$RAN.skip"
      run outside env HOPPER_RETRY_TESTS="$LIST" scripts/test test ${flag:+"$flag"}
      assert_failure 1
      assert_output --partial "was skipped when it ran again, so nothing shows that it passes: $name"
    done
  done
}

@test "once more: a folder that the list doesn't name runs whole" {
  mkdir "$REPO/test/unit" "$REPO/test/unit_extra"
  many unit/a 3
  many unit_extra/a 2
  LIST="$BATS_TEST_TMPDIR/list"
  printf 'test/unit_extra/a.bats\tunit_extra/a 2\n' >"$LIST"
  run outside env HOPPER_RETRY_TESTS="$LIST" scripts/test test/unit
  assert_success
  assert_equal "$(sort "$RAN" | paste -sd, -)" 'unit/a 1,unit/a 2,unit/a 3'
}

@test "once more: what can't work is refused before a test runs" {
  many a 3
  LIST="$BATS_TEST_TMPDIR/list"
  again() { run outside env HOPPER_RETRY_TESTS="$LIST" "$@"; }
  again scripts/test test
  assert_failure 2
  assert_output --partial "can't read HOPPER_RETRY_TESTS"
  printf 'test/a.bats\ta 9\n' >"$LIST"
  again scripts/test test
  assert_failure 2
  assert_output --partial "isn't in test/a.bats exactly once: a 9"
  printf 'test/gone.bats\ta 1\n' >"$LIST"
  again scripts/test test
  assert_failure 2
  assert_output --partial "a test file that isn't there: test/gone.bats"
  printf 'test/a.bats\ta 1\n' >"$LIST"
  again PART=1/1 scripts/test test
  assert_failure 2
  again RESULTS="$BATS_TEST_TMPDIR/results" scripts/test test
  assert_failure 2
  again scripts/test test --filter a
  assert_failure 2
  assert_output --partial "doesn't work with --filter"
  [ ! -s "$RAN" ]
  assert_equal "$(leftovers)" ''
}

@test "the tests don't see the HOPPER_HOME of the hopper that runs them, as under a train (#355)" {
  printf 'load %q\n' "$REPO_ROOT/test/helpers" >"$REPO/test/h.bats"
  # shellcheck disable=SC2016 # for the sample to expand
  sample h 'no hopper home' '[ -z "${HOPPER_HOME+x}" ] && [ "$(. "$REPO_ROOT/lib/hopper/go.sh" && cli_home)" = "$REPO_ROOT" ]'
  mkdir "$BATS_TEST_TMPDIR/empty"
  run outside env HOPPER_HOME="$BATS_TEST_TMPDIR/empty" scripts/test test
  assert_success
  assert_output --partial 'test: 1 tests, 0 failed, '
}

@test "once more: relative paths are from the folder it was started in, and the tests see neither" {
  many a 2
  # shellcheck disable=SC2016 # for the sample to expand
  sample a 'sees nothing' '[ -z "${HOPPER_FAILED_TESTS+x}${HOPPER_RETRY_TESTS+x}" ]'
  sample a 'fails' 'false'
  mkdir "$REPO/sub"
  run outside bash -c 'cd sub && HOPPER_FAILED_TESTS=list ../scripts/test test'
  assert_failure 1
  assert_equal "$(cat "$REPO/sub/list")" $'test/a.bats\tfails'
  printf '  \ntest/a.bats\tsees nothing\n\n \t \n' >"$REPO/sub/list" # blank lines don't count
  run outside bash -c 'cd sub && HOPPER_RETRY_TESTS=list ../scripts/test test'
  assert_success
  assert_output --partial 'test: 1 tests, 0 failed, '
}

@test "ci: the required Mac check needs every part of a full run, and the parts are 1 to N" {
  local ci="$REPO_ROOT/.github/workflows/ci.yml" list
  run sed -n '/^  test-macos-parts:$/,/^  test-macos-short:$/p' "$ci"
  assert_line '    runs-on: macos-latest'
  # shellcheck disable=SC2016 # GitHub's syntax, not the shell's
  assert_line '          PART: ${{ matrix.part }}/${{ strategy.job-total }}'
  list="$(sed -n 's/^ *part: \[\(.*\)\]$/\1/p' <<<"$output" | tr -d ' ' | tr , '\n')"
  [ "$(wc -l <<<"$list")" -gt 1 ]
  assert_equal "$list" "$(seq 1 "$(wc -l <<<"$list")")"
  run sed -n '/^  test-macos:$/,/^  go:$/p' "$ci"
  assert_line '    name: test (macos-latest)'
  assert_line '    needs: [plan, test-macos-parts, test-macos-short]'
  # shellcheck disable=SC2016
  assert_line "    if: \${{ always() && needs.plan.outputs.tested != 'true' }}"
  # shellcheck disable=SC2016
  assert_line '          PARTS: ${{ needs.test-macos-parts.result }}'
  # shellcheck disable=SC2016
  assert_line '          SHORT: ${{ needs.test-macos-short.result }}'
  # shellcheck disable=SC2016
  assert_output --partial '[ "$PARTS" = success ] ||'
  # shellcheck disable=SC2016
  assert_output --partial '[ "$SHORT" = success ] ||'
  assert_output --partial 'scripts/test-parts test '
  # The full run's steps only on a full run, the short one's only on a short run.
  assert_equal "$(grep -c "        if: \${{ needs.plan.outputs.full != 'false' }}" <<<"$output")" 4
  assert_equal "$(grep -c "        if: \${{ needs.plan.outputs.full == 'false' }}" <<<"$output")" 1
  assert_equal "$(grep -c 'name: test (macos-latest)$' "$ci")" 1
  assert_equal "$(grep -c 'name: test (ubuntu-latest)$' "$ci")" 1
}

@test "ci: an ordinary pull request gets the short Mac run, and anything else or a failed plan the full one (#362)" {
  local ci="$REPO_ROOT/.github/workflows/ci.yml"
  run sed -n '/^  test-macos-parts:$/,/^  test-macos-short:$/p' "$ci"
  assert_line '    needs: plan'
  assert_line "    if: \${{ !cancelled() && needs.plan.outputs.tested != 'true' && needs.plan.outputs.full != 'false' }}"
  run sed -n '/^  test-macos-short:$/,/^  test-macos:$/p' "$ci"
  assert_line '    name: test (macos-latest) short'
  assert_line '    runs-on: macos-latest'
  assert_line '    needs: plan'
  assert_line "    if: \${{ !cancelled() && needs.plan.outputs.tested != 'true' && needs.plan.outputs.full == 'false' }}"
  assert_line '        run: go run -C cli ./cmd/ci bash-parse'
  # shellcheck disable=SC2016 # the workflow's variables
  assert_line '          go run -C cli ./cmd/ci macos-tests "$RUNNER_TEMP/macos.list"'
  # shellcheck disable=SC2016
  assert_line '          HOPPER_RETRY_TESTS="$RUNNER_TEMP/macos.list" make test'
  # why goes to the shell as a setting, never into its text.
  run grep -c 'outputs.why' "$ci"
  assert_output 2
  # shellcheck disable=SC2016
  grep -qxF '      WHY: ${{ needs.plan.outputs.why }}' "$ci"
}

@test "ci: the plan runs on every event, and the Mac jobs are left out only on a push that repeats a full run (#247, #362)" {
  local ci="$REPO_ROOT/.github/workflows/ci.yml"
  run sed -n '/^  plan:$/,/^  lint:$/p' "$ci"
  refute_line --partial '    if:'
  assert_line '      actions: read'
  assert_line '      pull-requests: read'
  assert_line '          fetch-depth: 0'
  assert_line '          go-version-file: cli/go.mod'
  # shellcheck disable=SC2016 # the workflow's variable
  assert_line '        run: go run -C cli ./cmd/ci plan >>"$GITHUB_OUTPUT"'
  run sed -n '/^  go:$/,/^  secrets:$/p' "$ci"
  assert_line '    needs: plan'
  assert_line "    if: \${{ !cancelled() }}"
  run grep -cw 'repeat' "$ci" # the job's old name
  assert_output 0
  [ ! -e "$REPO_ROOT/scripts/ci-repeats" ]
}

@test "ci: a newer push cancels the older run, but never a release branch's (#247)" {
  run sed -n '/^concurrency:$/,/^$/p' "$REPO_ROOT/.github/workflows/ci.yml"
  assert_line "  group: ci-\${{ github.ref }}\${{ startsWith(github.head_ref, 'release/') && format('-{0}', github.run_id) || '' }}"
  assert_line '  cancel-in-progress: true'
}
