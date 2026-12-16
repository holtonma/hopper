# shellcheck shell=bash
# hopper checkout-state, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=checkout-state
# shellcheck source=gits.bash
. "${BASH_SOURCE[0]%/*}/gits.bash"

both() { # DIR
  hopper_run checkout-state "$1"
  hopper_run checkout-state "$1" --json
}

case_branches() {
  gits
  mkapp
  both git/app
  mkdir git/app/sub
  both git/app/sub
  ln -s git/app link
  both link
  pushed main f
  git -C git/app fetch -q
  both git/app
  git -C git/app commit -q --allow-empty -m mine
  both git/app
  git -C git/app switch -q -c fix
  git -C git/app config branch.fix.hopperIssue 'o/app#3'
  both git/app
  git -C git/app switch -q --detach
  both git/app
  git -C git/app worktree add -q "$HOME/git/tree" -b tree origin/main
  both git/tree
  git -C git/app remote set-head origin --delete
  both git/tree
  git -C git/app update-ref refs/remotes/origin/master HEAD
  git -C git/app update-ref -d refs/remotes/origin/main
  both git/tree
  git init -q --separate-git-dir "$HOME/apart" new
  both new
  cd git/tree || return
  hopper_run checkout-state
  cd "$HOME" || return
  rm -rf git seed origin new apart link
}

case_changes() {
  gits
  mkapp
  cd git/app || return
  printf 'x\n' >>a
  both .
  git add a
  both .
  printf 'y\n' >>a
  both .
  git mv b 'new name'
  both .
  git rm -q --cached 'c d'
  both .
  mkdir dir
  printf 'x\n' >dir/one
  printf 'x\n' >dir/two
  printf 'x\n' >$'line\nend'
  git config status.showUntrackedFiles no
  both .
  git reset -q --hard
  git clean -qfd
  git switch -q -c other HEAD~
  printf 'other\n' >e
  git add e
  git commit -q -m other
  git merge -q main >/dev/null 2>&1
  both .
  cd "$HOME" || return
  rm -rf git seed origin
}

# git status prints a rename that is only in the work tree after git add -N.
case_a_rename_in_the_work_tree() {
  gits
  mkapp
  cd git/app || return
  mv e 'M e2'
  git add -N 'M e2'
  hopper_run checkout-state .
  differs stdout "not ok: $HOME/git/app is on main; 1 staged, 2 unstaged" "not ok: $HOME/git/app is on main; 1 unstaged" \
    'the old name of a file that is renamed only in the work tree was counted as another file'
  cd "$HOME" || return
  rm -rf git seed origin
}

case_usage() {
  gits
  mkapp
  hopper_run checkout-state .
  hopper_run checkout-state nope
  hopper_run checkout-state git/app/.git
  hopper_run checkout-state git/app git/app
  hopper_run checkout-state --nope
  hopper_run checkout-state --json --help
  mkdir bin
  printf '#!/bin/bash\ncase " $* " in *" status "*) echo "fatal: no" >&2; exit 128 ;; esac\nexec %q "$@"\n' "$(command -v git)" >bin/git
  chmod +x bin/git
  PATH="$HOME/bin:$PATH" hopper_run checkout-state git/app
  PATH="$HOME/bin:$PATH" hopper_run checkout-state git/app --json
  rm -rf git seed origin bin
}
