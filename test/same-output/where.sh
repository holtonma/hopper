# shellcheck shell=bash
# hopper where, for scripts/same-output, and the train commands that look for a checkout.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=where

# Fixed dates, and nothing from the machine. Cases delete their checkouts: git's own files differ
# between any two runs.
gits() {
  use_mock_gh
  local day='2026-01-01T00:00:00Z'
  export GIT_AUTHOR_DATE="$day" GIT_COMMITTER_DATE="$day" GIT_CONFIG_GLOBAL="$HOME/gitconfig"
  git config --global user.name t
  git config --global user.email t@example.com
  git config --global init.defaultBranch main
}

mkrepo() { # DIR URL
  git init -q "$1"
  git -C "$1" remote add origin "$2"
}

mkworktree() { # MAIN DIR
  git -C "$1" commit -q --allow-empty -m init
  git -C "$1" worktree add -q "$2" -b "b-${2##*/}"
}

case_which_one() {
  gits
  hopper_run where o/app
  mkdir git git/plain git/.git
  mkrepo git/.hidden git@github.com:o/app.git
  git init -q git/no-origin
  hopper_run where o/app
  mkrepo far/away git@github.com:O/App.git
  mkworktree far/away "$PWD/git/zz-tree"
  mkworktree far/away "$PWD/git/aa-tree"
  hopper_run where o/app
  mkrepo git/app-train git@github.com:o/app.git
  git -C git/app-train config hopper.releaseFolder true
  hopper_run where o/app
  mkrepo 'git/z clone' git@github.com:o/app.git
  hopper_run where o/app
  mkrepo git/app-lane1 git@github.com:o/app.git
  mkrepo 'git/app b' git@github.com:o/app.git
  mkrepo git/app0 git@github.com:o/app.git
  hopper_run where o/app
  rm -rf 'git/app b'
  hopper_run where o/app
  mkrepo far/link git@github.com:o/app.git
  ln -s ../far/link git/APP
  hopper_run where o/app
  hopper_run where O/APP#12
  hopper_run where 12
  rm -rf git far
}

case_urls() {
  gits
  local url
  for url in git@github.com:o/app.git git@github.com:o/app git@github.com:o/app/ git@github.com:o/app.git/ \
    ssh://git@github.com/o/app.git https://github.com/o/app https://github.com/o/app.git/ http://github.com/O/APP \
    https://me@github.com/o/app https://me:pw@github.com/o/app.git https://@github.com/o/app https://x/y@github.com/o/app \
    https://a@github.com/b@github.com/o/app http://me@github.com/o/app ssh://github.com/o/app git@gitlab.com:o/app.git \
    https://github.com.evil.com/o/app https://github.com/o/app/x https://github.com/o/app//; do
    mkrepo git/x "$url"
    hopper_run where o/app
    rm -rf git
  done
}

case_config() {
  gits
  mkrepo src/app git@github.com:o/app.git
  mkrepo else/app git@github.com:o/app.git
  ln -s else link
  write_config 'root=~/src'
  hopper_run where o/app
  write_config 'root=~/nope' 'root=~/link' 'root=~/src'
  hopper_run where o/app
  write_config 'root=src'
  hopper_run where o/app
  write_config 'root=link/../else/'
  hopper_run where o/app
  write_config 'root=' 'checkout.o/app='
  hopper_run where o/app
  write_config 'root=~/src' 'checkout.O/App=~/link/app'
  hopper_run where o/app
  write_config 'root=~/src' 'checkout.o/app=else'
  hopper_run where o/app
  write_config 'checkout.o/app=~/gone'
  hopper_run where o/app
  write_config 'root=/a' 'root=~/b' 'root=~'
  hopper_run where o/other
  rm -rf src else link
}

# The folder of the config is where the link leads, and up from there.
case_config_after_a_link() {
  gits
  mkrepo right/app git@github.com:o/app.git
  mkrepo wrong/app git@github.com:o/app.git
  mkdir -p far/in far/hopper far/.config/hopper hopper .config/hopper
  ln -s far/in link
  printf 'root=~/right\n' | tee far/hopper/config >far/.config/hopper/config
  printf 'root=~/wrong\n' | tee hopper/config >.config/hopper/config
  local home="$HOME"
  export XDG_CONFIG_HOME="$home/link/.."
  hopper_run where o/app
  hopper_run where o/none
  hopper_run train worktree o/none
  printf 'checkout.o/app=%s\n' "$home/wrong/app" >far/hopper/config
  hopper_run where o/app
  printf 'checkout.o/app=/gone\n' >far/hopper/config
  hopper_run where o/app
  hopper_run train worktree o/app
  differs stderr 'hopper: no local checkout of o/app; clone it first.' \
    "hopper: the checkout set for o/app in $home/link/../hopper/config doesn't exist: /gone" \
    "a checkout set in the config that is gone isn't a missing clone (train audit, #95)"
  printf 'root=%s\n' "$home/right" >far/.config/hopper/config
  XDG_CONFIG_HOME="" HOME="$home/link/.." hopper_run where o/app
  rm -rf right wrong far hopper link
}

case_main_checkouts() {
  gits
  mkdir git dirs
  git init -q --separate-git-dir "$PWD/dirs/app" git/sep
  git -C git/sep remote add origin git@github.com:o/app.git
  mkworktree git/sep "$PWD/git/aaa"
  hopper_run where o/app
  # An old git repeats the options that it doesn't know.
  mkdir old
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\n[ "$3" != rev-parse ] || { printf "%%s\\n" "${@:4}"; exit; }\nexec %q "$@"\n' "$(command -v git)" >old/git
  chmod +x old/git
  PATH="$PWD/old:$PATH" hopper_run where o/app
  rm -rf git dirs old
}

case_usage() {
  gits
  local arg
  hopper_run where
  hopper_run where a b
  for arg in '' app 'o/app#' 'o/app#x' 0 '#' 123team/app a/b/c 'o/a b' -x; do hopper_run where "$arg"; done
  hopper_run where --help
  answer_exit repo-view 1
  hopper_run where 12
}

# These ask the Go program where the checkout is.
case_trains() {
  gits
  write_config owner=o project=1
  mkrepo git/app git@github.com:o/app.git
  with_project '[]'
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer HopperCars '{"data":{"repository":{"defaultBranchRef":{"name":"main"},"pullRequests":{"nodes":[]}}}}'
  answer api-rest "$(cat "$SAME_ROOT/test/fixtures/train/conductor.json")"
  mkdir bin
  # The gate says when it checked: give both versions the same time.
  printf '#!/bin/bash\n[ "$*" != +%%s ] || { echo 1799247600; exit; }\nexec "%s" "$@"\n' "$(command -v date)" >bin/date
  chmod +x bin/date
  export PATH="$PWD/bin:$PATH"
  hopper_run train enable o/app
  hopper_run train enable o/none
  hopper_run train check o/app --json
  hopper_run train worktree o/none
  answer_exit api-rest 1 'HTTP 404'
  hopper_run train check o/app --json
  hopper_run train check o/none --json
  write_config owner=o project=1 'checkout.o/app=/gone'
  hopper_run train worktree o/app
  differs stderr 'hopper: no local checkout of o/app; clone it first.' \
    "hopper: the checkout set for o/app in $HOME/.config/hopper/config doesn't exist: /gone" \
    "a checkout set in the config that is gone isn't a missing clone (train audit, #95)"
  rm -rf git
}
