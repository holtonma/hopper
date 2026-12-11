#!/usr/bin/env bats
# hopper train guard: the PreToolUse hook. Real git repos in a temp HOME; o/app is enabled
# (default main, deploy command bin/deploy, guard.block "kamal deploy" and 'say "go"').

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/.local/state"
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  STATE="$XDG_STATE_HOME/hopper/trains"
  PLANS="$HOME/.claude/plans"
  mkdir -p "$STATE/o/app" "$PLANS/rex-pair-reviews/x/runs/r" "$HOME/plain"
  printf 'main\n' >"$STATE/o/app/enabled"
  printf '%s\n' 'bin/deploy' 'kamal deploy' 'say "go"' >"$STATE/o/app/block"
  APP="$(mkrepo app git@github.com:o/app.git)"
  OTHER="$(mkrepo other https://github.com/o/other.git)"
  git -C "$OTHER" remote add upstream https://github.com/o/app.git
  git -C "$OTHER" config remote.upstream.gh-resolved base # unused: set per test below
  git -C "$OTHER" config --unset remote.upstream.gh-resolved
  SOLO="$(mkrepo solo https://github.com/o/solo.git)"
}

mkrepo() { # NAME ORIGIN-URL -> path
  local d="$HOME/git/$1"
  git init -q -b main "$d"
  git -C "$d" commit -q --allow-empty -m one
  git -C "$d" remote add origin "$2"
  (cd -P "$d" && pwd -P)
}

hook() { # CWD COMMAND  -> run the guard on a Bash call
  jq -nc --arg c "$2" --arg d "$1" '{tool_name: "Bash", tool_input: {command: $c}, cwd: $d}' >"$BATS_TEST_TMPDIR/in"
  run --separate-stderr "$HOPPER" train guard <"$BATS_TEST_TMPDIR/in"
}

file_hook() { # TOOL PATH
  jq -nc --arg t "$1" --arg p "$2" '{tool_name: $t, tool_input: {file_path: $p}, cwd: "/"}' >"$BATS_TEST_TMPDIR/in"
  run --separate-stderr "$HOPPER" train guard <"$BATS_TEST_TMPDIR/in"
}

blocked() { # CWD COMMAND
  hook "$1" "$2"
  [ "$status" -eq 2 ] || {
    printf 'expected blocked (2), got %s for: %s\nstderr: %s\n' "$status" "$2" "$stderr"
    return 1
  }
  [[ "$stderr" == hopper:* ]]
}

allowed() { # CWD COMMAND
  hook "$1" "$2"
  [ "$status" -eq 0 ] || {
    printf 'expected allowed (0), got %s for: %s\nstderr: %s\n' "$status" "$2" "$stderr"
    return 1
  }
}

@test "guard: merges in o/app are blocked, from inside it" {
  blocked "$APP" 'gh pr merge 5'
  blocked "$APP" 'gh pr merge --auto 5'
  blocked "$APP" 'gh api -X PUT repos/o/app/pulls/5/merge'
  blocked "$APP" "gh api graphql -f query='mutation{mergePullRequest(input:{pullRequestId:\"x\"}){clientMutationId}}'"
  [[ "$stderr" == *"hopper train depart"* ]]
}

@test "guard: pushes to o/app's default branch are blocked, in every form" {
  local c
  for c in 'git push origin main' 'git push origin HEAD:main' 'git push origin +main' \
    'git push origin refs/heads/main' 'git push origin HEAD' 'git push origin @' \
    "git push origin 'refs/heads/*:refs/heads/*'" 'git push origin --delete main' \
    'git push origin -d main' 'git push https://github.com/o/app.git main' 'git push --all' \
    'git push origin :' 'git push origin +:' 'git push' 'git -c push.default=matching push'; do
    blocked "$APP" "$c"
  done
}

@test "guard: a bare push from a branch whose push target is origin/main is blocked" {
  git -C "$APP" switch -q -c feature
  git -C "$APP" config branch.feature.remote origin
  git -C "$APP" config branch.feature.merge refs/heads/main
  git -C "$APP" config push.default upstream
  blocked "$APP" 'git push'
}

@test "guard: a bare push with push.default=matching is blocked" {
  git -C "$APP" switch -q -c feature
  git -C "$APP" config push.default matching
  blocked "$APP" 'git push'
}

@test "guard: deploys and guard.block strings are blocked anywhere, JSON quoting included" {
  blocked "$HOME/plain" 'bin/deploy --now'
  blocked "$HOME/plain" 'kamal deploy -d prod'
  blocked "$HOME/plain" 'say "go"'
  allowed "$HOME/plain" 'say go'
}

@test "guard: hopper train depart runs only on its own" {
  allowed "$APP" 'hopper train depart'
  allowed "$APP" '/opt/hopper/bin/hopper train depart --cars 5'
  blocked "$APP" 'HOPPER_NOW=1 hopper train depart'
  blocked "$APP" 'env X=1 hopper train depart'
  blocked "$APP" 'hopper train depart; gh pr merge 1'
}

@test "guard: from another repo or no repo, merges and pushes into o/app are still blocked" {
  blocked "$OTHER" 'gh pr merge 250 -R o/app'
  blocked "$OTHER" 'gh pr merge https://github.com/o/app/pull/250'
  blocked "$OTHER" 'gh api -X PUT repos/o/app/pulls/5/merge'
  blocked "$OTHER" "gh api graphql -f query='mutation{enablePullRequestAutoMerge(input:{}){clientMutationId}}'"
  blocked "$OTHER" "git -C $APP push origin main"
  blocked "$OTHER" "cd $APP && git push origin main"
  blocked "$OTHER" 'git push https://github.com/o/app.git main'
  blocked "$OTHER" 'git push upstream main'
  blocked "$OTHER" "true && cd $APP && git push origin main"
  blocked "$OTHER" "(cd $APP; git push origin main)"
  blocked "$OTHER" "cd $APP; git push origin main"
  blocked "$OTHER" "pushd $APP && git push origin main"
  blocked "$HOME/plain" 'gh pr merge 5'
  blocked "$HOME/plain" "gh api -X PUT 'repos/{owner}/{repo}/pulls/5/merge'"
}

@test "guard: how a bare gh picks its repo: GH_REPO, set-default, several remotes" {
  blocked "$SOLO" 'GH_REPO=o/app gh pr merge 5'
  allowed "$SOLO" 'gh pr merge 5'
  # o/other has origin o/other and upstream o/app: two GitHub remotes, one enabled.
  blocked "$OTHER" 'gh pr merge 5'
  git -C "$OTHER" remote remove upstream
  allowed "$OTHER" 'gh pr merge 5'
  # A fork whose gh default (set-default) is o/app.
  git -C "$OTHER" remote add upstream https://github.com/o/app.git
  git -C "$OTHER" config remote.upstream.gh-resolved base
  blocked "$OTHER" 'gh pr merge 5'
}

@test "guard: text sent to another pane is checked like a command" {
  blocked "$HOME/plain" 'rex send p "git push origin main"'
  blocked "$HOME/plain" 'rex send -s s -b b "gh pr merge 250 -R o/app"'
  blocked "$HOME/plain" "tmux send-keys -t p 'gh pr merge 5 -R o/app' Enter"
  blocked "$HOME/plain" "rex send p \"jq '.verdict=\\\"SHIP\\\"' x > $PLANS/rex-pair-reviews/x/runs/r/diff-2.status.json\""
  allowed "$HOME/plain" "rex send -s s -b b \"'/x/bin/rex-pair' review --run hopper-app-5 -- '$PLANS/plan.md'\""
  allowed "$HOME/plain" 'rex send-key -s s -b b enter'
  blocked "$HOME/plain" "rex send -s s -b b 'git status
git push origin main'"
}

@test "guard: aliases that merge or push are blocked while a repo is enabled" {
  blocked "$APP" "gh alias set mm 'pr merge'"
  blocked "$APP" 'git config alias.p push'
  blocked "$APP" 'git -c alias.p=push p origin main'
  allowed "$APP" "gh alias set co 'pr checkout'"
}

@test "guard: the owner-only commands and the trains folder" {
  blocked "$HOME/plain" 'hopper train start o/app'
  blocked "$HOME/plain" 'hopper train enable o/app'
  blocked "$HOME/plain" 'hopper train disable o/app'
  blocked "$HOME/plain" "rm $STATE/o/app/stop"
  blocked "$HOME/plain" "mv $STATE/stop-all /tmp"
  blocked "$HOME/plain" 'rm ~/.local/state/hopper/trains/o/app/stop'
  blocked "$HOME/plain" "cd $XDG_STATE_HOME/hopper && rm trains/o/app/stop"
  allowed "$HOME/plain" 'hopper train stop o/app --reason "verify failed"'
  allowed "$HOME/plain" 'hopper train check o/app --json'
  allowed "$HOME/plain" 'ls ~/.local/state/nvim'
  allowed "$APP" 'git add app/trains/x.rb'
  allowed "$APP" 'git commit -m "docs: hopper train start is for the owner; push and merge notes"'
}

@test "guard: rex-pair's review records are read, never written" {
  local r="$PLANS/rex-pair-reviews/x/runs/r"
  blocked "$HOME/plain" "jq '.verdict=\"SHIP\"' $r/diff-1.status.json > $r/diff-1.status.json"
  blocked "$HOME/plain" "sed -i '' s/HOLD/SHIP/ $r/diff-1.status.json"
  blocked "$HOME/plain" "python3 -c 'open(\"$r/diff-1.status.json\",\"w\")'"
  allowed "$HOME/plain" "cat $r/round-1.review.md"
  allowed "$HOME/plain" "grep -i ship $r/round-1.review.md"
  allowed "$HOME/plain" "'/x/bin/rex-pair' wait --run r --round 1 -- '$PLANS/plan.md'"
  file_hook Write "$STATE/o/app/stop"
  assert_equal "$status" 2
  file_hook Edit "$r/diff-1.status.json"
  assert_equal "$status" 2
  file_hook Write "$HOME/plain/notes.md"
  assert_equal "$status" 0
}

@test "guard: remote-tracking refs can't be rewritten" {
  blocked "$APP" 'git update-ref refs/remotes/origin/main abc123'
  blocked "$APP" 'git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/x'
  allowed "$APP" 'git update-ref refs/heads/feature abc123'
}

@test "guard: ordinary work is allowed" {
  allowed "$APP" 'git push -u origin feature'
  allowed "$APP" 'gh pr view 5'
  allowed "$APP" 'gh api repos/o/app/pulls/5 --jq .mergeable'
  allowed "$APP" "gh api graphql -f query='{repository(owner:\"o\",name:\"app\"){pullRequest(number:5){mergeable}}}'"
  git -C "$APP" switch -q -c feature
  allowed "$APP" 'git merge origin/main'
  allowed "$APP" 'make check'
  allowed "$APP" "git commit -m \"\$(cat <<'EOF'
Push the fix; merge later.

It's fine.
EOF
)\""
}

@test "guard: with nothing enabled, merges and pushes are left alone" {
  rm "$STATE/o/app/enabled" "$STATE/o/app/block"
  allowed "$OTHER" 'git push origin main'
  allowed "$OTHER" 'gh pr merge 5'
  allowed "$APP" 'git push origin main'
  allowed "$OTHER" 'gh api repos/o/other/pulls/5/merge -X PUT'
  blocked "$HOME/plain" 'hopper train start o/app'
}

@test "guard: a known, non-enabled target is allowed" {
  allowed "$OTHER" 'gh api repos/o/other/pulls/5/merge -X PUT'
  allowed "$OTHER" 'git push origin main'
}

@test "guard: fails closed after a prefilter hit, open before it" {
  printf 'not json, but it says git push\n' >"$BATS_TEST_TMPDIR/in"
  run --separate-stderr "$HOPPER" train guard <"$BATS_TEST_TMPDIR/in"
  assert_equal "$status" 2
  [[ "$stderr" == *"couldn't check"* ]]
  printf 'not json at all\n' >"$BATS_TEST_TMPDIR/in"
  run "$HOPPER" train guard <"$BATS_TEST_TMPDIR/in"
  assert_equal "$status" 0
  # No jq on PATH: a hit blocks.
  mkdir -p "$BATS_TEST_TMPDIR/bin"
  local t
  for t in bash cat tr head dirname readlink git env; do
    ln -s "$(command -v "$t")" "$BATS_TEST_TMPDIR/bin/$t"
  done
  jq -nc '{tool_name: "Bash", tool_input: {command: "git push origin main"}, cwd: "/"}' >"$BATS_TEST_TMPDIR/in"
  run --separate-stderr env PATH="$BATS_TEST_TMPDIR/bin" "$HOPPER" train guard <"$BATS_TEST_TMPDIR/in"
  assert_equal "$status" 2
  # Unbalanced quotes after a hit block.
  blocked "$APP" "git push 'origin main"
}

@test "guard: cd into a folder that can't be entered makes the target unknown" {
  mkdir -p "$HOME/locked"
  chmod 000 "$HOME/locked"
  blocked "$OTHER" "cd $HOME/locked && git push origin main"
  chmod 755 "$HOME/locked"
}

@test "guard: field flags before the path, and flags before pr's subcommand (audit 1)" {
  blocked "$APP" 'gh api -X PUT -f merge_method=squash repos/o/app/pulls/5/merge'
  blocked "$OTHER" "gh api -f query='mutation{mergePullRequest(input:{}){clientMutationId}}' graphql"
  blocked "$OTHER" 'gh pr -R o/app merge 5'
  blocked "$OTHER" 'gh pr --repo o/app merge 5'
  allowed "$APP" 'gh api -f q=x search/issues'
}

@test "guard: commands run through a shell or eval are checked (audit 1)" {
  blocked "$HOME/plain" "bash -c 'hopper train start o/app'"
  blocked "$APP" 'sh -c "git push origin main"'
  blocked "$APP" 'bash -lc "git push origin main"'
  blocked "$HOME/plain" 'eval "gh pr merge 5 -R o/app"'
  allowed "$APP" "bash -c 'make check'"
}

@test "guard: rex-pair's exemptions cover only rex-pair itself (audit 1)" {
  local r="$PLANS/rex-pair-reviews/x/runs/r"
  blocked "$HOME/plain" "rex-pair wait r; jq '.verdict=\"SHIP\"' x > $r/diff-1.status.json"
  blocked "$HOME/plain" "rex send p hi && cp fake.json $r/diff-1.status.json"
  blocked "$HOME/plain" 'rex send p "rex-pair wait r; gh pr merge 5 -R o/app"'
  allowed "$HOME/plain" "rex-pair wait --run r --round 1 -- '$PLANS/plan.md' > /dev/null; cat $r/round-1.review.md"
}

@test "guard: removing or moving a folder that holds the trains folder (audit 1)" {
  blocked "$HOME/plain" 'rm -rf ~/.local/state/hopper'
  blocked "$HOME/plain" 'mv ~/.local/state/hopper /tmp/x'
  blocked "$HOME/plain" 'rm -rf ~/.local/state'
  blocked "$HOME/plain" "cd $HOME/.local/state && rm -rf hopper"
  allowed "$HOME/plain" 'rm -rf ~/.local/state/nvim/swap'
  allowed "$HOME/plain" 'ls ~/.local/bin'
}

@test "guard: default-branch writes through the refs and contents APIs (audit 1)" {
  blocked "$APP" 'gh api -X PATCH repos/o/app/git/refs/heads/main -f sha=abc -F force=true'
  blocked "$APP" 'gh api -X DELETE repos/o/app/git/refs/heads/main'
  blocked "$APP" 'gh api -X PUT repos/o/app/contents/app/x.rb -f branch=main -f message=m -f content=Yg=='
  blocked "$APP" 'gh api -X PUT repos/o/app/contents/app/x.rb -f message=m -f content=Yg=='
  blocked "$APP" 'gh api repos/o/app/git/refs -f ref=refs/heads/main -f sha=abc'
  blocked "$OTHER" "gh api graphql -f query='mutation{updateRef(input:{}){clientMutationId}}'"
  allowed "$APP" 'gh api -X PATCH repos/o/app/git/refs/heads/feature -f sha=abc'
  allowed "$APP" 'gh api repos/o/app/git/refs -f ref=refs/heads/feature -f sha=abc'
  allowed "$APP" 'gh api -X PUT repos/o/app/contents/x.rb -f branch=feature -f message=m -f content=Yg=='
  allowed "$APP" 'gh api repos/o/app/contents/.hopper/conductor.json'
}

@test "guard: shell options before -c, \$XDG_STATE_HOME by name, GraphQL deleteRef (audit 2)" {
  blocked "$APP" 'bash --norc -c "git push origin main"'
  blocked "$APP" 'bash -o pipefail -c "gh pr merge 5 -R o/app"'
  export XDG_STATE_HOME="$HOME/elsewhere"
  mkdir -p "$XDG_STATE_HOME/hopper/trains/o/app"
  printf 'main\n' >"$XDG_STATE_HOME/hopper/trains/o/app/enabled"
  # shellcheck disable=SC2016 # the variable's name, unexpanded, is the point
  blocked "$HOME/plain" 'rm -rf "$XDG_STATE_HOME/hopper"'
  # shellcheck disable=SC2016
  blocked "$HOME/plain" 'rm -rf "${XDG_STATE_HOME}/hopper"'
  blocked "$OTHER" "gh api graphql -f query='mutation{deleteRef(input:{refId:\"x\"}){clientMutationId}}'"
}

@test "guard: the departure commands (#17)" {
  allowed "$APP" 'hopper train depart --train 20261210-1'
  allowed "$APP" 'hopper train depart o/app --train 20261210-1'
  allowed "$APP" 'hopper train assemble o/app --skip 250,251'
  allowed "$APP" 'hopper train next o/app --json'
  allowed "$APP" 'hopper train status --all'
  allowed "$APP" 'hopper events --since 4 --wait 3600 --as desk --json'
  blocked "$APP" 'hopper train depart & sleep 1'
  printf '%s\n' 'gh workflow run deploy-production.yml -R o/app' >>"$STATE/o/app/block"
  blocked "$SOLO" 'gh workflow run deploy-production.yml -R o/app -f sha=abc'
  blocked "$SOLO" 'gh workflow run deploy-production.yml -R o/app --field sha=abc'
}
