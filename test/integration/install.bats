#!/usr/bin/env bats
# install.sh: links in a temp prefix and HOME; uninstall removes only its own links.

load '../helpers'

setup() { use_temp_home; }

@test "install links hopper and the skill; uninstall removes them" {
  run "$REPO_ROOT/install.sh" --prefix "$HOME/.local"
  assert_success
  [ -L "$HOME/.local/bin/hopper" ]
  [ -L "$HOME/.claude/skills/hopper" ]
  run "$HOME/.local/bin/hopper" --version
  assert_output --regexp '^hopper [0-9]+\.[0-9]+\.[0-9]+$'
  run "$REPO_ROOT/install.sh" --prefix "$HOME/.local" --uninstall
  assert_success
  [ ! -e "$HOME/.local/bin/hopper" ]
  [ ! -e "$HOME/.claude/skills/hopper" ]
}

@test "install won't replace a file that isn't its link" {
  mkdir -p "$HOME/.local/bin"
  echo mine >"$HOME/.local/bin/hopper"
  run "$REPO_ROOT/install.sh" --prefix "$HOME/.local" --no-skill
  assert_failure 1
  assert_equal "$(cat "$HOME/.local/bin/hopper")" mine
}
