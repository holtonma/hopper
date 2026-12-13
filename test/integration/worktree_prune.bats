#!/usr/bin/env bats
# hopper worktree prune, against real worktrees of a clone of a bare origin in a temp HOME.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  use_mock_gh
  HOME="$(cd -P "$HOME" && pwd -P)" # macOS's temp folder is behind a link
  export HOME XDG_CONFIG_HOME="$HOME/.config" XDG_STATE_HOME="$HOME/.local/state"
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  export GIT_CONFIG_GLOBAL=/dev/null
  unset GIT_SSH_COMMAND HOPPER_NOW
  stubs
  clone app
  APP="$HOME/git/app"
  ORIGIN="$HOME/origin/app.git"
  write_config owner=o project=1
  with_project '[]'
  prs '[]'
  cd "$APP" || return 1
}

# A git that logs its arguments, and an lsof that shows our own folder and those in $HOME/cwds.
stubs() {
  local bin="$HOME/bin"
  mkdir -p "$bin"
  REAL_GIT="$(command -v git)"
  export REAL_GIT GIT_LOG="$HOME/git.log"
  cat >"$bin/git" <<'SH'
#!/bin/bash
printf '%s ' "$@" >>"$GIT_LOG"
printf '\n' >>"$GIT_LOG"
exec "$REAL_GIT" "$@"
SH
  cat >"$bin/lsof" <<'SH'
#!/bin/bash
printf 'p1\nfcwd\nn/proc/1/cwd (readlink: Permission denied)\np2\nfcwd\nn%s\n' "$(pwd -P)"
[ ! -f "$HOME/cwds" ] || sed 's/^/n/' "$HOME/cwds"
exit 1
SH
  chmod +x "$bin/git" "$bin/lsof"
  export PATH="$bin:$PATH"
}

# A bare origin o/NAME with one commit, cloned to ~/git/NAME.
clone() { # NAME
  local o="$HOME/origin/$1.git" seed="$HOME/seed-$1" c="$HOME/git/$1"
  git init -q --bare -b main "$o"
  git init -q -b main "$seed"
  printf 'a\n' >"$seed/a.txt"
  printf '.env\ntmp/\nnode_modules/\n' >"$seed/.gitignore"
  git -C "$seed" add -A
  git -C "$seed" commit -q -m one
  git -C "$seed" push -q "$o" main
  git clone -q "$o" "$c"
  git -C "$c" remote set-url origin "git@github.com:o/$1.git"
  git -C "$c" config "url.$o.insteadOf" "git@github.com:o/$1.git"
}

# A worktree ~/git/app-NAME on a new branch NAME from origin/main, untouched for years.
wt() { # NAME
  git -C "$APP" worktree add -q --no-track -b "$1" "$APP-$1" origin/main
  old "$APP-$1"
}
old() { find "$1" -name .git -prune -o -exec touch -h -t 202001010000 {} +; } # DIR
commit() {                                                                    # DIR FILE
  printf '%s\n' "$2" >"$1/$2"
  git -C "$1" add "$2"
  # No automatic maintenance: it can clear entries whose folder is gone (newer gits do it early).
  git -C "$1" -c maintenance.auto=false -c gc.auto=0 commit -q -m "$2"
  old "$1"
}
head_of() { git -C "$1" rev-parse HEAD; }
prs() { # NODES-JSON, the same for every branch
  answer HopperBranchPrs "$(jq -nc --argjson n "$1" \
    '{data: {repository: {pullRequests: {totalCount: ($n | length), nodes: $n}}}}')"
}
pr() { # NUMBER STATE HEAD
  jq -nc --argjson n "$1" --arg s "$2" --arg h "$3" '[{number: $n, state: $s, headRefOid: $h, isCrossRepository: false}]'
}

prune() { run --separate-stderr "$HOPPER" worktree prune "$@"; }
item() { # PATH JQ: from a new list
  "$HOPPER" worktree prune --json 2>/dev/null | jq -c --arg p "$1" ".[] | select(.path == \$p) | $2"
}
# NAME's worktree is listed as kept for a reason with TEXT, and --yes leaves it there.
kept() { # NAME TEXT
  local reasons
  reasons="$(item "$APP-$1" 'select(.removable | not) | .reasons | join("; ")')"
  [[ "$reasons" == *"$2"* ]] || {
    printf 'reasons of %s: %s\n' "$1" "$reasons" >&2
    return 1
  }
  "$HOPPER" worktree prune --yes >/dev/null 2>&1 || true
  [ -d "$APP-$1" ] && git -C "$APP" worktree list --porcelain | grep -qxF "worktree $APP-$1" && no_force
}
no_force() { ! grep -E '(^| )(--force|-f|-D) ' "$GIT_LOG"; }
has_branch() { git -C "$APP" rev-parse -q --verify "refs/heads/$1" >/dev/null; }
age_entry() { touch -t 202001010000 "$APP/.git/worktrees/$1/index"; } # ID

@test "a merged, clean, idle worktree: listed and left alone, then removed with --yes" {
  # Merged on origin after the clone's own main, which stays behind.
  wt "done"
  commit "$APP-done" new.txt
  git -C "$APP-done" push -q "$ORIGIN" done:main
  local before after
  before="$(
    git worktree list
    git branch
  )"
  prune
  assert_success
  assert_output --partial "removable  $APP-done  (done)  merged into main, "
  assert_output --partial "Nothing was removed; add --yes"
  after="$(
    git worktree list
    git branch
  )"
  assert_equal "$after" "$before"
  prune --yes
  assert_success
  assert_output --partial "removed    $APP-done  (done)  merged into main"
  assert_output --partial "branch deleted"
  [ ! -e "$APP-done" ]
  run ! has_branch "done"
  no_force
  prune
  assert_failure 3
}

@test "kept: changed, untracked and hidden changes" {
  wt mod && printf 'x\n' >>"$APP-mod/a.txt"
  wt new && printf 'x\n' >"$APP-new/u.txt"
  git -C "$APP" config status.showUntrackedFiles no
  wt hid && git -C "$APP-hid" update-index --assume-unchanged a.txt && printf 'x\n' >>"$APP-hid/a.txt"
  wt skip && git -C "$APP-skip" update-index --skip-worktree a.txt
  wt pick && git -C "$APP-pick" rev-parse HEAD >"$(git -C "$APP-pick" rev-parse --absolute-git-dir)/CHERRY_PICK_HEAD"
  kept mod "uncommitted changes"
  kept new "untracked files"
  kept hid "assume-unchanged"
  kept skip "skip-worktree"
  kept pick "in progress"
}

@test "kept: not merged, an open PR, commits in no PR, GitHub failing" {
  wt work && commit "$APP-work" w.txt
  kept work "has no PR"
  prs "$(pr 7 OPEN "$(head_of "$APP-work")")"
  kept work "PR #7 is open"
  # A PR of a fork's branch with the same name isn't this branch's.
  prs "$(pr 7 MERGED "$(head_of "$APP-work")" | jq -c '.[0].isCrossRepository = true')"
  kept work "has no PR"
  answer_exit HopperBranchPrs 1
  kept work "GitHub can't say"
}

@test "kept: in main already, but with an open PR to another base, or GitHub failing; detached needs no PR" {
  wt base
  prs "$(pr 7 OPEN "$(head_of "$APP-base")")"
  kept base "PR #7 is open"
  answer_exit HopperBranchPrs 1
  kept base "GitHub can't say"
  git worktree add -q --detach "$APP-det" origin/main && old "$APP-det"
  assert_equal "$(item "$APP-det" '[.removable, .why]')" '[true,"merged into main"]'
}

@test "kept: an open PR of the branch itself, when it tracks the one it started from (#31)" {
  git -C "$APP" push -q origin main:release-1.x
  git -C "$APP" fetch -q origin release-1.x:refs/remotes/origin/release-1.x
  git -C "$APP" worktree add -q --track -b fix "$APP-fix" origin/release-1.x && old "$APP-fix"
  assert_equal "$(git -C "$APP" config branch.fix.merge)" refs/heads/release-1.x
  # $HOME/open names the branch with an open PR, $HOME/fail the one GitHub doesn't answer about.
  cat >"$MOCK_GH_DIR/HopperBranchPrs.sh" <<'SH'
nodes='[]'
for a in "$@"; do
  [ "$a" != "branch=$(cat "$HOME/fail" 2>/dev/null)" ] || exit 1
  [ "$a" != "branch=$(cat "$HOME/open" 2>/dev/null)" ] ||
    nodes='[{"number": 7, "state": "OPEN", "headRefOid": "x", "isCrossRepository": false}]'
done
jq -nc --argjson n "$nodes" '{data: {repository: {pullRequests: {totalCount: ($n | length), nodes: $n}}}}'
SH
  assert_equal "$(item "$APP-fix" .removable)" true
  printf 'fix' >"$HOME/open"
  kept fix "PR #7 is open"
  printf 'release-1.x' >"$HOME/open"
  kept fix "PR #7 is open"
  rm "$HOME/open"
  printf 'fix' >"$HOME/fail"
  kept fix "GitHub can't say whether fix has"
  printf 'release-1.x' >"$HOME/fail"
  kept fix "GitHub can't say whether release-1.x has"
}

@test "kept: in the local copy of main, but origin can't be fetched; a merged PR still counts (#31)" {
  wt base
  git worktree add -q --detach "$APP-det" origin/main && old "$APP-det"
  mv "$ORIGIN" "$ORIGIN.away"
  kept base "couldn't fetch origin/main, and base has no PR"
  kept det "couldn't fetch origin/main"
  prs "$(pr 9 MERGED "$(head_of "$APP-base")")"
  assert_equal "$(item "$APP-base" '[.removable, .why]')" '[true,"PR #9 merged"]'
}

@test "kept: origin's main moved away from its commit while GitHub was asked" {
  wt race && commit "$APP-race" r.txt
  git -C "$APP-race" push -q "$ORIGIN" race:main
  # A force-push that another fetch brings in.
  cat >"$MOCK_GH_DIR/HopperBranchPrs.sh" <<'SH'
git -C "$HOME/git/app" update-ref refs/remotes/origin/main refs/heads/main
printf '{"data": {"repository": {"pullRequests": {"totalCount": 0, "nodes": []}}}}\n'
SH
  prune --yes
  assert_failure 3
  assert_output --partial "not merged: not in origin/main, and race has no PR"
  [ -f "$APP-race/r.txt" ]
}

@test "kept: more PRs than GitHub listed" {
  wt work && commit "$APP-work" w.txt
  answer HopperBranchPrs "$(jq -nc --argjson n "$(pr 7 MERGED "$(head_of "$APP-work")")" \
    '{data: {repository: {pullRequests: {totalCount: 60, nodes: $n}}}}')"
  kept work "GitHub can't say"
}

@test "kept: commits after the merge, local or pushed" {
  wt late && commit "$APP-late" one.txt
  prs "$(pr 8 MERGED "$(head_of "$APP-late")")"
  commit "$APP-late" two.txt
  kept late "commits that are in no merged or closed PR"
  git -C "$APP-late" push -q origin late
  git -C "$APP" fetch -q origin +late:refs/remotes/origin/late
  kept late "commits that are in no merged or closed PR"
}

@test "squash-merged: removed, but git branch -d refuses, so the branch stays and it says so" {
  wt squash && commit "$APP-squash" s.txt
  prs "$(pr 9 MERGED "$(head_of "$APP-squash")")"
  prune --yes
  assert_success
  assert_output --partial "PR #9 merged"
  assert_output --partial "the branch squash stays"
  [ ! -e "$APP-squash" ]
  has_branch squash
  no_force
}

@test "a worktree behind its PR's last commit, and a PR closed without a merge" {
  wt behind && commit "$APP-behind" one.txt
  commit "$APP-behind" two.txt
  local last
  last="$(head_of "$APP-behind")"
  git -C "$APP-behind" reset -q --hard HEAD~1 && old "$APP-behind"
  prs "$(pr 9 CLOSED "$last")"
  assert_equal "$(item "$APP-behind" '[.removable, .why]')" '[true,"PR #9 closed, not merged"]'
}

@test "an upstream that is gone doesn't keep a merged branch" {
  wt gone && commit "$APP-gone" g.txt
  git -C "$APP-gone" push -q "$ORIGIN" gone:main
  git -C "$APP" config branch.gone.remote origin
  git -C "$APP" config branch.gone.merge refs/heads/gone
  prune --yes
  assert_success
  run ! has_branch gone
}

@test "kept: changed recently; --older-than decides" {
  wt fresh && touch "$APP-fresh/a.txt"
  kept fresh "changed within --older-than"
  touch -t "$(date -d '3 days ago' +%Y%m%d%H%M 2>/dev/null || date -v-3d +%Y%m%d%H%M)" "$APP-fresh/a.txt"
  prune --older-than 4d
  assert_output --partial "kept       $APP-fresh"
  prune --older-than 2d
  assert_output --partial "removable  $APP-fresh"
}

@test "kept: an ignored file changed recently, unless it can be put back" {
  wt env && printf 'k\n' >"$APP-env/.env"
  wt deep && mkdir "$APP-deep/tmp" && printf 'n\n' >"$APP-deep/tmp/old" && old "$APP-deep"
  printf 'n\n' >"$APP-deep/tmp/new"
  wt pack && mkdir -p "$APP-pack/node_modules/a" "$APP-pack/tmp/vendor/bundle"
  printf 'n\n' >"$APP-pack/node_modules/a/x"
  printf 'n\n' >"$APP-pack/tmp/vendor/bundle/x"
  assert_equal "$(item "$APP-pack" .removable)" true
  kept env "an ignored file changed within --older-than: .env"
  kept deep "an ignored file changed within --older-than: tmp/new"
}

# Runs the script on stdin at the second lsof, which is in the last look before a removal.
at_last_look() {
  { printf '#!/bin/bash\n' && cat; } >"$HOME/bin/late"
  mv "$HOME/bin/lsof" "$HOME/bin/lsof.first"
  cat >"$HOME/bin/lsof" <<'SH'
#!/bin/bash
[ ! -f "$HOME/looked" ] || "$HOME/bin/late"
: >"$HOME/looked"
exec "$HOME/bin/lsof.first" "$@"
SH
  chmod +x "$HOME/bin/lsof" "$HOME/bin/late"
}

@test "an ignored file written during the last look keeps it" {
  wt race
  at_last_look <<'SH'
printf 'k\n' >"$HOME/git/app-race/.env"
SH
  prune --yes
  assert_failure 3
  assert_output --partial "it changed during the last look at it"
  [ -f "$APP-race/.env" ]
}

@test "--from: old files that arrive in an approved folder during the last look keep it" {
  local n list="$HOME/list.json"
  for n in add swap dir; do
    wt "$n" && mkdir -p "$APP-$n/tmp/sub" "$HOME/new-$n/sub"
    printf 'one\n' | tee "$APP-$n/tmp/x" >"$APP-$n/tmp/sub/y"
    printf 'two\n' | tee "$HOME/new-$n/x" >"$HOME/new-$n/sub/y"
    old "$APP-$n" && old "$HOME/new-$n"
  done
  prune --json
  printf '%s\n' "$output" >"$list"
  assert_equal "$(jq -c 'map(select(.removable)) | length' "$list")" 3
  # Each worktree's last look does this again, so all are changed by their own.
  at_last_look <<'SH'
cd "$HOME" || exit
n="$(cat looks 2>/dev/null | wc -l)"
printf 'x\n' >>looks
case $((n)) in
  0) mv new-add/x git/app-add/tmp/new ;;
  1) cat new-dir/x >git/app-dir/tmp/x && touch -t 202001010000 git/app-dir/tmp/x ;;
  2) mv git/app-swap/tmp/sub gone && mv new-swap/sub git/app-swap/tmp/sub ;;
esac
SH
  prune --yes --from "$list"
  assert_failure 3
  assert_equal "$(grep -c "it changed during the last look at it" <<<"$output")" 3
  assert_equal "$(cat "$APP-add/tmp/new" "$APP-dir/tmp/x" "$APP-swap/tmp/sub/y")" $'two\ntwo\ntwo'
}

@test "an ignored file rewritten while the last fingerprint is made keeps it" {
  wt race && printf 'k\n' >"$APP-race/.env" && old "$APP-race"
  mv "$HOME/bin/git" "$HOME/bin/git.first"
  # The second time contents are read is the one just before the removal.
  cat >"$HOME/bin/git" <<'SH'
#!/bin/bash
"$HOME/bin/git.first" "$@" || exit
case " $* " in *' --no-filters '*) ;; *) exit 0 ;; esac
[ ! -f "$HOME/read" ] || printf 'new\n' >"$HOME/git/app-race/.env"
: >"$HOME/read"
SH
  chmod +x "$HOME/bin/git"
  prune --yes
  assert_failure 3
  assert_output --partial "it changed during the last look at it"
  assert_equal "$(cat "$APP-race/.env")" new
}

@test "ignored files that are hard links to each other are all listed" {
  wt hard && mkdir "$APP-hard/tmp"
  printf 'k\n' >"$APP-hard/.env"
  ln "$APP-hard/.env" "$APP-hard/node_modules"
  printf 'node_modules\n' >"$HOME/excludes" # a file with that name isn't left out
  git config core.excludesFile "$HOME/excludes"
  printf 'n\n' >"$APP-hard/tmp/x" && old "$APP-hard"
  assert_equal "$(item "$APP-hard" '[.removable, (.ignored | map(.path) | sort)]')" '[true,[".env","node_modules","tmp/"]]'
}

@test "kept: a process or a registered pane is in it, or nobody can tell" {
  wt used
  mkdir -p "$APP-used/tmp" && printf '%s\n' "$APP-used/tmp" >"$HOME/cwds"
  kept used "in use"
  printf '%s\n' "$APP-used-too" >"$HOME/cwds" # only starts with the same letters
  assert_equal "$(item "$APP-used" .removable)" true
  mkdir -p "$XDG_STATE_HOME/hopper/wake"
  jq -n --arg d "$APP-used" '{block: "b", dir: $d}' >"$XDG_STATE_HOME/hopper/wake/b.json"
  kept used "in use"
  printf 'x' >"$XDG_STATE_HOME/hopper/wake/b.json"
  kept used "is unreadable"
  rm "$XDG_STATE_HOME/hopper/wake/b.json"
  printf '#!/bin/bash\nprintf "n/elsewhere\\n"\n' >"$HOME/bin/lsof"
  kept used "lsof doesn't show this process's own folder"
}

@test "kept: no lsof on PATH" {
  wt used
  local tools="$HOME/tools" t p
  mkdir "$tools"
  for t in bash jq date touch mktemp rm cat sed grep find xargs du sort cksum tr head tail ls sh dirname basename readlink paste wc mkdir mv id uname env; do
    p="$(command -v "$t")" && ln -s "$p" "$tools/$t"
  done
  ln -s "$HOME/bin/git" "$tools/git"
  ln -s "$REPO_ROOT/test/fixtures/bin/gh" "$tools/gh"
  PATH="$tools" run "$HOPPER" worktree prune --yes
  assert_output --partial "lsof isn't on PATH"
  [ -d "$APP-used" ]
}

@test "kept: locked, the release folder, a lane; not a name that only looks like a lane" {
  wt lock && git worktree lock "$APP-lock"
  wt train
  wt lane1
  wt lanes
  kept lock "locked"
  kept train "release folder"
  kept lane1 "a lane's folder"
  [ ! -e "$APP-lanes" ]
}

@test "kept: its issue is In progress or In review, or the board can't be read" {
  wt a && git config branch.a.hopperIssue o/app#1
  wt b && git config branch.b.hopperIssue o/app#2
  wt c && git config branch.c.hopperIssue o/app#3
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In progress"},
    {"id": "I2", "ref": "o/app#2", "status": "In review"}, {"id": "I3", "ref": "o/app#3", "status": "Done"}]'
  assert_equal "$(item "$APP-c" '[.removable, .issue]')" '[true,"o/app#3"]'
  wt free
  answer_exit HopperProject 1
  kept c "can't read the board"
  [ ! -e "$APP-free" ] # the others go on
  rm "$MOCK_GH_DIR/HopperProject.exit"
  kept a "o/app#1 is in progress"
  kept b "o/app#2 is in review"
}

@test "kept: another checkout inside it, also in ignored folders, and a bare one" {
  local d
  wt nest && git init -q "$APP-nest/tmp/dep"
  kept nest "another git checkout is inside it: tmp/dep/.git"
  printf '.venv/\nvendor/\n' >"$HOME/excludes"
  git config core.excludesFile "$HOME/excludes"
  for d in node_modules/dep .venv/src/dep vendor/bundle/dep; do
    wt pack && git init -q "$APP-pack/$d"
    kept pack "another git checkout is inside it: $d/.git"
    git worktree remove --force "$APP-pack" && git branch -q -D pack
    : >"$GIT_LOG"
  done
  wt bare && git init -q --bare "$APP-bare/tmp/dep.git" && old "$APP-bare"
  kept bare "another git checkout is inside it: tmp/dep.git/HEAD"
  wt plain && mkdir -p "$APP-plain/node_modules/dep" && printf 'x\n' >"$APP-plain/node_modules/dep/HEAD"
  assert_equal "$(item "$APP-plain" .removable)" true
  wt outer && git worktree add -q --detach "$APP-outer/tmp/inner" origin/main
  kept outer "another worktree is inside it"
}

@test "kept: a folder or an ignored file that can't be read" {
  [ "$(id -u)" != 0 ] || skip "root reads everything"
  wt shut && mkdir -p "$APP-shut/node_modules/a" && chmod 000 "$APP-shut/node_modules/a"
  wt env && printf 'k\n' >"$APP-env/.env" && old "$APP-env" && chmod 000 "$APP-env/.env"
  kept shut "can't look into all its folders"
  kept env "can't read all its ignored files"
  chmod 700 "$APP-shut/node_modules/a"
}

@test "kept: a folder that lost its .git, also inside the main checkout" {
  wt lost && rm "$APP-lost/.git"
  kept lost "can't read it as a worktree"
  git worktree add -q -b in "$APP/tmp/in" origin/main
  old "$APP/tmp/in" && rm "$APP/tmp/in/.git"
  prune --yes
  [ -f "$APP/tmp/in/a.txt" ]
}

@test "detached: removed when its commit is in origin's default, else kept" {
  git worktree add -q --detach "$APP-det" origin/main && old "$APP-det"
  git worktree add -q --detach "$APP-det2" origin/main && commit "$APP-det2" d.txt
  kept det2 "detached at a commit"
  [ ! -e "$APP-det" ]
}

@test "a missing folder: its entry is cleared, after 7 days, by git worktree prune" {
  wt gone && rm -rf "$APP-gone" && age_entry app-gone
  assert_equal "$(item "$APP-gone" '[.missing, .removable, .removed]')" '[true,true,false]'
  prune --yes
  assert_success
  assert_output --partial "Removed 1 entry whose folder is gone."
  [ ! -e "$APP/.git/worktrees/app-gone" ]
  has_branch gone
}

@test "listing doesn't let the fetch's automatic maintenance clear an entry" {
  local i
  wt gone && rm -rf "$APP-gone" && age_entry app-gone
  # git gc --auto counts the loose objects in objects/17, which is where these three go.
  git -C "$APP" config gc.auto 1
  git -C "$APP" config gc.autoDetach false
  for i in 263 410 523; do printf '%s\n' "$i" | git -C "$APP" hash-object -w --stdin; done
  prune
  assert_success
  assert_output --partial "removable  $APP-gone"
  [ -e "$APP/.git/worktrees/app-gone" ]
}

@test "a moved folder keeps its entry, and the old ones wait for it only if git would take it too" {
  wt gone && rm -rf "$APP-gone" && age_entry app-gone
  wt moved && mv "$APP-moved" "$HOME/elsewhere"
  prune --yes
  assert_output --partial "run git worktree repair there"
  [ -e "$APP/.git/worktrees/app-moved" ]
  [ ! -e "$APP/.git/worktrees/app-gone" ]
  git -C "$APP" worktree repair "$HOME/elsewhere"
  git -C "$HOME/elsewhere" status
}

@test "a missing lane, and a commit that only a missing worktree has, stop the clearing" {
  wt gone && rm -rf "$APP-gone" && age_entry app-gone
  wt lane2 && rm -rf "$APP-lane2" && age_entry app-lane2
  prune --yes
  assert_failure 3
  assert_output --partial "a lane's folder"
  assert_output --partial "would also clear $APP/.git/worktrees/app-lane2"
  [ -e "$APP/.git/worktrees/app-gone" ]
  git worktree remove "$APP-lane2"
  git worktree add -q --detach "$APP-only" origin/main && commit "$APP-only" o.txt
  rm -rf "$APP-only" && age_entry app-only
  prune --yes
  assert_failure 3
  assert_output --partial "no branch has its commit"
  [ -e "$APP/.git/worktrees/app-only" ]
}

@test "the main checkout and the default branch are never removed" {
  git switch -q -c side
  old "$APP"
  git worktree add -q "$APP-main" main && old "$APP-main"
  prune --yes
  assert_success
  [ -f "$APP/a.txt" ]
  [ ! -e "$APP-main" ]
  has_branch main
  has_branch side
  assert_equal "$(item "$APP" '[.main, .removable]')" '[true,false]'
}

@test "a change after the first look keeps it" {
  wt race && commit "$APP-race" r.txt
  jq -nc --argjson n "$(pr 9 MERGED "$(head_of "$APP-race")")" \
    '{data: {repository: {pullRequests: {totalCount: 1, nodes: $n}}}}' >"$HOME/answer"
  # GitHub is asked after the local checks.
  # shellcheck disable=SC2016 # for the script to expand
  printf 'printf x >"$HOME/git/app-race/late.txt"\ncat "$HOME/answer"\n' >"$MOCK_GH_DIR/HopperBranchPrs.sh"
  prune --yes
  assert_failure 3
  assert_output --partial "uncommitted changes"
  [ -f "$APP-race/late.txt" ]
}

@test "ignored files: those that can't be put back are shown, and go" {
  wt ign
  printf 'k\n' >"$APP-ign/.env"
  mkdir "$APP-ign/tmp" "$APP-ign/node_modules"
  printf 'n\n' >"$APP-ign/tmp/notes"
  printf 'n\n' >"$APP-ign/node_modules/x"
  old "$APP-ign"
  assert_equal "$(item "$APP-ign" '.ignored | map(.path) | sort')" '[".env","tmp/"]'
  prune
  assert_output --partial "ignored files that go with it: .env ("
  refute_output --partial node_modules
  prune --yes
  assert_success
  [ ! -e "$APP-ign" ]
}

@test "thousands of ignored files, each listed: still listed and removed, and the others too" {
  wt many && wt next
  git config core.excludesFile "$HOME/excludes"
  printf '*.o\n' >"$HOME/excludes"
  mkdir "$APP-many/src" && printf 'c\n' >"$APP-many/src/c.txt"
  git -C "$APP-many" add src && git -C "$APP-many" commit -q -m src && old "$APP-many"
  git -C "$APP-many" push -q "$ORIGIN" many:main
  (cd "$APP-many/src" && seq -f 'an-object-file-with-a-rather-long-name-%05g.o' 1 5000 | xargs touch)
  old "$APP-many"
  assert_equal "$(item "$APP-many" '[.removable, (.ignored | length)]')" '[true,5000]'
  prune --yes
  assert_success
  assert_output --partial "and 4995 more"
  assert_output --partial "Removed 2 worktrees"
  [ ! -e "$APP-many" ]
  [ ! -e "$APP-next" ]
}

@test "--yes --json still names the issue when the branch is gone" {
  wt iss && git config branch.iss.hopperIssue o/app#3
  prune --yes --json
  assert_success
  assert_equal "$(jq -c '.[1] | [.issue, .removed, .branch_deleted]' <<<"$output")" '["o/app#3",true,true]'
}

@test "a branch with the name of a tag can go too" {
  git tag same
  wt same
  assert_equal "$(item "$APP-same" '[.removable, .reasons]')" '[true,[]]'
}

@test "--json: one object per worktree" {
  wt one
  prune --json
  assert_success
  assert_equal "$(jq -c 'length' <<<"$output")" 2
  assert_equal "$(jq -c '.[1] | [.path, .repo, .branch, .issue, .main, .missing, .removable, .reasons, .removed, .error]' <<<"$output")" \
    "[\"$APP-one\",\"o/app\",\"one\",null,false,false,true,[],false,null]"
  assert_equal "$(jq -r '.[1] | .size > 0 and (.head | length) == 40' <<<"$output")" true
}

@test "--from: only what the approved list had, unchanged" {
  local list="$HOME/list.json"
  wt yes
  wt env && mkdir "$APP-env/tmp" && printf 'n\n' >"$APP-env/tmp/notes" && old "$APP-env"
  wt moved
  wt busy && printf 'x\n' >"$APP-busy/u.txt"
  wt gone1 && rm -rf "$APP-gone1" && age_entry app-gone1
  prune --json
  printf '%s\n' "$output" >"$list"
  printf 'r\n' >"$APP-env/tmp/results.csv" # inside a folder that the list showed
  old "$APP-env"
  commit "$APP-moved" m.txt && git -C "$APP-moved" push -q "$ORIGIN" moved:main
  rm "$APP-busy/u.txt"
  wt gone2 && rm -rf "$APP-gone2" && age_entry app-gone2
  prune --yes --from "$list"
  assert_success
  [ ! -e "$APP-yes" ]
  [ -d "$APP-env" ]
  [ -d "$APP-moved" ]
  [ -d "$APP-busy" ]
  [ -e "$APP/.git/worktrees/app-gone1" ]
  [ -e "$APP/.git/worktrees/app-gone2" ]
  assert_output --partial "$APP-env  (env)  changed since the list you approved"
  assert_output --partial "$APP-moved  (moved)  changed since the list you approved"
  assert_output --partial "$APP-busy  (busy)  not in the list you approved"
  assert_output --partial "$APP-gone2  (gone2)  not in the list you approved"
  local bad
  for bad in '{}' '[1]' 'x' ''; do
    printf '%s' "$bad" >"$list"
    prune --yes --from "$list"
    assert_failure 1
  done
  prune --yes --from "$HOME/none.json"
  assert_failure 1
  [ -d "$APP-env" ]
}

@test "--from: the contents of ignored files count, not only their names, sizes and times" {
  local list="$HOME/list.json" n
  for n in same bytes link; do
    wt "$n" && mkdir "$APP-$n/tmp"
    printf 'key=1\n' >"$APP-$n/.env"
    printf 'n\n' >"$APP-$n/tmp/a name"
    printf 'n\n' >"$APP-$n/tmp/two"$'\n'"lines"
    ln -s one "$APP-$n/tmp/link"
    old "$APP-$n"
  done
  wt line && printf 'n\n' >"$APP-line/tmp"$'\n'"x" && printf 'tmp*\n' >"$HOME/excludes"
  git config core.excludesFile "$HOME/excludes"
  old "$APP-line"
  prune --json
  assert_success
  printf '%s\n' "$output" >"$list"
  assert_equal "$(jq -c 'map(select(.main | not) | .removable) | sort' "$list")" '[false,true,true,true]'
  printf 'key=2\n' >"$APP-bytes/.env" && old "$APP-bytes"
  ln -sfn two "$APP-link/tmp/link" && old "$APP-link"
  prune --yes --from "$list"
  assert_success
  [ ! -e "$APP-same" ]
  assert_output --partial "$APP-bytes  (bytes)  changed since the list you approved"
  assert_output --partial "$APP-link  (link)  changed since the list you approved"
  assert_output --partial "$APP-line  (line)  an ignored file has a line break in its name"
  assert_equal "$(cat "$APP-bytes/.env")" "key=2"
}

@test "--from: a list of another version approves nothing, also without ignored files" {
  local list="$HOME/list.json"
  wt one
  wt gone && rm -rf "$APP-gone" && age_entry app-gone
  "$HOPPER" worktree prune --json | jq 'map(del(.format))' >"$list"
  prune --yes --from "$list"
  assert_failure 3
  assert_output --partial "$APP-one  (one)  the list you approved is from another version of hopper"
  assert_output --partial "$APP-gone  (gone)  the list you approved is from another version of hopper"
  [ -d "$APP-one" ]
  [ -e "$APP/.git/worktrees/app-gone" ]
}

@test "scope: this clone's repo, a named one, --all; never everything by default" {
  clone web
  git -C "$HOME/git/web" worktree add -q -b w "$HOME/git/web-w" origin/main && old "$HOME/git/web-w"
  wt here
  prune
  assert_output --partial "$APP-here"
  refute_output --partial web-w
  cd "$HOME"
  prune
  assert_failure 2
  prune O/Web
  assert_output --partial web-w
  refute_output --partial app-here
  prune --all
  assert_output --partial web-w
  assert_output --partial app-here
  prune o/none
  assert_failure 3
  [ -d "$APP-here" ]
  [ -d "$HOME/git/web-w" ]
}

@test "bad arguments: exit 2, and nothing is touched" {
  wt here
  : >"$GIT_LOG"
  local args
  while IFS= read -r args; do
    # shellcheck disable=SC2086 # words on purpose
    prune $args
    assert_failure 2
  done <<'ARGS'
o/app --all
o/app o/web
app
--older-than
--older-than 0h
--older-than 24
--older-than 1w
--from x
--yes --from
--yes --report
--json --report
o/app --report
--yes --install
--all --install
--older-than 2d --install
--yes --uninstall
--install --uninstall
--dry-run
--dry-run --uninstall
--force
ARGS
  [ ! -s "$GIT_LOG" ]
  [ -d "$APP-here" ]
}

@test "--report: one prunable event a day for the desk, and nothing is removed" {
  prune --report
  assert_success
  assert_output --partial "nothing to prune"
  run "$HOPPER" events --kind prunable
  assert_failure 3
  wt idle
  prune --report
  assert_success
  prune --report
  assert_success
  run "$HOPPER" events --kind prunable --json
  assert_equal "$(jq -c '[(.events | length), .events[0].repo, .events[0].notify]' <<<"$output")" '[1,null,true]'
  assert_equal "$(jq -r '.events[0].text | startswith("1 worktree, ")' <<<"$output")" true
  [ -d "$APP-idle" ]
}

# How many prunable events there are.
prunables() { "$HOPPER" events --kind prunable --json 2>/dev/null | jq '.events | length'; }
hours_ago() { jq -nr --argjson h "$1" 'now - $h * 3600 | floor | todate'; } # HOURS

@test "--report: the time of the last event decides, not the events log (#31)" {
  local state="$XDG_STATE_HOME/hopper" t
  wt idle
  prune --report
  assert_success
  [[ "$(cat "$state/prune.notified")" =~ ^20[0-9-]+T[0-9:]+Z$ ]] || false
  rm "$state/events.jsonl"
  prune --report
  assert_success
  [ ! -e "$state/events.jsonl" ]
  hours_ago 19 >"$state/prune.notified"
  prune --report
  assert_success
  [ ! -e "$state/events.jsonl" ]
  for t in "$(hours_ago 21)" "$(hours_ago -2)" 'zzz' ''; do
    rm -f "$state/events.jsonl"
    printf '%s\n' "$t" >"$state/prune.notified"
    prune --report
    assert_success
    assert_equal "$t: $(prunables)" "$t: 1"
    [ "$(cat "$state/prune.notified")" != "$t" ]
  done
}

@test "--report: a time that can't be written is a note, not a failure (#31)" {
  mkdir -p "$XDG_STATE_HOME/hopper/prune.notified"
  wt idle
  # A folder in its place: mv would put the file inside it.
  prune --report
  assert_success
  [[ "$stderr" == *"couldn't write $XDG_STATE_HOME/hopper/prune.notified"* ]] || false
  assert_equal "$(ls -A "$XDG_STATE_HOME/hopper/prune.notified")" ""
  assert_equal "$(prunables)" 1
}

# A hopper that nothing has built yet, run as if this machine had no go on PATH.
no_go() { # ARGS...
  local copy="$BATS_TEST_TMPDIR/copy"
  mkdir -p "$copy/cli"
  cp -R "$REPO_ROOT/bin" "$REPO_ROOT/lib" "$copy/"
  # shellcheck disable=SC2016 # for the inner shell to expand
  run --separate-stderr bash -c 'command() { if [ "${2:-}" = go ]; then return 1; fi; builtin command "$@"; }
    export -f command; exec "$@"' _ "$copy/bin/hopper" "$@"
}

@test "--report without Go: the event isn't recorded, it says so, and the next run tries again (#31)" {
  wt idle
  no_go worktree prune --report
  assert_success
  assert_output --partial '1 worktree, '
  [[ "$stderr" == *'needs Go'*"couldn't record the prunable event."* ]] || false
  [ ! -e "$XDG_STATE_HOME/hopper/prune.notified" ]
  prune --report
  assert_success
  assert_equal "$(prunables)" 1
}

@test "--install --dry-run: a daily, list-only run; --uninstall without one" {
  prune --install --dry-run
  assert_success
  assert_output --partial "/bin/hopper"
  assert_output --partial "/usr/sbin"
  refute_output --partial "--yes"
  [ ! -e "$XDG_STATE_HOME/hopper" ]
  if [ "$(uname -s)" = Darwin ]; then
    assert_output --partial '<string>com.github.holtonma.hopper.prune</string>'
    assert_output --partial '<string>worktree</string><string>prune</string><string>--report</string>'
    assert_output --partial '<key>Hour</key><integer>9</integer>'
    refute_output --partial RunAtLoad
  else
    assert_output --partial '0 9 * * * PATH='
    assert_output --partial 'worktree prune --report >>'
  fi
  prune --uninstall
  assert_failure 3
}

# On macOS --install would load a real agent.
@test "--install off macOS: the cron line's log folder is there; --uninstall names the crontab (#31)" {
  [ "$(uname -s)" != Darwin ] || skip "launchd"
  prune --install
  assert_success
  assert_output --partial "worktree prune --report >>$XDG_STATE_HOME/hopper/prune.log"
  [ -d "$XDG_STATE_HOME/hopper" ]
  prune --uninstall
  assert_failure 3
  [[ "$stderr" == *"crontab -e"* ]] || false
}

@test "--install without Go: still installs, and says the event can't be recorded (#31)" {
  [ "$(uname -s)" != Darwin ] || skip "launchd"
  no_go worktree prune --install
  assert_success
  assert_output --partial '0 9 * * * PATH='
  [[ "$stderr" == *'needs Go'*"can't record its prunable event"* ]] || false
}
