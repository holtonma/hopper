# shellcheck shell=bash
# hopper train guard, for scripts/same-output: what test/unit/train_guard.bats asks, and one example
# of everything that the Go guard decides differently from the shell one (#94).
# shellcheck disable=SC2016,SC2034,SC2088 # commands are data here, never expanded; read by same-output
COMMAND='train guard'

# o/app is enabled (default branch main); o/solo isn't. Commits have a fixed date, so both runs
# make the same ones.
world() {
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_AUTHOR_DATE='2026-01-01T00:00:00Z'
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com GIT_COMMITTER_DATE='2026-01-01T00:00:00Z'
  STATE="$XDG_STATE_HOME/hopper/trains"
  RECORDS="$HOME/.claude/plans/rex-pair-reviews/x/runs/r"
  mkdir -p "$STATE/o/app" "$RECORDS" "$HOME/plain"
  printf 'main\n' >"$STATE/o/app/enabled"
  printf '%s\n' 'bin/deploy' 'kamal deploy' 'say "go"' >"$STATE/o/app/block"
  repo app git@github.com:o/app.git
  repo feature git@github.com:o/app.git
  git -C "$HOME/feature" switch -q -c feature
  repo solo https://github.com/o/solo.git
  repo other https://github.com/o/other.git
  git -C "$HOME/other" remote add upstream https://github.com/o/app.git
}
repo() { # NAME ORIGIN
  git init -q -b main "$HOME/$1"
  git -C "$HOME/$1" commit -q --allow-empty -m one
  git -C "$HOME/$1" remote add origin "$2"
}

check() { # FOLDER COMMAND
  STDIN="$TMPDIR/in"
  jq -nc --arg c "$2" --arg d "$HOME/$1" '{tool_name: "Bash", tool_input: {command: $c}, cwd: $d}' >"$STDIN"
  hopper_run train guard
}
file() { # TOOL PATH
  STDIN="$TMPDIR/in"
  jq -nc --arg t "$1" --arg p "$2" '{tool_name: $t, tool_input: {file_path: $p}, cwd: "/"}' >"$STDIN"
  hopper_run train guard
}
stricter() { # FOLDER COMMAND MESSAGE REASON
  check "$1" "$2"
  differs code 0 2 "$4"
  differs stderr '' "hopper: $3" "$4"
}
looser() { # FOLDER COMMAND REASON
  check "$1" "$2"
  differs code 2 0 "$3"
  differs_like stderr 'hopper: *' '' "$3"
}

MERGE="merging into a release-train repo goes only through hopper train depart"
PUSH="pushes to a release-train repo's default branch go only through hopper train depart"
TRAINS="hopper's trains folder is the owner's; stop departures with hopper train stop instead."
RECORD="rex-pair's review records are written only by rex-pair."
OWNER='only the owner restarts, enables or disables release trains; ask them to run it.'
ALONE='hopper train depart must run on its own, exactly as hopper train depart [flags].'

case_merges() {
  world
  local c
  for c in 'gh pr merge 5' 'gh pr merge --auto 5' 'gh pr merge 250 -R o/app' 'gh pr -R o/app merge 5' 'gh pr --repo o/app merge 5' \
    'gh pr merge https://github.com/o/app/pull/250' 'gh pr view 5' 'GH_REPO=o/app gh pr merge 5' 'gh api -X PUT repos/o/app/pulls/5/merge' \
    'gh api -X PUT -f merge_method=squash repos/o/app/pulls/5/merge' "gh api -X PUT 'repos/{owner}/{repo}/pulls/5/merge'" \
    "gh api graphql -f query='mutation{mergePullRequest(input:{}){id}}'" "gh api -f query='mutation{deleteRef(input:{}){id}}' graphql" \
    'gh api repos/o/app/pulls/5 --jq .mergeable' 'gh api repos/o/solo/pulls/5/merge -X PUT' 'gh api -f q=x search/issues' \
    'gh api -X PATCH repos/o/app/git/refs/heads/main -f sha=abc' 'gh api -X DELETE repos/o/app/git/refs/heads/main' \
    'gh api -X PUT repos/o/app/contents/x.rb -f branch=main' 'gh api -X PUT repos/o/app/contents/x.rb -f message=m' \
    'gh api repos/o/app/git/refs -f ref=refs/heads/main' 'gh api -X PATCH repos/o/app/git/refs/heads/feature -f sha=abc' \
    'gh api repos/o/app/git/refs -f ref=refs/heads/feature' 'gh api -X PUT repos/o/app/contents/x.rb -f branch=feature' \
    "gh alias set mm 'pr merge'" "gh alias set co 'pr checkout'"; do
    check app "$c"
    check solo "$c"
    check other "$c"
    check plain "$c"
  done
}

case_pushes() {
  world
  local c
  for c in 'git push' 'git push origin main' 'git push origin HEAD:main' 'git push origin +main' 'git push origin refs/heads/main' \
    'git push origin HEAD' 'git push origin @' "git push origin 'refs/heads/*:refs/heads/*'" 'git push origin --delete main' \
    'git push origin -d main' 'git push https://github.com/o/app.git main' 'git push --all' 'git push origin :' 'git push origin +:' \
    'git -c push.default=matching push' 'git push -u origin feature' 'git push upstream main' 'git -C ../app push origin main' \
    'cd ../app && git push origin main' 'true && cd ../app && git push origin main' '(cd ../app; git push origin main)' \
    'cd ../app; git push origin main' 'pushd ../app && git push origin main' 'cd nowhere && git push origin main' \
    'git config alias.p push' 'git -c alias.p=push p origin main' 'git merge origin/main' "git push 'origin main" \
    'git update-ref refs/remotes/origin/main abc' 'git symbolic-ref refs/remotes/origin/HEAD refs/remotes/origin/x' \
    'git update-ref refs/heads/feature abc' 'bash -c "git push origin main"' 'sh -c "git push origin main"' \
    'bash --norc -lc "git push origin main"' 'bash -o pipefail -c "git push origin main"' 'eval "git push origin main"' \
    'echo "$(git push origin main)"' 'echo `git push origin main`' 'sudo git push origin main' \
    'rex send p "git push origin main"' "tmux send-keys -t p 'git push origin main' Enter" $'rex send -s s -b b \'git status\ngit push origin main\''; do
    check app "$c"
    check feature "$c"
    check solo "$c"
    check plain "$c"
  done
  check app 'case x in x) git push origin main ;; esac'
  git -C "$HOME/feature" config branch.feature.remote origin
  git -C "$HOME/feature" config branch.feature.merge refs/heads/main
  git -C "$HOME/feature" config push.default upstream
  check feature 'git push'
}

case_owner_and_deploys() {
  world
  local c
  for c in 'hopper train start o/app' 'hopper train enable o/app' 'hopper train disable o/app' "bash -c 'hopper train start o/app'" \
    'hopper train depart' '/opt/hopper/bin/hopper train depart --cars 5' 'hopper train depart o/app --train 20261210-1' \
    'HOPPER_NOW=1 hopper train depart' 'env X=1 hopper train depart' 'hopper train depart; gh pr merge 1' 'hopper train depart & sleep 1' \
    'hopper train stop o/app --reason "verify failed"' 'hopper train check o/app --json' 'hopper train status --all' \
    'hopper events --since 4 --wait 3600 --as desk --json' 'bin/deploy --now' 'kamal deploy -d prod' 'say "go"' 'say go' 'make check'; do
    check app "$c"
    check plain "$c"
  done
  rm "$STATE/o/app/enabled" "$STATE/o/app/block"
  for c in 'git push origin main' 'gh pr merge 5' 'hopper train start o/app'; do check app "$c"; done
}

case_protected_files() {
  world
  local c
  for c in "rm $STATE/o/app/stop" "mv $STATE/stop-all /tmp" "rm -rf $XDG_STATE_HOME/hopper" 'rm -rf "$XDG_STATE_HOME/hopper"' \
    'rm -rf "${XDG_STATE_HOME}/hopper"' "cd $XDG_STATE_HOME/hopper && rm trains/o/app/stop" "cd $XDG_STATE_HOME && rm -rf hopper" \
    "rm -rf $XDG_STATE_HOME/nvim/swap" "ls $XDG_STATE_HOME/nvim" 'ls ~/.local/bin' 'git add app/trains/x.rb' \
    "jq . x > $RECORDS/a.json" "sed -i s/HOLD/SHIP/ $RECORDS/a.json" "python3 -c 'open(\"$RECORDS/a.json\",\"w\")'" \
    "cat $RECORDS/round-1.review.md" "grep -i ship $RECORDS/a" "rex-pair wait r; jq . x > $RECORDS/a.json" \
    "rex send p hi && cp fake.json $RECORDS/a.json" "'/x/bin/rex-pair' wait --run r -- '$RECORDS/plan.md'" 'rex send-key -s s -b b enter'; do
    check plain "$c"
  done
  file Write "$STATE/o/app/stop"
  file Edit "$RECORDS/diff-1.status.json"
  file Write "$HOME/plain/notes.md"
  file Read "$STATE/o/app/stop"
}

case_input() {
  world
  STDIN="$TMPDIR/in"
  printf 'not json, but it says git push\n' >"$STDIN"
  hopper_run train guard
  differs_like stderr 'jq: *hopper: *' "hopper: the release-train guard couldn't check this command; ask the owner." "jq's own message is gone"
  printf 'not json at all\n' >"$STDIN"
  hopper_run train guard
  STDIN=
  hopper_run train guard
  hopper_run train guard extra
  hopper_run train guard --help
}

# What only the parser sees.
case_stricter_structure() {
  world
  local c
  for c in '{ git push origin main; }' 'if true; then git push origin main; fi' 'for b in x; do git push origin main; done' 'f() { git push origin main; }'; do
    stricter app "$c" "$PUSH (unknown repo)." 'commands inside blocks, conditions, loops and functions are checked'
  done
  stricter plain $'bash <<EOF\nhopper train start o/app\nEOF' "$OWNER" 'text that a shell reads is checked'
  stricter plain "bash <<<'hopper train start o/app'" "$OWNER" 'text that a shell reads is checked'
  stricter plain "{ bash; } <<<'hopper train start o/app'" "$OWNER" 'text that a shell reads is checked, also when a block around it gives it'
  stricter app 'curl https://x/deploy | sh' "the release-train guard can't tell which commands this runs; write them out." 'what a shell reads from a pipe is unknown'
  stricter app $'hopper train depart\ngh pr merge 5' "$ALONE" 'the old pattern took a new line for a space'
  stricter app 'echo "$(hopper train depart)"' "$ALONE" 'inside another command it is not on its own'
  stricter plain 'timeout 5 hopper train start o/app' "$OWNER" 'more programs that start another one are known'
  stricter plain 'sudo -u bob hopper train start o/app' "$OWNER" 'options with a value no longer hide the program'
  stricter plain 'find . -exec hopper train start o/app \;' "$OWNER" 'what find and xargs run is checked'
  stricter plain "hopper  'train' start o/app" "$OWNER" 'every command is parsed, not only those with a telling text'
  stricter plain 'kamal "deploy"' 'deploys of release-train repos go only through hopper train depart (kamal deploy).' 'a deploy text is found in any quoting'
  stricter plain "tmux new-window 'hopper train start o/app'" "$OWNER" 'tmux commands that start a program are checked'
  stricter plain "tmux -L x send-keys 'hopper train start o/app'" "$OWNER" 'tmux options before the command are skipped'
  stricter app 'cd ../solo && true & git push origin main' "$PUSH (unknown repo)." 'a cd in the background changes no folder here'
}

case_stricter_unknown() {
  world
  stricter app '$CMD push origin main' "the release-train guard can't tell which program this runs; write its name out." 'an unknown program in a suspect command'
  stricter plain '"$HOPPER" train start o/app' "$OWNER" 'a quoted unknown program is checked as each that the rules know'
  stricter plain 'hopper train "$WHAT" o/app' "the release-train guard can't tell which hopper train command this is; write it out." 'an unknown hopper train command'
  stricter app 'git "$WHAT" origin main' "the release-train guard can't tell what this git command does; write it out." 'an unknown git command'
  stricter app 'gh "$WHAT" 5' "the release-train guard can't tell what this gh command does; write it out." 'an unknown gh command'
  stricter feature 'git push origin "$B"' "$PUSH (o/app)." 'an unknown branch may be the default one'
  stricter app 'bash -c "$CMD" # push' "the release-train guard can't tell which commands this runs; write them out." 'unknown text for a shell'
  : >"$STATE/o/app/enabled"
  stricter app 'git push origin main' "the release-train guard couldn't check this command; ask the owner." 'an empty enabled file no longer means that nothing is enabled'
}

case_stricter_gh_and_git() {
  world
  stricter solo 'gh pr merge 5 -R github.com/o/app' "$MERGE (o/app)." 'a host before the repo'
  stricter solo 'gh pr merge 5 -R=o/app' "$MERGE (o/app)." 'every form of -R'
  stricter solo 'gh pr merge 5 -dR o/app' "$MERGE (o/app)." 'every form of -R'
  stricter app 'gh pr merge 5 -b https://github.com/o/solo/pull/1' "$MERGE (o/app)." 'a URL in the body is not the target'
  stricter solo 'gh api -X PUT https://api.github.com/repos/o/app/pulls/5/merge' "$MERGE (o/app)." 'whole API addresses'
  stricter solo 'export GH_REPO=o/app && gh pr merge 5' "$MERGE (unknown repo)." 'GH_REPO set earlier in the command'
  stricter app 'gh api graphql -F query=@merge.graphql' "the release-train guard can't read this GraphQL query; write it out in the command." 'a query in a file'
  stricter feature 'git push --mirr' "$PUSH (o/app)." 'shortened options'
  stricter solo 'git push --repo=https://github.com/o/solo.git ../app main' "$PUSH (unknown repo)." 'the remote among the arguments wins over --repo'
  stricter feature 'git push origin HEAD:heads/main' "$PUSH (o/app)." 'git completes heads/main'
  stricter solo 'git push git@github-work:o/app.git main' "$PUSH (o/app)." "ssh's settings can give GitHub another name"
  stricter solo 'git -c remote.origin.url=https://github.com/o/app push origin main' "$PUSH (unknown repo)." 'settings that change the remote'
  stricter app 'git send-pack origin main' "$PUSH (o/app)." 'the other commands that push'
  stricter app 'git subtree push --prefix docs origin main' "$PUSH (o/app)." 'the other commands that push'
  stricter app "git rebase --exec 'git push origin main' HEAD~2" "$PUSH (o/app)." 'commands that git runs'
  stricter solo "git submodule foreach 'git push origin main'" "$PUSH (unknown repo)." 'commands that git runs'
}

case_stricter_shell_options() {
  world
  local say="$PUSH (o/app)."
  stricter app "bash -euo pipefail -c 'git push origin main'" "$say" "the value of -o isn't a script"
  stricter app "bash --rcfile x -c 'git push origin main'" "$say" "the value of --rcfile isn't a script"
  stricter app "bash -c -- 'git push origin main'" "$say" 'the text of -c comes after all options'
  stricter app "fish --command='git push origin main'" "$say" "fish's long options"
  stricter app "su --command='git push origin main' bob" "$say" "su's long options"
  stricter app "trap 'git push origin main' EXIT" "$say" 'what trap runs later'
  stricter app "eval -- 'git push origin main'" "$say" 'the -- before the text'
}

case_stricter_changed_before() {
  world
  stricter feature 'git checkout main && git merge feature && git push' "$PUSH (o/app)." 'the branch that will be checked out by then'
  stricter solo 'git remote set-url origin git@github.com:o/app.git && git push origin main' "$PUSH (unknown repo)." 'a remote that the command changes'
  stricter feature 'x=$(git switch main) && git push origin HEAD' "$PUSH (o/app)." 'a $(...) runs first'
  stricter app $'sudo -i <<\'EOF\'\ngit push origin main\nEOF' "$PUSH (unknown repo)." 'a shell that sudo starts'
}

case_stricter_files() {
  world
  stricter plain "cat $XDG_STATE_HOME/hopper/t*/stop-all" "$TRAINS" 'patterns that reach the folder'
  stricter plain "rm -rf $HOME/{x,state}/hopper/trains" "$TRAINS" 'braces that reach the folder'
  stricter plain "tool --out=$STATE/x" "$TRAINS" 'a path after --flag='
  stricter plain "rex-pair wait r > $RECORDS/a.json" "$RECORD" 'the shell writes here, not rex-pair'
}

case_stricter_addresses() {
  world
  local say="$PUSH (o/app)."
  git -C "$HOME/feature" remote add app.git git@github.com:o/app.git
  git -C "$HOME/solo" config url.https://github.com/o/app.git.pushInsteadOf https://github.com/o/solo.git
  git -C "$HOME/app" config alias.p push
  stricter feature 'git push app.git main' "$say" 'a remote whose name looks like an address'
  stricter solo 'git push https://github.com/o/solo.git main' "$say" 'an address that git rewrites'
  stricter app 'git p origin main' "$say" 'an alias that is set already'
  check feature 'git push app.git feature'
  check app 'git push https://github.com/o/solo.git main'
  check feature 'git push origin HEAD:main -vodeploy'
  check app 'git p origin feature'
}

case_stricter_gh_branches() {
  world
  local say="changes to a release-train repo's default branch go only through hopper train depart (o/app)."
  stricter app 'gh api -X PATCH repos/o/app/git/refs/heads/{branch} -f sha=a' "$say" 'gh fills in the branch'
  stricter app 'gh api -X PUT repos/o/app/contents/x -F branch={branch}' "$say" 'gh fills in the branch'
  stricter plain 'gh repo sync o/app' "$say" 'it updates the default branch of a fork'
  stricter plain 'gh api repos/o/app/merge-upstream -f branch=main' "$say" 'the same through the API'
  stricter solo 'gh api -X PUT repositories/12/pulls/5/merge' "$MERGE (unknown repo)." 'a repo by its number'
  stricter app 'gh pr merge 5 -sb https://github.com/o/solo/pull/1' "$MERGE (o/app)." 'a URL in the body is not the target'
  check app 'gh repo sync'
  check plain 'gh api repos/o/app/merge-upstream -f branch=feature'
}

case_stricter_workflows() {
  world
  printf 'gh workflow run pages.yml -R o/app -f\n' >>"$STATE/o/app/block"
  local say='deploys of release-train repos go only through hopper train depart (gh workflow run pages.yml -R o/app -f).'
  check plain 'gh workflow run pages.yml -R o/app -f sha=a'
  stricter plain 'gh workflow run pages.yml --repo o/app -f sha=a' "$say" 'the same workflow, written another way'
  stricter app 'gh workflow run -f sha=a pages.yml' "$say" 'the same workflow, written another way'
  stricter plain 'gh api repos/o/app/actions/workflows/pages.yml/dispatches -f ref=main' "$say" 'the same workflow through the API'
  stricter app 'gh workflow run Pages' "the release-train guard can't tell which workflow this starts; name its file, such as ci.yml." 'a title may be that of the workflow that deploys'
  check app 'gh workflow run ci.yml'
  check solo 'gh workflow run pages.yml'
}

case_stricter_links() {
  world
  ln -s "$STATE/o/app/enabled" "$HOME/plain/link"
  ln -s "$STATE/o/app/stop" "$HOME/plain/gone"
  : >"$RECORDS/r.json"
  ln -s "$RECORDS/r.json" "$HOME/plain/rec"
  stricter plain 'echo x > ./link' "$TRAINS" 'a link to a protected file'
  stricter plain 'echo x > link' "$TRAINS" 'a link to a protected file, named without a /'
  stricter plain 'echo x > gone' "$TRAINS" 'a link to a protected file that is not there yet'
  stricter plain 'echo x > rec' "$RECORD" 'a link to a record'
  stricter plain "unlink $RECORDS/r.json" "$RECORD" 'more programs that change files are known'
  file Write "$HOME/plain/rec"
  differs code 0 2 'a link to a record'
  differs stderr '' "hopper: $RECORD" 'a link to a record'
  check plain 'cat rec'
  rm "$HOME/plain/link" "$HOME/plain/gone" "$HOME/plain/rec" # same-output compares what is left
}

# The gaps that #263 closes.
case_stricter_gaps() {
  world
  local fake="$HOME/gh"
  mkdir -p "$STATE/o/web"
  ln -s "$STATE/o/app/enabled" "$HOME/plain/link"
  ln -s "$STATE/o/web" "$HOME/plain/project"
  git -C "$HOME/solo" config url.https://github.com/o/app.git.pushInsteadOf https://github.com/o/solo.git
  stricter solo 'url=https://github.com/o/app/pull/5 && gh pr merge "$url"' "$MERGE (o/app)." 'a pull request in a variable that the command sets'
  stricter solo 'gh pr merge "$N"' "the release-train guard can't tell which repo this pull request is in; write its number out, or a variable with a # and quotes, such as \"#\$N\"." 'a pull request in an unknown variable'
  check solo 'N=5 && gh pr merge "$N"'
  check solo 'gh pr merge "#$N"'
  stricter solo 'git status; git push https://github.com/o/solo.git main' "$PUSH (o/app)." "the folder's git settings after a ;"
  stricter plain 'date; echo x > ./link' "$TRAINS" 'a link after a ;'
  stricter plain 'echo x > project/../app/enabled' "$TRAINS" 'a .. after a link'
  printf 'gh workflow run pages.yml -R o/app -f\n' >>"$STATE/o/app/block"
  printf '#!/bin/bash\ncase "$2" in */5) echo .github/workflows/pages.yml ;; */7) echo .github/workflows/ci.yml ;; *) exit 1 ;; esac\n' >"$fake"
  chmod +x "$fake"
  export HOPPER_GH="$fake"
  stricter app 'gh run rerun 5' 'deploys of release-train repos go only through hopper train depart (gh workflow run pages.yml -R o/app -f).' 'running a deploy again'
  stricter app 'gh run rerun 6' "the release-train guard can't tell which workflow this run belongs to; give the run's number and -R OWNER/REPO, or ask the owner." 'a run that can not be told'
  check app 'gh run rerun 7 --failed'
  check solo 'gh run rerun 5'
  rm "$HOME/plain/link" "$HOME/plain/project"
}

# What the parser proves safe.
case_looser() {
  world
  looser feature 'git push origin feature # not main' 'a comment is no argument'
  looser solo $'# the solo repo\ngit push origin main' 'after a comment the first command is still the first, in the known folder'
  looser plain "ls $RECORDS 2>/dev/null" '/dev/null is no record'
  looser plain "cat $RECORDS/a 2>&1" 'another descriptor is no file'
  looser plain $'echo `cat <<\'EOF\'\npush it\'s\nEOF`' 'the old reader gave up on a quote in a here-document in backquotes'
}
