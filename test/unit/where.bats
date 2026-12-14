#!/usr/bin/env bats
# hopper where: finding a local checkout from git remotes and config.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
}

mkrepo() { # DIR ORIGIN-URL
  mkdir -p "$1"
  git -C "$1" init -q
  git -C "$1" remote add origin "$2"
}

gitc() { git -c user.name=t -c user.email=t@example.com "$@"; }

mkworktree() { # MAIN DIR BRANCH
  gitc -C "$1" commit -q --allow-empty -m init
  git -C "$1" worktree add -q "$2" -b "$3"
}

real() { (cd -P "$1" && pwd -P); }

@test "where: the main checkout wins over a worktree that sorts first (#6)" {
  mkrepo "$HOME/git/app" git@github.com:o/app.git
  mkworktree "$HOME/git/app" "$HOME/git/app-changelog" changelog
  run --separate-stderr "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/app")"
  [ -z "$stderr" ]
}

@test "where: a main checkout in a later root wins over a worktree in an earlier one" {
  mkrepo "$HOME/b/app" git@github.com:o/app.git
  mkworktree "$HOME/b/app" "$HOME/a/app" feat
  write_config 'root=~/a' 'root=~/b'
  run "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/b/app")"
}

@test "where: falls back to a worktree when there is no main checkout, and says so" {
  mkrepo "$HOME/elsewhere/app" git@github.com:o/app.git
  mkworktree "$HOME/elsewhere/app" "$HOME/git/app-wt" feat
  run --separate-stderr "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/app-wt")"
  [[ "$stderr" == *"no main checkout of o/app found; using the worktree at"* ]]
}

@test "where: a main checkout with a separate git dir still wins" {
  mkdir -p "$HOME/git/app" "$HOME/gitdirs"
  git -C "$HOME/git/app" init -q --separate-git-dir "$HOME/gitdirs/app"
  git -C "$HOME/git/app" remote add origin git@github.com:o/app.git
  [ -f "$HOME/git/app/.git" ]
  mkworktree "$HOME/git/app" "$HOME/git/app-changelog" changelog
  run "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/app")"
}

@test "where: unusable rev-parse output (old git) counts as a worktree, not a crash" {
  mkrepo "$HOME/git/app" git@github.com:o/app.git
  mkworktree "$HOME/git/app" "$HOME/git/app-changelog" changelog
  local realgit wrap="$BATS_TEST_TMPDIR/oldgit"
  realgit="$(command -v git)"
  mkdir -p "$wrap"
  # Like git before 2.5: echoes the options it doesn't know and exits 0.
  # shellcheck disable=SC2016 # the wrapper's own $@, written literally
  printf '#!/bin/bash\nfor a in "$@"; do [ "$a" = rev-parse ] && { for b in "$@"; do case "$b" in --*) echo "$b" ;; esac; done; exit 0; }; done\nexec %q "$@"\n' "$realgit" >"$wrap/git"
  chmod +x "$wrap/git"
  PATH="$wrap:$PATH" run --separate-stderr "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/app-changelog")" # first in scan order
  [[ "$stderr" == *"using the worktree at"* ]]
}

@test "where: of several clones, the one named like the repo wins (#28)" {
  mkrepo "$HOME/git/app-lane1" git@github.com:o/app.git
  mkrepo "$HOME/git/App" git@github.com:o/app.git
  run --separate-stderr "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/App")"
  # In a later root too.
  mkrepo "$HOME/b/app" git@github.com:o/app.git
  rm -rf "$HOME/git/App"
  write_config 'root=~/git' 'root=~/b'
  run "$HOPPER" where o/app
  assert_output "$(real "$HOME/b/app")"
  # The override still wins.
  write_config 'root=~/git' 'root=~/b' "checkout.o/app=$HOME/git/app-lane1"
  run "$HOPPER" where o/app
  assert_output "$(real "$HOME/git/app-lane1")"
}

@test "where: a checkout override matches the repo in any case (#28 audit)" {
  mkrepo "$HOME/git/app" git@github.com:o/app.git
  mkrepo "$HOME/git/mine" git@github.com:o/app.git
  write_config "checkout.O/App=$HOME/git/mine"
  local r
  for r in o/app O/App; do
    run "$HOPPER" where "$r"
    assert_output "$(real "$HOME/git/mine")"
  done
  # Another repo's override isn't it.
  write_config "checkout.o/app2=$HOME/git/mine"
  run "$HOPPER" where o/app
  assert_output "$(real "$HOME/git/app")"
}

@test "where: with no clone named like the repo, the first by name" {
  mkrepo "$HOME/git/app-two" git@github.com:o/app.git
  mkrepo "$HOME/git/app-one" git@github.com:o/app.git
  run "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/git/app-one")"
}

@test "where: a release folder is never the checkout (#28)" {
  mkrepo "$HOME/git/app-train" git@github.com:o/app.git
  git -C "$HOME/git/app-train" config hopper.releaseFolder true
  run "$HOPPER" where o/app
  assert_failure 3
  mkrepo "$HOME/git/app-zlane" git@github.com:o/app.git
  run "$HOPPER" where o/app
  assert_output "$(real "$HOME/git/app-zlane")"
  mkrepo "$HOME/git/app" git@github.com:o/app.git
  run "$HOPPER" where o/app
  assert_output "$(real "$HOME/git/app")"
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

# The guard, wake and the trains still read a remote's URL in shell.
@test "where: the shell's origin_repo reads the same URLs (#95)" {
  # shellcheck source=../../lib/hopper/common.sh
  . "$REPO_ROOT/lib/hopper/common.sh"
  # shellcheck source=../../lib/hopper/cmd_read.sh
  . "$REPO_ROOT/lib/hopper/cmd_read.sh"
  local url ours=0
  for url in git@github.com:o/app.git git@github.com:o/app/ git@github.com:o/app.git/ ssh://git@github.com/o/app \
    https://github.com/O/App http://github.com/o/app.git https://me:pw@github.com/o/app https://x/y@github.com/o/app \
    https://a@github.com/b@github.com/o/app http://me@github.com/o/app ssh://github.com/o/app git@gitlab.com:o/app \
    https://github.com.evil.com/o/app https://github.com/o/app/x https://github.com/o/app// https://github.com/; do
    mkrepo "$HOME/git/x" "$url"
    run "$HOPPER" where o/app
    if [ "$(lower "$(origin_repo "$url" || true)")" = o/app ]; then
      assert_success
      ours=$((ours + 1))
    else
      assert_failure 3
    fi
    rm -rf "$HOME/git/x"
  done
  assert_equal "$ours" 8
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

@test "where: a config folder with .. after a link is the one that the link leads to (train audit, #95)" {
  mkrepo "$HOME/right/app" git@github.com:o/app.git
  mkrepo "$HOME/wrong/app" git@github.com:o/app.git
  mkdir -p "$HOME/far/in" "$HOME/far/hopper" "$HOME/hopper"
  ln -s far/in "$HOME/link"
  printf 'root=~/right\n' >"$HOME/far/hopper/config"
  printf 'root=~/wrong\n' >"$HOME/hopper/config"
  export XDG_CONFIG_HOME="$HOME/link/.."
  run "$HOPPER" where o/app
  assert_success
  assert_output "$(real "$HOME/right/app")"
}
