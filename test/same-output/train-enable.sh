# shellcheck shell=bash
# hopper train enable, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train enable"

EXAMPLE="$SAME_ROOT/test/fixtures/train/conductor.json"

github() { # JQ-EDIT: GitHub has the example, changed
  use_mock_gh
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer api-rest "$(jq "$1" "$EXAMPLE")"
}
checkout_of() { # FOLDER REPO
  git init -q "$HOME/git/$1" && git -C "$HOME/git/$1" remote add origin "git@github.com:$2.git"
}

case_arguments() {
  github .
  hopper_run train enable
  hopper_run train enable --all
  hopper_run train enable o/app --all
  hopper_run train enable o/app --reason x
  hopper_run train enable o/app --reason ''
  hopper_run train enable --reason
  hopper_run train enable o/app o/web
  hopper_run train enable 'o/app#1'
  hopper_run train enable ''
  hopper_run train enable -x
}

case_block_list() {
  local edit
  for edit in . '.deploy.command = ["gh", "workflow", "run", "d.yml", "-f", "sha={sha}"] | .deploy.rollback = ["bin/back", "--to", "{sha}", "now"]' \
    '.deploy.command = ["bin/deploy", "--now", "-x"]' '.deploy = {none: true}' '.deploy = {none: true} | del(.guard)' \
    '.guard.block = ["kamal  deploy", "é \u0007 x", "two\nlines", "last\n\n"]'; do
    github "$edit"
    hopper_run train enable O/App
  done
}

case_block_list_nul() {
  github '.guard.block = ["a\u0000b", "c\u0000"]'
  hopper_run train enable o/app
  differs_like stderr '*ignored null byte in input*' '' "bash says that it drops a NUL byte; the block list is the same"
}

case_github_fails() {
  github .
  answer_exit api-rest 1 'gh: Not Found (HTTP 404)'
  hopper_run train enable o/app
  answer_exit api-rest 1 'gh: something broke'
  hopper_run train enable o/app
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":null}}}'
  hopper_run train enable o/app
  answer_exit HopperDefaultBranch 1 'gh: not logged in'
  hopper_run train enable o/app
}

case_invalid() {
  github '.version = 2 | .lanes.count = 50'
  hopper_run train enable o/app
  answer api-rest '[]'
  hopper_run train enable o/app
}

case_checkouts() {
  github .
  checkout_of app-lane1 o/app
  hopper_run train enable o/app
  checkout_of app o/app
  hopper_run train enable O/App
  git -C "$HOME/git/app" -c user.name=t -c user.email=t@t commit -q --allow-empty -m x
  git -C "$HOME/git/app" worktree add -q "$HOME/git/web"
  mv "$HOME/git/app" "$HOME/app"
  git -C "$HOME/app" worktree repair -q "$HOME/git/web" 2>/dev/null
  rm -rf "$HOME/git/app-lane1"
  hopper_run train enable o/app # only a linked worktree is there
  write_config "checkout.o/app=$HOME/gone"
  hopper_run train enable o/app
  write_config "checkout.o/app=$HOME/app"
  hopper_run train enable o/app
  git init -q "$HOME/git/"$'web\nx'
  write_config "checkout.o/app=~/git/web"$'\n'
  hopper_run train enable o/app
  rm -rf "$HOME/app" "$HOME/git" # its files differ between two runs
}

case_last_train_elsewhere() {
  github .
  checkout_of app o/app
  local runs="$XDG_STATE_HOME/hopper/trains/o/app/runs" id
  mkdir -p "$HOME/old-train" "$HOME/older-train"
  for id in 20261210-2 20261210-10 20261209-11; do mkdir -p "$runs/$id"; done
  printf '{"worktree": "%s"}' "$HOME/older-train" >"$runs/20261210-2/state.json"
  printf '{"worktree": "%s"}' "$HOME/old-train" >"$runs/20261210-10/state.json"
  echo nope >"$runs/20261209-11/state.json"
  hopper_run train enable O/App
  ln -s "$HOME/old-train" "$HOME/git/app-train"
  hopper_run train enable o/app
  rm -r "$HOME/old-train"
  hopper_run train enable o/app
  rm -rf "$HOME/git"
}

case_cannot_write() {
  github .
  local why="without mkdir's own message before ours"
  mkdir -p "$XDG_STATE_HOME/hopper"
  : >"$XDG_STATE_HOME/hopper/trains"
  hopper_run train enable o/app
  differs_like stderr "*hopper: can't create *" "hopper: can't create $XDG_STATE_HOME/hopper/trains/o/app" "$why"
}
