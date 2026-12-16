# shellcheck shell=bash
# hopper worktree prune, for scripts/same-output. lsof, uname and launchctl are always fakes here: a case
# must never load a real agent, or depend on what else runs on this machine.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND='worktree prune'
# shellcheck source=gits.bash
. "${BASH_SOURCE[0]%/*}/gits.bash"

fake() { cat >"$HOME/bin/$1" && chmod +x "$HOME/bin/$1"; } # NAME, its script on stdin

# The clone git/app of o/app, whose origin is a folder here.
app() { # [SYSTEM]
  gits
  mkapp
  local origin="$HOME/origin/app.git"
  git -C git/app remote set-url origin git@github.com:o/app.git
  git -C git/app config "url.$origin.insteadOf" git@github.com:o/app.git
  printf '.env\ntmp/\nnode_modules/\n.venv/\n' >"$HOME/ignore"
  git config --global core.excludesFile "$HOME/ignore"
  mkdir bin
  fake lsof <<'SH'
#!/bin/bash
printf 'p1\nfcwd\nn/proc/1/cwd (readlink: Permission denied)\np2\nfcwd\nn%s\n' "$(pwd -P)"
[ ! -f "$HOME/cwds" ] || sed 's/^/n/' "$HOME/cwds"
exit 1
SH
  printf '#!/bin/sh\necho %s\n' "${1:-Linux}" | fake uname
  fake launchctl <<'SH'
#!/bin/sh
echo "$*" | sed 's|gui/[0-9]*|gui/ID|' >>"$HOME/launchctl.log"
[ "$1" != print ] || exit 1
[ ! -e "$HOME/fail-$1" ] || { echo "Load failed" >&2; exit 1; }
echo "$1 done"
SH
  export PATH="$HOME/bin:$PATH"
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In progress"}, {"id": "I2", "ref": "o/app#2", "status": "In review"},
    {"id": "I3", "ref": "o/app#3", "status": "Done"}]'
  prs '[]'
}
prs() { # NODES-JSON, the same for every branch
  answer HopperBranchPrs "$(jq -nc --argjson n "$1" '{data: {repository: {pullRequests: {totalCount: ($n | length), nodes: $n}}}}')"
}
pr() { # NUMBER STATE HEAD
  jq -nc --argjson n "$1" --arg s "$2" --arg h "$3" '[{number: $n, state: $s, headRefOid: $h, isCrossRepository: false}]'
}
wt() { # NAME: a worktree git/app-NAME on a new branch NAME, untouched for years
  git -C git/app worktree add -q --no-track -b "$1" "$HOME/git/app-$1" origin/main
  old "git/app-$1"
}
old() { find "$1" -name .git -prune -o -exec touch -h -t 202001010000 {} +; } # DIR
more() { save "git/app-$1" "$2" && old "git/app-$1"; }                        # NAME FILE: another commit
head_of() { git -C "git/app-$1" rev-parse HEAD; }                             # NAME

# Keep what is left of the worktrees and the branches.
note() {
  {
    ls git
    git -C git/app worktree list --porcelain
    git -C git/app for-each-ref --format='%(refname) %(objectname) %(upstream)'
    git -C git/app config --local --list
  } >>git.log 2>&1
}
# The new version asks GitHub again right before a removal (#282). Keep each call once, where it was first.
once() {
  rm -f "$MOCK_GH_DIR"/.count.*
  awk -v RS='--- call\n' '!seen[$0]++' "$MOCK_GH_LOG" >"$MOCK_GH_LOG.once" && mv "$MOCK_GH_LOG.once" "$MOCK_GH_LOG"
}
finish() {
  once
  chmod -R u+rwX git
  rm -rf git seed origin
}

case_arguments() {
  app
  local args
  while IFS= read -r args; do
    # shellcheck disable=SC2086 # words on purpose
    hopper_run worktree prune $args
  done <<'ARGS'
o/app --all
o/app o/web
app
-
--older-than
--older-than 0h
--older-than 24
--older-than 1w
--older-than 10000h
--yes
--remove
--remove --json
--remove a --all
o/app --remove a
--remove a --report
--remove a --install
--remove a --uninstall
--remove a --remove b
--json --report
o/app --report
--all --install
--older-than 2d --install
--install --uninstall
--report --report
--dry-run
--dry-run --uninstall
--dry-run --report
--install --dry-run --dry-run
--remove nope
--remove git
--remove git/app/a
o/none
--all
o/app
ARGS
  hopper_run worktree prune
  hopper_run worktree prune ''
  hopper_run worktree prune --older-than ''
  hopper_run worktree prune --remove ''
  hopper_run worktree prune --help
  finish
}

case_nothing_here() {
  gits
  mkdir bin
  printf '#!/bin/sh\npwd -P | sed s/^/n/\n' | fake lsof
  export PATH="$HOME/bin:$PATH"
  hopper_run worktree prune --all
  hopper_run worktree prune --all --json
  hopper_run worktree prune --report
  hopper_run worktree prune o/app
  printf 'root=~/one\nroot=%s/two\n' "$HOME" >>.config/hopper/config
  hopper_run worktree prune o/app
}

case_local_reasons() {
  app
  local d
  wt mod && printf 'x\n' >>git/app-mod/a
  wt new && printf 'x\n' >git/app-new/u.txt
  wt hid && git -C git/app-hid update-index --assume-unchanged a
  wt skip && git -C git/app-skip update-index --skip-worktree a
  wt pick && git -C git/app-pick rev-parse HEAD >git/app/.git/worktrees/app-pick/CHERRY_PICK_HEAD
  wt fresh && touch git/app-fresh/a
  wt env && printf 'k\n' >git/app-env/.env
  wt many && mkdir git/app-many/{a,b,c,d,e} && for d in a b c d e; do printf 'k\n' >"git/app-many/$d/.env"; done
  wt packs && mkdir -p git/app-packs/{node_modules/a,web/node_modules/b,.venv/bin} && printf 'k\n' >git/app-packs/node_modules/a/x
  wt nest && git init -q git/app-nest/node_modules/dep
  wt bare && git init -q --bare git/app-bare/tmp/dep.git
  wt outer && git -C git/app worktree add -q --detach "$HOME/git/app-outer/tmp/inner" origin/main
  wt lock && git -C git/app worktree lock "$HOME/git/app-lock"
  wt train
  wt lane1
  wt lanes
  wt lost && rm git/app-lost/.git
  wt used && printf '%s\n' "$HOME/git/app-used/c" >cwds
  wt 'ünplain'
  hopper_run worktree prune o/app
  hopper_run worktree prune o/app --json
  for d in git/app-*; do hopper_run worktree prune --remove "$d"; done
  hopper_run worktree prune O/App --older-than 9999d
  note
  rm git/app-ünplain/a cwds
  mkdir -p state/hopper/wake
  jq -n --arg d "$HOME/git/app-lanes" '{dir: $d}' >state/hopper/wake/b.json
  hopper_run worktree prune --all
  printf 'x' >state/hopper/wake/b.json
  hopper_run worktree prune --all
  printf '#!/bin/sh\necho n/elsewhere\n' | fake lsof
  hopper_run worktree prune --all
  finish
}

case_reasons_from_github() {
  app
  local name
  wt work && more work w
  wt base
  for name in a:1 b:2 c:3 d:9; do
    wt "${name%:*}"
    git -C git/app config "branch.${name%:*}.hopperIssue" "o/app#${name#*:}"
  done
  git -C git/app worktree add -q --detach "$HOME/git/app-det" origin/main && old git/app-det
  git -C git/app worktree add -q --detach "$HOME/git/app-det2" origin/main && more det2 x
  hopper_run worktree prune --all
  hopper_run worktree prune --all --json
  prs "$(pr 7 OPEN "$(head_of work)")"
  hopper_run worktree prune --all
  prs "$(pr 7 MERGED "$(head_of work)")"
  hopper_run worktree prune --all
  prs "$(pr 7 CLOSED "$(head_of work)")"
  hopper_run worktree prune --all
  prs "$(pr 7 MERGED "$(head_of work)" | jq -c '.[0].isCrossRepository = true')"
  hopper_run worktree prune --all
  more work again
  prs "$(pr 7 MERGED "$(head_of base)")"
  hopper_run worktree prune --all
  answer HopperBranchPrs '{"data": {"repository": {"pullRequests": {"totalCount": 60, "nodes": []}}}}'
  hopper_run worktree prune --all
  answer_exit HopperBranchPrs 1 'gh: no'
  hopper_run worktree prune --all
  prs '[]'
  answer_exit HopperProject 1 'gh: no'
  hopper_run worktree prune --all
  rm "$MOCK_GH_DIR/HopperProject.exit"
  mv origin away
  hopper_run worktree prune --all
  git -C git/app remote set-head origin --delete
  git -C git/app update-ref -d refs/remotes/origin/main
  hopper_run worktree prune --all
  finish
}

case_missing_folders() {
  app
  wt gone && rm -rf git/app-gone
  wt lock && git -C git/app worktree lock "$HOME/git/app-lock" && rm -rf git/app-lock
  git -C git/app worktree add -q --detach "$HOME/git/app-only" origin/main && more only x && rm -rf git/app-only
  hopper_run worktree prune --all
  hopper_run worktree prune --all --json
  hopper_run worktree prune --remove git/app-gone
  note
  finish
}

case_removals() {
  app
  local name
  for name in one two tracked gone 'a=b'; do wt "$name"; done
  git -C git/app config branch.one.hopperIssue o/app#3
  git -C git/app branch -q --set-upstream-to=origin/main tracked
  git -C git/app config branch.gone.remote origin
  git -C git/app config branch.gone.merge refs/heads/gone
  git -C git/app worktree add -q --detach "$HOME/git/app-det" origin/main && old git/app-det
  hopper_run worktree prune --remove git/app
  hopper_run worktree prune --remove git/app-one --json
  hopper_run worktree prune --remove "$HOME/git/../git/app-two"
  hopper_run worktree prune --remove git/app-tracked
  hopper_run worktree prune --remove git/app-gone
  hopper_run worktree prune --remove git/app-a=b
  hopper_run worktree prune --remove git/app-det
  hopper_run worktree prune --remove git/app-det
  note
  # Merged on origin only: the clone's own main stays behind.
  wt ahead && more ahead x && git -C git/app-ahead push -q "$HOME/origin/app.git" ahead:main
  hopper_run worktree prune --remove git/app-ahead
  wt squash && more squash y
  prs "$(pr 9 MERGED "$(head_of squash)")"
  hopper_run worktree prune --remove git/app-squash
  git -C git/app switch -q -c side
  git -C git/app worktree add -q "$HOME/git/app-main" main && old git/app-main
  prs '[]'
  hopper_run worktree prune --remove git/app-main
  note
  cp -R git/app git/web
  git -C git/web config hopper.releaseFolder true
  hopper_run worktree prune --remove git/web
  git init -q git/nohub
  hopper_run worktree prune --remove git/nohub
  finish
}

# A git whose worktree remove fails.
case_a_removal_that_fails() {
  app
  wt one
  local real
  real="$(command -v git)"
  printf '#!/bin/bash\ncase " $* " in *" worktree remove "*) echo "fatal: no way" >&2; echo more >&2; exit 1 ;; esac\nexec %s "$@"\n' "$real" | fake git
  hopper_run worktree prune --remove git/app-one
  hopper_run worktree prune --remove git/app-one --json
  rm bin/git
  note
  finish
}

case_report() {
  app
  hopper_run worktree prune --report
  wt one
  wt two
  hopper_run worktree prune --report
  hopper_run worktree prune --report --older-than 3d
  printf 'zzz\n' >state/hopper/prune.notified
  hopper_run worktree prune --report
  rm state/hopper/prune.notified
  mkdir state/hopper/prune.notified
  hopper_run worktree prune --report
  finish
}

case_agent_on_linux() {
  app
  local no
  hopper_run worktree prune --install --dry-run
  hopper_run worktree prune --dry-run --install
  hopper_run worktree prune --install
  hopper_run worktree prune --uninstall
  ls -R state >state.log
  rm -r state
  printf 'a file\n' >state
  hopper_run worktree prune --install
  no="hopper: can't create $HOME/state/hopper; check its permissions."
  differs_like stderr "mkdir: *$no" "$no" "mkdir's own words are gone"
  finish
}

case_agent_on_a_mac() {
  app Darwin
  local no
  hopper_run worktree prune --uninstall
  hopper_run worktree prune --install --dry-run
  hopper_run worktree prune --install
  hopper_run worktree prune --install
  hopper_run worktree prune --uninstall
  touch fail-bootstrap fail-bootout
  hopper_run worktree prune --install
  hopper_run worktree prune --uninstall
  mkdir 'a&b<c>'
  mv bin/lsof 'a&b<c>/lsof'
  PATH="$HOME/a&b<c>:$PATH" hopper_run worktree prune --install --dry-run
  printf 'a file\n' >Library.txt && rm -r Library && mv Library.txt Library
  hopper_run worktree prune --install
  no="hopper: can't create $HOME/Library/LaunchAgents"
  differs_like stderr "mkdir: *$no" "$no" "mkdir's own words are gone"
  finish
}
