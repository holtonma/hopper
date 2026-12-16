# shellcheck shell=bash
# The checkouts of the cases for hopper checkout-state and hopper worktree (#97).

# Fixed dates, and nothing from the machine. Cases write what git says about a checkout to a file and
# then delete it: git's own files differ between any two runs.
gits() {
  use_mock_gh
  write_config owner=o project=1
  local day='2026-01-01T00:00:00Z'
  export GIT_AUTHOR_DATE="$day" GIT_COMMITTER_DATE="$day" GIT_CONFIG_GLOBAL="$HOME/gitconfig"
  git config --global user.name t
  git config --global user.email t@example.com
  git config --global init.defaultBranch main
}

# An origin with two commits on main, and its clone git/app.
mkapp() {
  git init -q --bare origin/app.git
  git init -q seed
  save seed a b 'c d'
  save seed e
  git -C seed push -q "$HOME/origin/app.git" main
  git clone -q origin/app.git git/app
  printf 'checkout.o/app=%s\n' "$HOME/git/app" >>"$HOME/.config/hopper/config"
}

# Add FILES to DIR and commit them.
save() { # DIR FILE...
  local dir="$1" f
  shift
  for f in "$@"; do printf '%s\n' "$f" >>"$dir/$f"; done
  git -C "$dir" add -A
  git -C "$dir" commit -q -m "$*"
}

# Push a new commit on BRANCH to the origin.
pushed() { # BRANCH FILE
  git -C seed switch -q "$1" 2>/dev/null || git -C seed switch -q -c "$1" main
  save seed "$2"
  git -C seed push -q "$HOME/origin/app.git" "$1"
}
