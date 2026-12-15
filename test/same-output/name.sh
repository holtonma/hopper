# shellcheck shell=bash
# hopper name, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=name

title() { answer issue-view "$(jq -nc --arg t "$1" '{title: $t}')"; }

case_titles() {
  use_mock_gh
  local t
  # shellcheck disable=SC2016 # backquotes as text
  for t in 'Automate search indexing: sitemap freshness, Search Console resubmits' '/sw.js gets a 404 every minute' \
    'staging->main push (ops)' 'Add the fix' '' 'Café Ünïcode menu' $'tab\there\vvertical\nline' 'a1b 22 333 4x4' \
    'Internationalization everywhere now' $'no break em space zero​width line sep next\u0085line' \
    $'control\u0001inside file\u001csep' 'under_score back\slash q?uestion ~tilde~ `tick` {brace}' 'ABC Kelvin ſharp' \
    'one1 two2 three3 four4' 'app application APP' '漢字 kanji' 'x y z' 'the THE The' $'trailing words\n\n'; do
    title "$t"
    hopper_run name o/app#12
    hopper_run name 7
  done
}

case_repos() {
  use_mock_gh
  local repo
  title 'Golfers leaderboard internationalization of hopper name'
  for repo in A_Very.Long_Repository-Name-That-Goes-On abcdefghijklmnopqrstuvwx-yz abcdefghijklmnopqrstuvwxyz \
    abcdefghijklmnopqrstuvw-xyz abc-efghijklmnopqrstuvwxyz ___ -- .x. hopper leaderboard-golfers a--b..c Hopper; do
    hopper_run name "o/$repo#9"
  done
}

case_errors() {
  use_mock_gh
  hopper_run name
  hopper_run name 1 2
  hopper_run name o/app
  hopper_run name o/app#x
  hopper_run name --help
  answer_exit issue-view 1 'not found'
  hopper_run name o/app#9
  answer_exit repo-view 1
  hopper_run name 9
}

# worktree asks the Go program for the name and the checkout.
case_worktree() {
  use_mock_gh
  local day='2026-01-01T00:00:00Z'
  export GIT_AUTHOR_DATE="$day" GIT_COMMITTER_DATE="$day" GIT_CONFIG_GLOBAL="$HOME/gitconfig"
  git config --global user.name t
  git config --global user.email t@example.com
  git config --global init.defaultBranch main
  git init -q up
  git -C up commit -q --allow-empty -m init
  mkdir git
  git clone -q up git/app
  git -C git/app remote set-url origin git@github.com:o/app.git
  git -C git/app config "url.$HOME/up.insteadOf" git@github.com:o/app.git
  title 'Sitemap freshness'
  hopper_run worktree 3
  git -C git/app config --unset "url.$HOME/up.insteadOf"
  hopper_run worktree 3
  ls git >left
  hopper_run worktree o/none#3
  answer_exit issue-view 1 'not found'
  hopper_run worktree 4
  rm -rf up git
}
