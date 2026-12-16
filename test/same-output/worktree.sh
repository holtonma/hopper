# shellcheck shell=bash
# hopper worktree, for scripts/same-output. worktree prune is in worktree-prune.sh.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=worktree
# shellcheck source=gits.bash
. "${BASH_SOURCE[0]%/*}/gits.bash"

# GitHub's answers: an issue or a pull request with a title, and the issue's pull requests.
an_issue() { # TITLE [PRS-JQ]
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"C"}}}}'
  answer issue-view "$(jq -nc --arg t "$1" '{title: $t}')"
  answer HopperIssuePrs "$(jq -nc 'def p($n; $branch; $at): {number: $n, url: "u/\($n)", state: "OPEN", isDraft: false, isCrossRepository: false,
      headRefName: $branch, createdAt: $at, repository: {nameWithOwner: "o/app"}};
    {data: {repository: {issue: {closedByPullRequestsReferences: {nodes: '"${2:-[]}"'}}}}}')"
}
a_pull() { # TITLE BRANCH FORK
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"C"}}}}'
  answer issue-view "$(jq -nc --arg t "$1" '{title: $t}')"
  answer pr-view "$(jq -nc --arg b "$2" --argjson f "$3" '{title: "x", headRefName: $b, isCrossRepository: $f}')"
}

# Keep what git says about git/app and its worktrees.
note() {
  {
    git -C git/app worktree list --porcelain
    git -C git/app for-each-ref --format='%(refname) %(objectname) %(upstream)'
    git -C git/app config --local --list
    git -C git/app status --porcelain
  } >>git.log 2>&1
}

case_new_branches() {
  gits
  mkapp
  pushed main later
  an_issue 'Garden lanterns flicker at night'
  printf 'mine\n' >git/app/a
  hopper_run worktree o/app#12
  note
  hopper_run worktree o/app#12
  an_issue 'Other words entirely'
  hopper_run worktree 'https://github.com/o/app/issues/13' --dir git/app/.
  note
  an_issue ''
  mkdir git/app/sub
  hopper_run worktree --dir git/app/sub O/App#14
  git -C git/app branch app-15
  hopper_run worktree o/app#15
  git -C git/app remote set-url origin "$HOME/gone"
  hopper_run worktree o/app#16
  git -C git/app update-ref -d refs/remotes/origin/main
  hopper_run worktree o/app#17
  git -C git/app remote set-head origin --delete
  hopper_run worktree o/app#18
  note
  rm -rf git seed origin
}

case_branches_of_pull_requests() {
  gits
  mkapp
  pushed fix/a one
  pushed old two
  an_issue 'Garden lanterns flicker' '[p(4; "old"; "2026-01-01"), p(5; "fix/a"; "2026-01-02")]'
  hopper_run worktree o/app#12
  note
  a_pull 'Other words entirely' fix/a false
  hopper_run worktree o/app#5
  git -C git/app worktree remove "$HOME/git/app-gardenlanternsflicker"
  pushed fix/a three
  hopper_run worktree o/app#5
  note
  save git/app-wordsentirely mine
  git -C git/app worktree remove "$HOME/git/app-wordsentirely"
  hopper_run worktree o/app#5
  note
  a_pull 'Other words entirely' gone false
  hopper_run worktree o/app#6
  a_pull 'Other words entirely' old true
  hopper_run worktree o/app#7
  a_pull 'Other words entirely' 'a..b' false
  hopper_run worktree o/app#8
  an_issue 'Garden lanterns flicker' '[p(5; "-x"; "2026-01-02")]'
  hopper_run worktree o/app#12
  an_issue 'Garden lanterns flicker' '[p(5; null; "2026-01-02")]'
  hopper_run worktree o/app#12
  note
  rm -rf git seed origin
}

case_failures() {
  gits
  mkapp
  an_issue 'Garden lanterns flicker'
  hopper_run worktree
  hopper_run worktree o/app#1 o/app#2
  hopper_run worktree o/app#1 --dir
  hopper_run worktree o/app#1 --nope
  hopper_run worktree nonsense
  hopper_run worktree o/app#0
  hopper_run worktree o/app#1 --dir nope
  hopper_run worktree o/app#1 --dir "$HOME"
  hopper_run worktree o/none#1
  hopper_run worktree --help
  answer HopperIssuePrs '{"data":{}}'
  hopper_run worktree o/app#1
  answer_exit HopperIssuePrs 1 'gh: no'
  hopper_run worktree o/app#1
  a_pull x x false
  answer_exit pr-view 1 'gh: no'
  hopper_run worktree o/app#1
  answer_exit issue-view 1 'gh: no'
  hopper_run worktree o/app#1
  answer_exit HopperItemId 1 'gh: no'
  hopper_run worktree o/app#1
  note
  rm -rf git seed origin
}
