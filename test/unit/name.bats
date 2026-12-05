#!/usr/bin/env bats
# hopper name: a short session name from the issue title.

load '../helpers'

setup() {
  use_temp_home
  use_mock_gh
}

title() { answer issue-view "$(jq -nc --arg t "$1" '{title: $t}')"; }

valid() { # NAME: a valid rex-pair open --name, at most 40 characters
  [[ "$1" =~ ^[a-z0-9][a-z0-9-]{0,63}$ ]] && [ "${#1}" -le 40 ]
}

@test "name: repo, then up to three kept words" {
  title "Automate search indexing: sitemap freshness, Search Console resubmits"
  run "$HOPPER" name o/golfmajors#68
  assert_success
  assert_output golfmajors-searchindexingsitemap
  valid "$output"
}

@test "name: short, all-digit and stop words are dropped" {
  title "/sw.js gets a 404 every minute"
  run "$HOPPER" name o/app#57
  assert_output app-getsminute
}

@test "name: punctuation splits words; words of the repo name are dropped" {
  title "staging->main push (ops)"
  run "$HOPPER" name o/app#3
  assert_output app-stagingmainpush
  title "hopper name REF: a short session name"
  run "$HOPPER" name o/hopper#9
  assert_output hopper-nameshortsession
}

@test "name: nothing usable falls back to repo-N" {
  title "Add the fix"
  run "$HOPPER" name o/app#12
  assert_output app-12
  title ""
  run "$HOPPER" name o/app#12
  assert_output app-12
}

@test "name: a word with non-ASCII letters is dropped whole" {
  title "Café Ünïcode menu"
  run "$HOPPER" name o/app#5
  assert_output app-menu
}

@test "name: a long repo is cut to 24 characters; a word that doesn't fit stops the list" {
  title "Golfers leaderboard internationalization"
  run "$HOPPER" name o/A_Very.Long_Repository-Name-That-Goes-On#7
  assert_success
  assert_output a-very-long-repository-golfers
  valid "$output"
  title "Internationalization everywhere"
  run "$HOPPER" name o/A_Very.Long_Repository-Name-That-Goes-On#7
  assert_output a-very-long-repository-7
  valid "$output"
}

@test "name: every output is a valid session name" {
  local t
  for t in "Fix it" "Ⓐ Ⓑ" "--- leading dashes ---" "UPPER Case WORDS here" "x y z"; do
    title "$t"
    run "$HOPPER" name o/My_Repo#42
    assert_success
    valid "$output"
  done
}

@test "name: an unreadable issue exits 1; a bad ref exits 2" {
  answer_exit issue-view 1 "not found"
  run "$HOPPER" name o/app#9
  assert_failure 1
  assert_output --partial "can't read o/app#9"
  run "$HOPPER" name 'o/app#x'
  assert_failure 2
}
