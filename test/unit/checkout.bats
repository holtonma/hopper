#!/usr/bin/env bats
# checkout-state and worktree, against real git repos in a temp HOME.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  unset GIT_SSH_COMMAND # the developer's own would hide core.sshCommand in the tests
  issue_prs '[]'        # by default an issue has no open PR
}

# HopperIssuePrs answers: NODES is the closedByPullRequestsReferences list.
issue_prs() { # NODES-JSON
  answer HopperIssuePrs "$(jq -nc --argjson n "$1" \
    '{data: {repository: {issue: {closedByPullRequestsReferences: {nodes: $n}}}}}')"
}
pr_node() { # NUMBER BRANCH CREATED [STATE] [CROSS] [REPO]
  jq -nc --argjson n "$1" --arg b "$2" --arg c "$3" --arg s "${4:-OPEN}" --argjson x "${5:-false}" \
    --arg r "${6:-o/app}" '{number: $n, url: "https://github.com/\($r)/pull/\($n)", state: $s,
      isDraft: false, isCrossRepository: $x, headRefName: $b, createdAt: $c,
      repository: {nameWithOwner: $r}}'
}

# A bare origin with two commits on main, cloned to $HOME/git/app (origin/HEAD set).
mkorigin() {
  local o="$HOME/origin/app.git" w="$BATS_TEST_TMPDIR/seed"
  git init -q --bare -b main "$o"
  git init -q -b main "$w"
  git -C "$w" commit -q --allow-empty -m one
  printf 'a\n' >"$w/a.txt"
  printf 'b\n' >"$w/b.txt"
  git -C "$w" add a.txt b.txt
  git -C "$w" commit -q -m two
  git -C "$w" push -q "$o" main
  git clone -q "$o" "$HOME/git/app"
  ORIGIN="$o"
}

state() { "$HOPPER" checkout-state "${1:-$HOME/git/app}" --json; }
field() { state "${2:-}" | jq -c ".$1"; }
real() { (cd -P "$1" && pwd -P); }

@test "checkout-state: clean on the default branch is ok" {
  mkorigin
  run "$HOPPER" checkout-state "$HOME/git/app"
  assert_success
  assert_output "ok: $(real "$HOME/git/app") is clean on main"
  run state
  assert_equal "$(jq -c '[.ok, .clean, .on_default, .staged, .unstaged, .untracked, .ahead, .behind, .issue, .default_branch]' <<<"$output")" \
    '[true,true,true,0,0,0,0,0,null,"main"]'
}

@test "checkout-state: staged, unstaged, untracked, renames and MM each count" {
  mkorigin
  local d="$HOME/git/app"
  printf 'new\n' >"$d/new.txt" && git -C "$d" add new.txt                 # staged A
  git -C "$d" mv a.txt renamed.txt                                        # staged R (two -z fields)
  printf 'x\n' >>"$d/b.txt" && git -C "$d" add b.txt                      # staged M ...
  printf 'y\n' >>"$d/b.txt"                                               # ... and unstaged: MM
  printf 'u\n' >"$d/u1.txt" && mkdir "$d/dir" && printf 'u\n' >"$d/dir/f" # 2 untracked entries
  run state
  assert_equal "$(jq -c '[.staged, .unstaged, .untracked, .clean, .ok]' <<<"$output")" '[3,1,2,false,false]'
  run "$HOPPER" checkout-state "$d"
  assert_output --partial "3 staged, 1 unstaged, 2 untracked"
}

@test "checkout-state: untracked files count even when status hides them" {
  mkorigin
  git -C "$HOME/git/app" config status.showUntrackedFiles no
  printf 'u\n' >"$HOME/git/app/u.txt"
  assert_equal "$(field untracked)" 1
}

@test "checkout-state: a feature branch and a detached HEAD aren't ok" {
  mkorigin
  git -C "$HOME/git/app" switch -q -c feature-x
  run "$HOPPER" checkout-state "$HOME/git/app"
  assert_output "not ok: $(real "$HOME/git/app") is on feature-x; default main"
  assert_equal "$(field on_default)" false
  git -C "$HOME/git/app" switch -q --detach main
  run state
  assert_equal "$(jq -c '[.branch, .detached, .ok]' <<<"$output")" '[null,true,false]'
}

@test "checkout-state: default branch from origin/master, or unknown with no origin" {
  mkorigin
  local d="$HOME/git/app"
  git -C "$d" remote set-head origin -d
  git -C "$d" update-ref refs/remotes/origin/master refs/remotes/origin/main
  git -C "$d" update-ref -d refs/remotes/origin/main
  assert_equal "$(field default_branch)" '"master"'
  git -C "$d" remote remove origin
  assert_equal "$(field default_branch)" null
  run "$HOPPER" checkout-state "$d"
  assert_output --partial "default branch unknown"
}

@test "checkout-state: ahead and behind, the right way round; unpushed on main isn't ok" {
  mkorigin
  local d="$HOME/git/app" other="$BATS_TEST_TMPDIR/other"
  git clone -q "$ORIGIN" "$other"
  git -C "$other" commit -q --allow-empty -m upstream1
  git -C "$other" push -q origin main
  git -C "$d" fetch -q
  git -C "$d" commit -q --allow-empty -m local1
  git -C "$d" commit -q --allow-empty -m local2
  run state
  assert_equal "$(jq -c '[.ahead, .behind, .ok]' <<<"$output")" '[2,1,false]'
  run "$HOPPER" checkout-state "$d"
  assert_output --partial "2 ahead, 1 behind"
  git -C "$d" switch -q -c no-upstream
  assert_equal "$(state | jq -c '[.ahead, .behind]')" '[null,null]'
}

@test "checkout-state: a linked worktree says so; not a git folder is an error" {
  mkorigin
  git -C "$HOME/git/app" worktree add -q "$HOME/git/app-wt" -b wt
  assert_equal "$(field linked_worktree "$HOME/git/app-wt")" true
  assert_equal "$(field linked_worktree)" false
  mkdir -p "$HOME/plain"
  run "$HOPPER" checkout-state "$HOME/plain"
  assert_failure 1
  assert_output --partial "not a git checkout"
}

# ---- worktree --------------------------------------------------------------------------

title() { answer issue-view "$(jq -nc --arg t "$1" '{title: $t}')"; }

@test "worktree: beside the checkout, from origin's default, untracked, issue recorded" {
  mkorigin
  local d="$HOME/git/app" head name
  write_config "checkout.o/app=$d"
  title "Invite links open the app"
  # The base is busy with someone else's work: it must be left exactly as it is.
  git -C "$d" switch -q -c someone-else
  printf 'wip\n' >>"$d/a.txt"
  head="$(git -C "$d" rev-parse HEAD)"
  name="$("$HOPPER" name o/app#5)"
  run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  assert_output "$(dirname "$(real "$d")")/$name"
  [[ "$stderr" == *"new worktree"*"from origin/main"* ]]
  assert_equal "$(git -C "$output" rev-parse HEAD)" "$(git -C "$d" rev-parse origin/main)"
  assert_equal "$(git -C "$output" symbolic-ref --short HEAD)" "$name"
  run git -C "$output" rev-parse --abbrev-ref '@{u}'
  assert_failure
  assert_equal "$(field issue "$HOME/git/$name")" '"o/app#5"'
  run "$HOPPER" checkout-state "$HOME/git/$name"
  assert_output --partial "(made for o/app#5)"
  # The base: same branch, same HEAD, same uncommitted change.
  assert_equal "$(git -C "$d" symbolic-ref --short HEAD)" someone-else
  assert_equal "$(git -C "$d" rev-parse HEAD)" "$head"
  assert_equal "$(git -C "$d" status --porcelain)" " M a.txt"
}

@test "worktree: an existing path or branch stops it; nothing is created" {
  mkorigin
  local name
  title "Invite links open the app"
  name="$("$HOPPER" name o/app#5)"
  mkdir -p "$HOME/git/$name"
  run "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  assert_failure 1
  assert_output --partial "already exists"
  rmdir "$HOME/git/$name"
  git -C "$HOME/git/app" branch "$name"
  run "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  assert_failure 1
  assert_output --partial "branch $name already exists"
  [ ! -e "$HOME/git/$name" ]
}

@test "worktree: a failed fetch warns and starts from the local origin/main" {
  mkorigin
  title "Invite links open the app"
  git -C "$HOME/git/app" remote set-url origin "$HOME/nowhere.git"
  run --separate-stderr "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  assert_success
  [[ "$stderr" == *"couldn't fetch origin/main"* ]]
  [ -d "$output" ]
}

@test "worktree: no default branch is an error with a hint" {
  mkorigin
  title "Invite links open the app"
  git -C "$HOME/git/app" remote remove origin
  run "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  assert_failure 1
  assert_output --partial "set-head origin --auto"
}

@test "worktree: finds the checkout by its GitHub origin; the fetch fails fast offline" {
  mkorigin
  title "Invite links open the app"
  git -C "$HOME/git/app" remote set-url origin git@github.com:o/app.git
  # A stand-in ssh that fails at once: no network in tests.
  GIT_SSH_COMMAND=false run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  [[ "$stderr" == *"couldn't fetch"* ]]
  [ -d "$output" ]
}

@test "worktree: keeps the user's own ssh command" {
  mkorigin
  title "Invite links open the app"
  git -C "$HOME/git/app" remote set-url origin git@github.com:o/app.git
  local spy="$BATS_TEST_TMPDIR/ssh-spy"
  printf '#!/bin/sh\necho "$@" >>"%s.log"\nexit 255\n' "$spy" >"$spy"
  chmod +x "$spy"
  git -C "$HOME/git/app" config core.sshCommand "$spy"
  run "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  assert_success
  # git ran the user's command, not hopper's BatchMode one.
  [ -s "$spy.log" ]
  run grep -c BatchMode "$spy.log"
  assert_output 0
}

@test "worktree: no checkout found exits 3; nothing is created" {
  title "Invite links open the app"
  run "$HOPPER" worktree o/app#5
  assert_failure 3
  assert_output --partial "no local checkout of o/app"
  [ -z "$(ls "$HOME/git" 2>/dev/null)" ]
}

@test "checkout-state: a status git can't read is an error, never clean" {
  mkorigin
  printf 'garbage' >"$HOME/git/app/.git/index"
  run "$HOPPER" checkout-state "$HOME/git/app"
  assert_failure 1
  assert_output --partial "can't read the git status"
}

@test "worktree: a checkout override that points inside a repo uses the repo's top" {
  mkorigin
  title "Invite links open the app"
  mkdir -p "$HOME/git/app/web"
  write_config "checkout.o/app=$HOME/git/app/web"
  run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  assert_equal "$(dirname "$output")" "$(real "$HOME/git")"
}

@test "worktree: git's reason is shown when it can't add the worktree" {
  mkorigin
  title "Invite links open the app"
  chmod 555 "$HOME/git" # the new folder can't be made beside the checkout
  run "$HOPPER" worktree o/app#5 --dir "$HOME/git/app"
  chmod 755 "$HOME/git"
  assert_failure 1
  assert_output --regexp "couldn't create the worktree .*: .+"
}

# ---- worktree on a pull request ----------------------------------------------------------

# origin gets a PR branch with one commit on top of main; gh says #7 is a PR on it.
mkpr() { # [CROSS]
  local w="$BATS_TEST_TMPDIR/seed"
  git -C "$w" switch -q -c dependabot/bundler/rails
  printf 'c\n' >"$w/c.txt"
  git -C "$w" add c.txt
  git -C "$w" commit -q -m bump
  git -C "$w" push -q "$ORIGIN" dependabot/bundler/rails
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","id":"PR_7"}}}}'
  answer pr-view "$(jq -nc --argjson x "${1:-false}" '{headRefName: "dependabot/bundler/rails", isCrossRepository: $x}')"
  title "Bump rails"
  write_config "checkout.o/app=$HOME/git/app"
}

@test "worktree on a PR: on the PR's own branch, tracking origin, PR recorded" {
  mkorigin
  mkpr
  run --separate-stderr "$HOPPER" worktree o/app#7
  assert_success
  [[ "$stderr" == *"on dependabot/bundler/rails, the branch of o/app#7"* ]]
  assert_equal "$(git -C "$output" symbolic-ref --short HEAD)" dependabot/bundler/rails
  assert_equal "$(git -C "$output" rev-parse HEAD)" "$(git -C "$ORIGIN" rev-parse dependabot/bundler/rails)"
  assert_equal "$(git -C "$output" rev-parse --abbrev-ref '@{u}')" origin/dependabot/bundler/rails
  assert_equal "$(field issue "$output")" '"o/app#7"'
  assert_equal "$(field ok "$output")" false # not the default branch; the issue match is what counts
}

@test "worktree on a PR from a fork is refused; nothing is created" {
  mkorigin
  mkpr true
  run "$HOPPER" worktree o/app#7
  assert_failure 1
  assert_output --partial "from a fork"
  assert_equal "$(git -C "$HOME/git/app" worktree list | wc -l | tr -d ' ')" 1
}

@test "worktree on a PR reuses a local branch that is behind, and refuses one that is ahead" {
  mkorigin
  mkpr
  local d="$HOME/git/app" p
  git -C "$d" fetch -q origin
  git -C "$d" branch -q dependabot/bundler/rails origin/main # behind origin's PR branch
  run --separate-stderr "$HOPPER" worktree o/app#7
  assert_success
  p="$output"
  assert_equal "$(git -C "$p" rev-parse HEAD)" "$(git -C "$ORIGIN" rev-parse dependabot/bundler/rails)"
  # Now give the local branch a commit origin doesn't have.
  git -C "$d" worktree remove --force "$p"
  git -C "$d" switch -q dependabot/bundler/rails
  printf 'mine\n' >"$d/mine.txt"
  git -C "$d" add mine.txt
  git -C "$d" commit -q -m mine
  git -C "$d" switch -q main
  run "$HOPPER" worktree o/app#7
  assert_failure 1
  assert_output --partial "has commits that aren't on origin"
}

@test "worktree on a PR whose branch is checked out elsewhere is refused" {
  mkorigin
  mkpr
  local d="$HOME/git/app"
  git -C "$d" fetch -q origin
  git -C "$d" switch -q -c dependabot/bundler/rails origin/dependabot/bundler/rails
  run "$HOPPER" worktree o/app#7
  assert_failure 1
  assert_output --partial "already checked out"
}

# An issue whose lane already opened a PR: the PR branch, pushed to origin.
mkissuepr() { # BRANCH
  local w="$BATS_TEST_TMPDIR/seed"
  git -C "$w" switch -q -c "$1" main
  printf '%s\n' "$1" >"$w/$1.txt"
  git -C "$w" add "$1.txt"
  git -C "$w" commit -q -m "$1"
  git -C "$w" push -q "$ORIGIN" "$1"
  git -C "$w" switch -q main
  title "Invite links open the app"
  write_config "checkout.o/app=$HOME/git/app"
}

@test "worktree on an issue with an open PR: on the PR's branch, tracking origin, issue recorded" {
  mkorigin
  mkissuepr app-invitelinks
  issue_prs "[$(pr_node 9 app-invitelinks 2026-12-01T00:00:00Z)]"
  run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  [[ "$stderr" == *"on app-invitelinks, the branch of o/app#9"* ]]
  assert_equal "$(git -C "$output" symbolic-ref --short HEAD)" app-invitelinks
  assert_equal "$(git -C "$output" rev-parse HEAD)" "$(git -C "$ORIGIN" rev-parse app-invitelinks)"
  assert_equal "$(git -C "$output" rev-parse --abbrev-ref '@{u}')" origin/app-invitelinks
  assert_equal "$(field issue "$output")" '"o/app#5"'
  # One lookup by issue, no second call for the PR's branch.
  [ "$(count_op HopperIssuePrs)" = 1 ]
  run grep -qx 'arg=pr' "$MOCK_GH_LOG"
  assert_failure
}

@test "worktree on an issue with two open PRs takes the newest and says so" {
  mkorigin
  mkissuepr older
  mkissuepr newer
  issue_prs "[$(pr_node 8 older 2026-12-01T00:00:00Z), $(pr_node 9 newer 2026-12-02T00:00:00Z)]"
  run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  [[ "$stderr" == *"has 2 open PRs; using the newest, o/app#9"* ]]
  assert_equal "$(git -C "$output" symbolic-ref --short HEAD)" newer
}

@test "worktree on an issue: closed, fork and other-repo PRs are ignored; a new branch as before" {
  mkorigin
  local name
  write_config "checkout.o/app=$HOME/git/app"
  title "Invite links open the app"
  issue_prs "[$(pr_node 8 a 2026-12-01T00:00:00Z CLOSED), $(pr_node 9 b 2026-12-02T00:00:00Z OPEN true),
    $(pr_node 10 c 2026-12-03T00:00:00Z OPEN false o/other)]"
  name="$("$HOPPER" name o/app#5)"
  run --separate-stderr "$HOPPER" worktree o/app#5
  assert_success
  [[ "$stderr" == *"from origin/main"* ]]
  assert_equal "$(git -C "$output" symbolic-ref --short HEAD)" "$name"
}

@test "worktree on an issue: a PR lookup GitHub can't answer is an error; nothing is created" {
  mkorigin
  write_config "checkout.o/app=$HOME/git/app"
  title "Invite links open the app"
  answer HopperIssuePrs '{"data":{}}'
  run "$HOPPER" worktree o/app#5
  assert_failure 1
  assert_output --partial "can't tell whether o/app#5 has an open PR"
  assert_equal "$(git -C "$HOME/git/app" worktree list | wc -l | tr -d ' ')" 1
  answer_exit HopperIssuePrs 1 "HTTP 502"
  run "$HOPPER" worktree o/app#5
  assert_failure 1
  assert_output --partial "HTTP 502"
  assert_output --partial "can't tell whether o/app#5 has an open PR"
  assert_equal "$(git -C "$HOME/git/app" worktree list | wc -l | tr -d ' ')" 1
}
