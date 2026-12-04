#!/usr/bin/env bats
# hopper where: finding a local checkout from git remotes and config.

load '../helpers'

setup() {
  use_temp_home
  use_mock_gh
}

mkrepo() { # DIR ORIGIN-URL
  mkdir -p "$1"
  git -C "$1" init -q
  git -C "$1" remote add origin "$2"
}

@test "where: finds ssh and https checkouts under the default root" {
  mkrepo "$HOME/git/app" git@github.com:o/app.git
  mkrepo "$HOME/git/other" https://github.com/O/Other
  run "$HOPPER" where o/app
  assert_success
  assert_output "$(cd -P "$HOME/git/app" && pwd -P)"
  run "$HOPPER" where o/other#3
  assert_success
  assert_output "$(cd -P "$HOME/git/other" && pwd -P)"
}

@test "where: a bare issue number means the current repo" {
  mkrepo "$HOME/git/app" ssh://git@github.com/o/app.git
  run "$HOPPER" where '#4'
  assert_success
  assert_output "$(cd -P "$HOME/git/app" && pwd -P)"
}

@test "where: roots from config, and a checkout override wins" {
  mkrepo "$HOME/src/app" git@github.com:o/app.git
  mkrepo "$HOME/elsewhere/app2" git@github.com:o/app.git
  write_config 'root=~/src'
  run "$HOPPER" where o/app
  assert_output "$(cd -P "$HOME/src/app" && pwd -P)"
  write_config 'root=~/src' "checkout.o/app=$HOME/elsewhere/app2"
  run "$HOPPER" where o/app
  assert_output "$(cd -P "$HOME/elsewhere/app2" && pwd -P)"
}

@test "where: an owner that starts with a digit is a repo, not an issue number" {
  mkrepo "$HOME/git/app" git@github.com:123team/app.git
  run "$HOPPER" where 123team/app
  assert_success
  assert_output "$(cd -P "$HOME/git/app" && pwd -P)"
}

@test "where: no match exits 3 and says how to fix it" {
  mkrepo "$HOME/git/app" git@github.com:o/app-fork.git
  mkrepo "$HOME/git/gl" git@gitlab.com:o/app.git
  run "$HOPPER" where o/app
  assert_failure 3
  assert_output --partial 'no local checkout of o/app'
  assert_output --partial 'checkout.o/app='
}

@test "where: a missing override directory is an error" {
  write_config "checkout.o/app=$HOME/nope"
  run "$HOPPER" where o/app
  assert_failure 1
  assert_output --partial "doesn't exist"
}

@test "review-id command validates its arguments" {
  run "$HOPPER" review-id o/hopper 12
  assert_success
  assert_output hopper-hopper-12
  run "$HOPPER" review-id hopper 12
  assert_failure 2
  run "$HOPPER" review-id o/hopper
  assert_failure 2
}
