#!/usr/bin/env bats
# Each test edits its own copy of SETTINGS and CARS, and the HEAD_ variables come from setup.
# shellcheck disable=SC2030,SC2031,SC2154
# hopper train assemble / depart / next and friends. A real bare origin with three car
# branches, a checkout of it, the mock gh (with scripts that merge into the bare origin for
# real), a fake deploy command and a fake curl serving the "site".

load '../helpers'
bats_require_minimum_version 1.5.0

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() {
  use_temp_home
  use_mock_gh
  write_config owner=o project=1 "checkout.o/app=$HOME/git/app"
  export XDG_STATE_HOME="$HOME/state"
  export REX_PAIR_PLANS="$HOME/plans"
  export HOPPER_POLL_SECONDS=0
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  unset GIT_SSH_COMMAND
  STATE="$XDG_STATE_HOME/hopper/trains"
  mkdir -p "$STATE/o/app" "$HOME/bin" "$HOME/site" "$HOME/prs" "$HOME/ci"
  printf 'main\n' >"$STATE/o/app/enabled"
  printf 'bin/deploy\n' >"$STATE/o/app/block"
  export PATH="$HOME/bin:$PATH"
  fakes
  mkgit
  SETTINGS="$(jq -c --arg d "$HOME/bin/deploy" '
    .windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]
    | .windows.blackouts = []
    | .tests = [["true"]]
    | .ci.required = ["test"]
    | .deploy.command = [$d, "{sha}"]
    | .deploy.verify = {version_url: "https://app.test/version", health_url: "https://app.test/health",
                        pages: ["https://app.test/"]}
    | .trains.review = false
    | del(.post_deploy)' "$EXAMPLE")"
  settings '.'
  CARS='[]'
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In review"},
    {"id": "I2", "ref": "o/app#2", "status": "In review"},
    {"id": "I3", "ref": "o/app#3", "status": "In review"},
    {"id": "I4", "ref": "o/app#4", "status": "In review"}]'
  answer issue-view '{"number": 1, "title": "t", "state": "OPEN", "comments": [], "body": ""}'
}

settings() { # JQ-EDIT on the test settings
  answer api-rest "$(jq -c "$1" <<<"$SETTINGS")"
}

# The fake deploy (writes the SHA as the site's version), curl (serves the site) and the
# mock gh scripts (PRs merge into the bare origin for real).
fakes() {
  cat >"$HOME/bin/deploy" <<'EOF'
#!/bin/bash
[ ! -f "$HOME/site/deploy-broken" ] || exit 1
printf '%s\n' "$1" >"$HOME/site/version"
printf '%s\n' "$1" >>"$HOME/site/deploys"
git rev-parse HEAD >>"$HOME/site/trees"
EOF
  cat >"$HOME/bin/curl" <<'EOF'
#!/bin/bash
url="" w=""
while [ $# -gt 0 ]; do
  case "$1" in
    -w | -o | --max-time) [ "$1" != -w ] || w="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
code=200 body=page
case "$url" in
  */version) body="$(cat "$HOME/site/version" 2>/dev/null)" ;;
  */health) code="$(cat "$HOME/site/health" 2>/dev/null || echo 200)"; body=ok ;;
esac
if [ -n "$w" ]; then printf '%s' "$code"; exit 0; fi
case "$code" in 2*) printf '%s' "$body" ;; *) exit 22 ;; esac
EOF
  chmod +x "$HOME/bin/deploy" "$HOME/bin/curl"
  cat >"$MOCK_GH_DIR/pr-create.sh" <<'EOF'
head=""
while [ $# -gt 0 ]; do case "$1" in --head) head="$2"; shift 2 ;; *) shift ;; esac; done
case "$head" in release/*) n=900 ;; *) n=901 ;; esac
printf '%s\n' "$head" >"$HOME/prs/$n"
printf 'https://github.com/o/app/pull/%s\n' "$n"
EOF
  cat >"$MOCK_GH_DIR/pr-merge.sh" <<'EOF'
n="$3" want=""
while [ $# -gt 0 ]; do case "$1" in --match-head-commit) want="$2"; shift 2 ;; *) shift ;; esac; done
b="$(cat "$HOME/prs/$n")"
o="$HOME/origin.git" m="$HOME/merger"
[ "$(git -C "$o" rev-parse "refs/heads/$b")" = "$want" ] || { echo "head moved" >&2; exit 1; }
[ -d "$m" ] || git clone -q "$o" "$m"
git -C "$m" fetch -q origin
git -C "$m" checkout -q -B main origin/main
git -C "$m" merge -q --no-ff -m "Merge PR $n" "origin/$b" >/dev/null
git -C "$m" push -q origin main
git -C "$m" rev-parse HEAD >"$HOME/prs/$n.merged"
git -C "$o" rev-parse "refs/heads/$b" >"$HOME/prs/$n.head"
EOF
  cat >"$MOCK_GH_DIR/HopperPullState.sh" <<'EOF'
n=""
for a in "$@"; do case "$a" in number=*) n="${a#number=}" ;; esac; done
o="$HOME/origin.git"
if [ ! -f "$HOME/prs/$n" ]; then
  jq -n --argjson n "$n" '{data: {repository: {pullRequest: {number: $n, state: "OPEN",
    body: "Fixes it.\n\n## Verification steps\n- open the page for \($n)\n\n## Notes\nnone"}}}}'
  exit 0
fi
b="$(cat "$HOME/prs/$n")"
head="$(cat "$HOME/prs/$n.head" 2>/dev/null || git -C "$o" rev-parse "refs/heads/$b")"
merged="$(cat "$HOME/prs/$n.merged" 2>/dev/null)"
ci="$(cat "$HOME/ci/$n" 2>/dev/null || echo SUCCESS)"
[ ! -f "$HOME/ci/$n.hook" ] || bash "$HOME/ci/$n.hook"
jq -n --argjson n "$n" --arg h "$head" --arg m "$merged" --arg ci "$ci" '
  {data: {repository: {pullRequest: {number: $n, headRefOid: $h, body: "",
    state: (if $m == "" then "OPEN" else "MERGED" end),
    mergeCommit: (if $m == "" then null else {oid: $m} end),
    commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {nodes: [
      if $ci == "PENDING" then {__typename: "CheckRun", name: "test", status: "IN_PROGRESS", conclusion: null}
      else {__typename: "CheckRun", name: "test", status: "COMPLETED", conclusion: $ci} end]}}}}]}}}}}'
EOF
  cat >"$MOCK_GH_DIR/HopperBranchHead.sh" <<'EOF'
jq -n --arg h "$(git -C "$HOME/origin.git" rev-parse main)" '{data: {repository: {ref: {target: {oid: $h}}}}}'
EOF
}

# A bare origin: main has a.txt and b.txt. car-a and car-c both change a.txt (they
# conflict); car-b changes b.txt; car-d adds d.txt.
mkgit() {
  local o="$HOME/origin.git" w="$HOME/seed"
  git init -q --bare -b main "$o"
  git init -q -b main "$w"
  printf 'a\n' >"$w/a.txt"
  printf 'b\n' >"$w/b.txt"
  git -C "$w" add -A
  git -C "$w" commit -q -m base
  BASE="$(git -C "$w" rev-parse HEAD)"
  git -C "$w" push -q "$o" main
  HEAD_car_a="$(branch "$w" car-a a.txt 'a from car-a')"
  HEAD_car_b="$(branch "$w" car-b b.txt 'b from car-b')"
  HEAD_car_c="$(branch "$w" car-c a.txt 'a from car-c')"
  HEAD_car_d="$(branch "$w" car-d d.txt 'd from car-d')"
  git clone -q "$o" "$HOME/git/app"
  git -C "$HOME/git/app" remote set-url origin git@github.com:o/app.git
  git -C "$HOME/git/app" config url."$o".insteadOf git@github.com:o/app.git
}

branch() { # SEED NAME FILE TEXT -> pushes a branch to origin, prints its head
  git -C "$1" switch -q -c "$2" main
  printf '%s\n' "$4" >"$1/$3"
  git -C "$1" add -A
  git -C "$1" commit -q -m "$2"
  git -C "$1" push -q "$HOME/origin.git" "$2"
  git -C "$1" rev-parse HEAD
}

review() { # ID HEAD
  local d="$REX_PAIR_PLANS/rex-pair-reviews/abc/runs/$1"
  mkdir -p "$d"
  jq -n --arg r "$HOME/git/app" '{plan: "p.md", repo: $r}' >"$d/run.json"
  jq -n '{round: 1, outcome: "ok", verdict: "SHIP", plan_sha: "P1"}' >"$d/round-1.status.json"
  printf '# Plan for %s\n\nChange a line.\n' "$1" >"$d/round-1.plan.md"
  jq -n --arg h "$2" --arg b "$BASE" \
    '{round: 1, kind: "diff", outcome: "ok", verdict: "SHIP", head: $h, dirty: false, base_commit: $b, plan_sha: "P1"}' \
    >"$d/diff-1.status.json"
}

# Car PR NUMBER for issue ITEM on BRANCH, reviewed, CI green, touching FILE.
car() { # NUMBER ITEM BRANCH HEAD FILE
  review "hopper-app-$2" "$4"
  CARS="$(jq -c --argjson n "$1" --argjson i "$2" --arg h "$4" --arg b "$3" --arg f "$5" '. + [{
    number: $n, title: "PR \($n)", url: "https://github.com/o/app/pull/\($n)",
    isDraft: false, mergeable: "MERGEABLE", headRefOid: $h, headRefName: $b, baseRefName: "main",
    isCrossRepository: false, body: "", author: {login: "o"}, labels: {nodes: []},
    closingIssuesReferences: {nodes: [{number: $i, body: "", repository: {nameWithOwner: "o/app"}}]},
    files: {totalCount: 1, nodes: [{path: $f, changeType: "MODIFIED"}]},
    commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {nodes: [
      {__typename: "CheckRun", name: "test", conclusion: "SUCCESS", status: "COMPLETED"}]}}}}]}
  }]' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
}

cars_ab() {
  car 301 1 car-a "$HEAD_car_a" a.txt
  car 302 2 car-b "$HEAD_car_b" b.txt
}

# A hand merge: FILE gets TEXT in a new commit on origin's main. Prints the commit.
main_gets() { # FILE TEXT
  local m="$HOME/merger"
  [ -d "$m" ] || git clone -q "$HOME/origin.git" "$m"
  git -C "$m" fetch -q origin
  git -C "$m" checkout -q -B main origin/main
  printf '%s\n' "$2" >"$m/$1"
  git -C "$m" add -A
  git -C "$m" commit -q -m "by hand: $1"
  git -C "$m" push -q origin main
  git -C "$m" rev-parse HEAD
}

# Time passes only when hopper sleeps: sleep N moves `date +%s` on by N seconds at once.
fake_clock() {
  export HOPPER_POLL_SECONDS=30
  echo 0 >"$HOME/slept"
  cat >"$HOME/bin/sleep" <<'EOF'
#!/bin/bash
echo $(($(cat "$HOME/slept") + $1)) >"$HOME/slept"
EOF
  cat >"$HOME/bin/date" <<'EOF'
#!/bin/bash
[ "$*" = +%s ] || exec /bin/date "$@"
echo $(($(/bin/date +%s) + $(cat "$HOME/slept")))
EOF
  chmod +x "$HOME/bin/sleep" "$HOME/bin/date"
}

# A deploy that steps aside, as golfmajors' does, when main has moved past its commit. The
# first time it runs, someone merges by hand. EXIT is its exit code when it steps aside.
superseded_deploy() { # EXIT
  export -f main_gets
  cat >"$HOME/bin/deploy" <<EOF
#!/bin/bash
[ -f "\$HOME/hand" ] || main_gets post.sh 'echo "\$(git rev-parse HEAD) \$1" >"\$HOME/posted"' >"\$HOME/hand"
echo "\$1" >>"\$HOME/site/tried"
[ "\$(git -C "\$HOME/origin.git" rev-parse main)" = "\$1" ] || { echo superseded; exit $1; }
echo "\$1" >"\$HOME/site/version"
EOF
}

# The variables of every call to a GraphQL operation, one line per call (see edit.bats).
writes() { # OP
  awk -v op="arg=query=$1" '
    /^--- call/ { if (on) print line; on = 0; line = ""; next }
    $0 == op { on = 1; next }
    on && /^arg=(item|field|option|number|after|content)=/ {
      sub(/^arg=/, ""); line = line (line == "" ? "" : " ") $0 }
    END { if (on) print line }' "$MOCK_GH_LOG"
}

# Edit the car PR NUMBER's GitHub data with JQ.
edit_car() { # NUMBER JQ
  CARS="$(jq -c --argjson n "$1" "(.[] | select(.number == \$n)) |= ($2)" <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
}

train_id() { find "$STATE/o/app/runs" -mindepth 1 -maxdepth 1 -exec basename {} \; | sort | tail -n 1; }
state() { cat "$STATE/o/app/runs/$(train_id)/state.json"; }
events() { cat "$XDG_STATE_HOME/hopper/events.jsonl"; }
kinds() { jq -r .kind "$XDG_STATE_HOME/hopper/events.jsonl" | paste -sd, -; }

assemble() { run --separate-stderr "$HOPPER" train assemble o/app; }
depart() { run --separate-stderr "$HOPPER" train depart o/app; }

# ---- assemble --------------------------------------------------------------------------

@test "assemble: two clean cars make a tested release branch and its PR" {
  cars_ab
  assemble
  assert_success
  assert_equal "$(jq -c '[.release_pr, .cars, .bumped]' <<<"$output")" '[900,["o/app#301","o/app#302"],[]]'
  local id
  id="$(train_id)"
  [[ "$id" =~ ^[0-9]{8}-1$ ]] || false
  assert_equal "$(state | jq -c '[.status, .phase, .base, .release.pr, (.cars | map(.head_branch))]')" \
    "[\"open\",\"assembled\",\"$BASE\",900,[\"car-a\",\"car-b\"]]"
  # The release branch on origin holds both cars, merged onto main.
  local rb
  rb="$(state | jq -r .release.branch)"
  [[ "$rb" == release/????-??-??-1 ]] || false
  git -C "$HOME/origin.git" merge-base --is-ancestor "$HEAD_car_a" "$rb"
  git -C "$HOME/origin.git" merge-base --is-ancestor "$HEAD_car_b" "$rb"
  assert_equal "$(state | jq -r .release.head)" "$(git -C "$HOME/origin.git" rev-parse "$rb")"
  grep -qx 'arg=--base' "$MOCK_GH_LOG"
  grep -qx "arg=Train $id" "$MOCK_GH_LOG"
  assert_equal "$(kinds)" assembled
  [ -d "$HOME/git/app-train" ] || false
}

@test "assemble: a car that conflicts with the default branch is bumped back to its lane; the rest go" {
  cars_ab
  car 303 3 car-c "$HEAD_car_c" b.txt
  main_gets a.txt 'a from main' # conflicts with car-a and car-c; GitHub hasn't noticed yet
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, (.bumped | map(.pr)), .left_out]' <<<"$output")" \
    '[["o/app#302"],["o/app#301","o/app#303"],[]]'
  # Comment (merge main in, never rebase), Todo, first in the queue, event.
  grep -q '^arg=Train bump: ' "$MOCK_GH_LOG"
  grep -q 'o/app#301 conflicts with the default branch in a.txt' "$MOCK_GH_LOG" # nothing merged yet
  grep -q 'o/app#303 conflicts with the default branch in a.txt' "$MOCK_GH_LOG" # after car-b
  grep -q 'merge it in; never rebase or force-push' "$MOCK_GH_LOG"
  grep -qx 'arg=option=o_todo' "$MOCK_GH_LOG"
  grep -qx 'arg=item=I3' "$MOCK_GH_LOG"
  grep -qx 'arg=number=1' "$MOCK_GH_LOG"
  assert_equal "$(kinds)" bumped,bumped,assembled
  assert_equal "$(jq -r 'select(.kind == "bumped") | .ref' "$XDG_STATE_HOME/hopper/events.jsonl" | paste -sd, -)" o/app#1,o/app#3
}

@test "assemble: when the tests fail, the last car is dropped and bumped, and the rest rebuilt" {
  cars_ab
  # The tests fail whenever b.txt was changed (car-b is in the train). Two commands, in order.
  SETTINGS="$(jq -c '.tests = [["true"], ["grep", "-qx", "b", "b.txt"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, (.bumped | map(.pr))]' <<<"$output")" '[["o/app#301"],["o/app#302"]]'
  grep -q 'tests failed with o/app#302 added to o/app#301' "$MOCK_GH_LOG"
  run ! git -C "$HOME/origin.git" merge-base --is-ancestor "$HEAD_car_b" "$(state | jq -r .release.branch)"
}

@test "assemble: --skip leaves cars out; an open train refuses another" {
  cars_ab
  run --separate-stderr "$HOPPER" train assemble o/app --skip 301
  assert_success
  assert_equal "$(jq -c .cars <<<"$output")" '["o/app#302"]'
  assemble
  assert_failure 1
  [[ "$stderr" == *"train $(train_id) of o/app is still open; depart or abandon it first"* ]] || false
  run "$HOPPER" train assemble o/app --skip x
  assert_failure 2
}

@test "assemble: a refused gate changes nothing" {
  cars_ab
  "$HOPPER" train stop o/app --reason "db work"
  assemble
  assert_failure 1
  [[ "$stderr" == *"o/app can't depart: stopped: db work"* ]] || false
  run ! grep -q '^arg=create$' "$MOCK_GH_LOG"
  [ ! -d "$STATE/o/app/runs" ] || [ -z "$(ls "$STATE/o/app/runs")" ] || false
}

@test "assemble: with trains.review, a plan for rex-pair names the cars, files and overlaps" {
  cars_ab
  SETTINGS="$(jq -c '.trains.review = true' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  local plan id rid
  plan="$(jq -r .plan <<<"$output")"
  id="$(train_id)"
  rid="$(jq -r .review_id <<<"$output")"
  assert_equal "$rid" "train-o-app-$id"
  assert_equal "$plan" "$REX_PAIR_PLANS/train-o-app-$id.md"
  grep -q '^- o/app#301 (issue, item o/app#1): PR 301' "$plan"
  grep -q '^- o/app#302: b.txt' "$plan"
  grep -q '^None by file.' "$plan"
  grep -q '^#### Plan for hopper-app-1' "$plan"
}

# ---- depart ----------------------------------------------------------------------------

@test "depart: merges, deploys, verifies and ships every car" {
  cars_ab
  assemble
  assert_success
  depart
  assert_success
  local m
  m="$(cat "$HOME/prs/900.merged")"
  assert_equal "$(git -C "$HOME/origin.git" rev-parse main)" "$m"
  assert_equal "$(cat "$HOME/site/version")" "$m"
  assert_equal "$(cat "$HOME/site/trees")" "$m" # run from a checkout of the merge (audit 1)
  assert_equal "$(state | jq -c '[.status, .merge, .before, .deployed, .verified]')" "[\"shipped\",\"$m\",\"$BASE\",true,true]"
  # Each car's item is shipped with the merge commit; the car and release branches are gone.
  assert_equal "$(grep -c "^arg=Shipped in $m.$" "$MOCK_GH_LOG")" 2
  run ! git -C "$HOME/origin.git" rev-parse -q --verify refs/heads/car-a
  run ! git -C "$HOME/origin.git" rev-parse -q --verify "refs/heads/$(state | jq -r .release.branch)"
  assert_equal "$(kinds)" assembled,merging,shipped
  run "$HOPPER" train report o/app
  assert_success
  assert_line "# Train $(train_id) of o/app: shipped"
  assert_line '- open the page for 301'
  refute_line 'none'
}

@test "depart: a merged train that was interrupted resumes at deploy, without merging again" {
  cars_ab
  assemble
  # The merge happened, then the process died before it was recorded.
  bash "$MOCK_GH_DIR/pr-merge.sh" pr merge 900 -R o/app --merge --match-head-commit "$(state | jq -r .release.head)"
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.phase = "merge"' "$f" >"$f.x" && mv "$f.x" "$f"
  depart
  assert_success
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
  assert_equal "$(state | jq -r .status)" shipped
}

@test "depart: a car whose head moved abandons the train" {
  cars_ab
  assemble
  CARS="$(jq -c '(.[] | select(.number == 302) | .headRefOid) = "1111111111111111111111111111111111111111"' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  depart
  assert_failure 1
  [[ "$stderr" == *"abandoned: o/app#302 "* ]] || false
  assert_equal "$(state | jq -r .status)" abandoned
  grep -qx 'arg=close' "$MOCK_GH_LOG"
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
}

@test "depart: a train with no review yet waits, open" {
  cars_ab
  SETTINGS="$(jq -c '.trains.review = true' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_failure 1
  [[ "$stderr" == *"review train $(train_id) first"* ]] || false
  assert_equal "$(state | jq -r .status)" open
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
}

@test "depart: a reviewed train departs" {
  cars_ab
  SETTINGS="$(jq -c '.trains.review = true' <<<"$SETTINGS")"
  settings '.'
  assemble
  local rid head d
  rid="$(state | jq -r .review_id)"
  head="$(state | jq -r .release.head)"
  d="$REX_PAIR_PLANS/rex-pair-reviews/t/runs/$rid"
  mkdir -p "$d"
  jq -n --arg r "$HOME/git/app-train" '{plan: "p.md", repo: $r}' >"$d/run.json"
  jq -n '{outcome: "ok", verdict: "SHIP", plan_sha: "T"}' >"$d/round-1.status.json"
  jq -n --arg h "$head" --arg b "$BASE" '{outcome: "ok", verdict: "SHIP", head: $h, dirty: false, base_commit: $b, plan_sha: "T"}' \
    >"$d/diff-1.status.json"
  depart
  assert_success
  assert_equal "$(state | jq -r .status)" shipped
}

@test "depart: CI failure abandons the train; a car in two failed trains is bumped" {
  cars_ab
  assemble
  echo FAILURE >"$HOME/ci/900"
  depart
  assert_failure 1
  [[ "$stderr" == *"abandoned: CI test failure"* ]] || false
  assert_equal "$(state | jq -r .status)" abandoned
  assert_equal "$(cat "$STATE/o/app/failures" | sort | paste -sd, -)" 'o/app#301 1,o/app#302 1'
  run ! grep -q '^arg=Train bump' "$MOCK_GH_LOG"
  rm -f "$HOME/prs/900"
  assemble
  assert_success
  depart
  assert_failure 1
  assert_equal "$(grep -c '^arg=Train bump' "$MOCK_GH_LOG")" 2
  [ ! -s "$STATE/o/app/failures" ] || false
}

@test "depart: a spent budget or a closed window refuses, and the train stays open" {
  cars_ab
  assemble
  "$HOPPER" train check o/app >/dev/null || true
  run "$HOPPER" train budget o/app 0
  assert_success
  depart
  assert_failure 1
  [[ "$stderr" == *"today's budget of 0 trains is spent. It stays open."* ]] || false
  assert_equal "$(state | jq -r .status)" open
  run ! grep -qx 'arg=close' "$MOCK_GH_LOG"
  run "$HOPPER" train budget o/app 99
  assert_failure 1
  [[ "$output" == *"can only go down"* ]] || false
  "$HOPPER" train budget o/app --clear
  settings '.windows.blackouts = [{"from": "2000-01-01T00:00", "to": "2999-01-01T00:00", "why": "test"}]'
  depart
  assert_failure 1
  [[ "$stderr" == *"the deploy window is closed"* ]] || false
  assert_equal "$(state | jq -r .status)" open
}

@test "depart: a stop while CI runs refuses the merge; the train stays open" {
  cars_ab
  assemble
  printf '%s\n' "\"$HOPPER\" train stop o/app --reason 'owner stop' >/dev/null" >"$HOME/ci/900.hook"
  depart
  assert_failure 1
  [[ "$stderr" == *"stopped: owner stop"* ]] || false
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
  assert_equal "$(state | jq -r '[.status, .phase] | join(" ")')" 'open gate'
  # A crash in ci with the repo now stopped: the gate runs again first.
  rm -f "$HOME/ci/900.hook"
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.phase = "ci"' "$f" >"$f.x" && mv "$f.x" "$f"
  depart
  assert_failure 1
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
}

@test "depart: a failed check rolls back, reverts, stops departures and sends the cars back" {
  cars_ab
  car 250 250 car-c "$HEAD_car_c" a.txt
  CARS="$(jq -c '(.[] | select(.number == 250)) |= (.author.login = "dependabot" | .title = "Bump x from 1.0 to 1.1" | .closingIssuesReferences.nodes = [])' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "In review"},
    {"id": "I2", "ref": "o/app#2", "status": "In review"},
    {"id": "P250", "ref": "o/app#250", "kind": "pr", "status": "In review"}]'
  review hopper-app-250 "$HEAD_car_c"
  run --separate-stderr "$HOPPER" train assemble o/app --skip 301
  assert_success
  echo 500 >"$HOME/site/health"
  depart
  assert_failure 1
  [[ "$stderr" == *"failed (verification failed: https://app.test/health answered 500) and was rolled back; revert PR #901 merged"* ]] || false
  # Stopped, rolled back to the commit before the train, the merge reverted on main.
  [ -f "$STATE/o/app/stop" ] || false
  local m
  m="$(cat "$HOME/prs/900.merged")"
  assert_equal "$(sed -n 2p "$HOME/site/deploys")" "$BASE"
  assert_equal "$(git -C "$HOME/origin.git" rev-parse main)" "$(cat "$HOME/prs/901.merged")"
  assert_equal "$(git -C "$HOME/origin.git" diff "$BASE" main --stat)" ''
  assert_equal "$(state | jq -r .status)" reverted
  # The issue car goes back to Todo; the Dependabot car is Done; both get the revert note.
  assert_equal "$(grep -c '^arg=Train revert: ' "$MOCK_GH_LOG")" 2
  grep -q "^arg=body=Train revert: \|^arg=Train revert: " "$MOCK_GH_LOG"
  grep -qx 'arg=option=o_todo' "$MOCK_GH_LOG"
  grep -qx 'arg=option=o_done' "$MOCK_GH_LOG"
  assert_equal "$(kinds)" assembled,merging,stopped,reverted
  # next says stopped; a new depart has nothing open.
  run --separate-stderr "$HOPPER" train next o/app --json
  assert_success
  assert_equal "$(jq -r .action <<<"$output")" stopped
}

@test "depart: with no rollback, the revert is deployed to get back" {
  cars_ab
  cat >"$HOME/bin/deploy-head" <<'EOF'
#!/bin/bash
git rev-parse HEAD >"$HOME/site/version"
EOF
  chmod +x "$HOME/bin/deploy-head"
  SETTINGS="$(jq -c --arg d "$HOME/bin/deploy-head" '.deploy.command = [$d]' <<<"$SETTINGS")"
  settings '.'
  assemble
  echo 500 >"$HOME/site/health"
  depart
  assert_failure 1
  assert_equal "$(cat "$HOME/site/version")" "$(cat "$HOME/prs/901.merged")"
  assert_equal "$(state | jq -r .status)" reverted
}

@test "depart: when production can't be shown good again, it's revert-failed" {
  cars_ab
  SETTINGS="$(jq -c '.deploy.rollback = ["true", "{sha}"] | .deploy.timeout_minutes = 1' <<<"$SETTINGS")"
  settings '.'
  assemble
  echo 500 >"$HOME/site/health"
  echo FAILURE >"$HOME/ci/901"
  depart
  assert_failure 1
  [[ "$stderr" == *"could NOT be shown back on a good commit (revert PR #901)"* ]] || false
  assert_equal "$(state | jq -r .status)" revert-failed
  assert_equal "$(kinds)" assembled,merging,stopped,revert-failed
}

@test "depart: on_merge waits for the deploy workflow's run of the merge" {
  cars_ab
  SETTINGS="$(jq -c '.deploy.on_merge = "deploy.yml"' <<<"$SETTINGS")"
  settings '.'
  assemble
  # The workflow "deploys" when asked about its runs.
  cat >"$MOCK_GH_DIR/run-list.sh" <<'EOF'
cat "$HOME/prs/900.merged" >"$HOME/site/version"
echo '[{"databaseId": 1, "status": "completed", "conclusion": "success"}]'
EOF
  depart
  assert_success
  grep -qx 'arg=--workflow' "$MOCK_GH_LOG"
  grep -qx "arg=$(cat "$HOME/prs/900.merged")" "$MOCK_GH_LOG"
  [ ! -f "$HOME/site/deploys" ] || false
}

@test "depart: post_deploy commands run in order, with ~ expanded" {
  cars_ab
  SETTINGS="$(jq -c '.post_deploy = [["touch", "~/post1"], ["touch", "~/post2"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_success
  [ -f "$HOME/post1" ] && [ -f "$HOME/post2" ] || false
}

# ---- next, bump, abandon, status ------------------------------------------------------

# Sets NA to "action|reason"; $output keeps the JSON. Not in a subshell, so $output is kept.
next_action() {
  run --separate-stderr "$HOPPER" train next o/app --json
  assert_success
  NA="$(jq -r '"\(.action)|\(.reason)"' <<<"$output")"
}

@test "next: assemble, review, depart, done, and waits" {
  cars_ab
  next_action
  [[ "$NA" == "assemble|2 car(s) ready and the timer is due" ]] || false
  SETTINGS="$(jq -c '.trains.review = true' <<<"$SETTINGS")"
  settings '.'
  assemble
  next_action
  [[ "$NA" == "review|train $(train_id) needs its rex-pair review" ]] || false
  assert_equal "$(jq -r .review_id <<<"$output")" "train-o-app-$(train_id)"
  settings '.trains.review = false'
  SETTINGS="$(jq -c '.trains.review = false' <<<"$SETTINGS")"
  # The review decision comes from the train's own state, made at assembly.
  next_action
  [[ "$NA" == review* ]] || false
  "$HOPPER" train abandon o/app "$(train_id)"
  assemble
  next_action
  [[ "$NA" == "depart|train $(train_id) is assembled and reviewed" ]] || false
  # A merged train always departs, even when stopped and nothing is ready.
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.merge = "abc" | .phase = "deploy"' "$f" >"$f.x" && mv "$f.x" "$f"
  "$HOPPER" train stop o/app
  next_action
  [[ "$NA" == depart* ]] || false
}

@test "next: nothing ready with lanes working waits 30 minutes; nothing at all is done" {
  answer HopperCars '{"data": {"repository": {"defaultBranchRef": {"name": "main"}, "pullRequests": {"nodes": []}}}}'
  next_action
  [[ "$NA" == "wait|nothing ready yet; lanes are working" ]] || false
  local u now
  u="$(jq -r .until <<<"$output")"
  now="$(date +%s)"
  [ "$u" -ge $((now + 1790)) ] && [ "$u" -le $((now + 1810)) ] || false
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Done"}, {"id": "X", "ref": "o/web#1", "status": "Todo"}]'
  next_action
  [[ "$NA" == "done|"* ]] || false
}

@test "next: one car ready waits for the timer after a train today; a closed window waits for it" {
  car 301 1 car-a "$HEAD_car_a" a.txt
  mkdir -p "$STATE/o/app/runs/20000101-1"
  jq -n --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg d "$(TZ=America/New_York date +%Y-%m-%d)" \
    '{id: "20000101-1", status: "shipped", merged_at: $t, merged_day: $d}' >"$STATE/o/app/runs/20000101-1/state.json"
  next_action
  [[ "$NA" == "wait|1 car(s) ready; waiting for 5 or the timer" ]] || false
  settings '.windows.blackouts = [{"from": "2000-01-01T00:00", "to": "2999-01-01T00:00", "why": "test"}]'
  next_action
  [[ "$NA" == "wait|the deploy window is closed"* ]] || false
}

@test "bump: sends a car of a train back; a PR not in the train is refused" {
  cars_ab
  assemble
  run "$HOPPER" train bump o/app 999 --train "$(train_id)" --reason x
  assert_failure 1
  assert_output --partial "o/app#999 isn't a car of train"
  run "$HOPPER" train bump o/app 302 --train "$(train_id)" --reason "review HOLD: races with 301"
  assert_success
  grep -q '^arg=Train bump: .*' "$MOCK_GH_LOG"
  grep -q '^review HOLD: races with 301' "$MOCK_GH_LOG"
  assert_equal "$(state | jq -r '.bumped[0].pr')" o/app#302
}

@test "abandon: closes an open train; a merged one can't be abandoned" {
  cars_ab
  assemble
  local id
  id="$(train_id)"
  run "$HOPPER" train abandon o/app "$id"
  assert_success
  assert_equal "$(state | jq -r .status)" abandoned
  grep -qx 'arg=close' "$MOCK_GH_LOG"
  run "$HOPPER" train abandon o/app "$id"
  assert_failure 3
  rm -f "$HOME/prs/900"
  assemble
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.merge = "abc"' "$f" >"$f.x" && mv "$f.x" "$f"
  run "$HOPPER" train abandon o/app "$(train_id)"
  assert_failure 1
  assert_output --partial "only hopper train depart o/app can finish it"
}

@test "status: from local state only, without gh" {
  cars_ab
  assemble
  : >"$MOCK_GH_LOG"
  run --separate-stderr "$HOPPER" train status --all --json
  assert_success
  assert_equal "$(jq -c '.[0] | [.repo, .enabled, .ready, .open_train.phase, .today, .budget]' <<<"$output")" \
    '["o/app",true,2,"assembled",0,10]'
  [ ! -s "$MOCK_GH_LOG" ] || false
  run "$HOPPER" train status --all
  assert_output --partial "o/app: running, window open, 2 ready, train $(train_id) assembled, 0/10 today"
}

@test "status: the window is the one now, not the last check's; broken settings keep it closed" {
  cars_ab
  assemble
  local d="$STATE/o/app" open
  open="$(cat "$d/settings.json")"
  jq -c '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2099-01-01T00:00"}]' \
    <<<"$open" >"$d/settings.json"
  assert_equal "$(jq .window.open "$d/last-check.json")" true
  run "$HOPPER" train status o/app
  assert_output --partial "window closed"
  printf '%s\n' "$open" >"$d/settings.json"
  run "$HOPPER" train status o/app
  assert_output --partial "window open"
  printf '%s\n' '{"window": {"open": false, "reason": "settings not read"}, "settings_errors": ["bad"], "ready": 0, "cars": []}' \
    >"$d/last-check.json"
  run "$HOPPER" train status o/app
  assert_output --partial "window closed"
}

# ---- audit 1 regressions ---------------------------------------------------------------

@test "depart: a plain deploy command runs from the merge commit (audit 1)" {
  cars_ab
  cat >"$HOME/bin/deploy-head" <<'EOF'
#!/bin/bash
git rev-parse HEAD >"$HOME/site/version"
EOF
  chmod +x "$HOME/bin/deploy-head"
  SETTINGS="$(jq -c --arg d "$HOME/bin/deploy-head" '.deploy.command = [$d]' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_success
  assert_equal "$(cat "$HOME/site/version")" "$(cat "$HOME/prs/900.merged")"
}

@test "status: in a checkout, its repo from the origin remote, without gh (audit 1)" {
  cars_ab
  assemble
  : >"$MOCK_GH_LOG"
  mkdir -p "$STATE/o/web"
  printf 'main\n' >"$STATE/o/web/enabled" # so falling back to --all would show two
  cd "$HOME/git/app"
  run --separate-stderr "$HOPPER" train status --json
  assert_success
  assert_equal "$(jq -c 'map(.repo)' <<<"$output")" '["o/app"]'
  [ ! -s "$MOCK_GH_LOG" ] || false
}

@test "depart: a refused merge goes back before merge, so abandon works; next departs a train at merge (audit 1)" {
  cars_ab
  assemble
  printf 'echo "merge refused" >&2; exit 1\n' >"$MOCK_GH_DIR/pr-merge.sh"
  depart
  assert_failure 1
  [[ "$stderr" == *"GitHub refused to merge train"* ]] || false
  assert_equal "$(state | jq -r '[.status, .phase] | join(" ")')" 'open ci'
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.phase = "merge"' "$f" >"$f.x" && mv "$f.x" "$f"
  "$HOPPER" train stop o/app
  run --separate-stderr "$HOPPER" train next o/app --json
  assert_equal "$(jq -r .action <<<"$output")" depart
  jq '.phase = "ci"' "$f" >"$f.x" && mv "$f.x" "$f"
  run "$HOPPER" train abandon o/app "$(train_id)"
  assert_success
}

@test "depart: an interrupted deploy that finished isn't run again (audit 1)" {
  cars_ab
  assemble
  bash "$MOCK_GH_DIR/pr-merge.sh" pr merge 900 -R o/app --merge --match-head-commit "$(state | jq -r .release.head)"
  local f m
  m="$(cat "$HOME/prs/900.merged")"
  printf '%s\n' "$m" >"$HOME/site/version"
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq --arg m "$m" '.phase = "deploy" | .merge = $m | .before = .base' "$f" >"$f.x" && mv "$f.x" "$f"
  depart
  assert_success
  [ ! -f "$HOME/site/deploys" ] || false
  assert_equal "$(state | jq -r .status)" shipped
}

@test "depart: a revert PR merged before an interruption is used, not merged again (audit 1)" {
  cars_ab
  assemble
  echo 500 >"$HOME/site/health"
  depart
  assert_failure 1
  assert_equal "$(state | jq -r .status)" reverted
  # Resume from a state that lost the revert merge: it is read back from GitHub.
  local f
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.status = "open" | .reverting = true | .revert_merge = null' "$f" >"$f.x" && mv "$f.x" "$f"
  : >"$MOCK_GH_LOG"
  depart
  assert_failure 1
  run ! grep -qx 'arg=merge' "$MOCK_GH_LOG"
  assert_equal "$(state | jq -r '[.status, .revert_merge] | join(" ")')" "reverted $(cat "$HOME/prs/901.merged")"
}

# ---- cars whose CI failed (owner decision, 2026-12-11) ---------------------------------

@test "assemble: a car In review whose required CI failed is sent back to its lane" {
  cars_ab
  car 303 3 car-c "$HEAD_car_c" c.txt
  CARS="$(jq -c '(.[] | select(.number == 303) | .commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion) = "FAILURE"' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  run --separate-stderr "$HOPPER" train next o/app --json
  assert_equal "$(jq -r .action <<<"$output")" assemble
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, .ci_failed]' <<<"$output")" '[["o/app#301","o/app#302"],["o/app#303"]]'
  [[ "$stderr" == *"sent back to their lanes (CI failed): o/app#303"* ]] || false
  grep -q '^arg=Train bump: ci-[0-9]\{8\}$' "$MOCK_GH_LOG"
  grep -q "its required checks failed (test failure)" "$MOCK_GH_LOG"
  grep -qx 'arg=item=I3' "$MOCK_GH_LOG"
  assert_equal "$(jq -r 'select(.kind == "bumped") | .ref' "$XDG_STATE_HOME/hopper/events.jsonl")" o/app#3
}

@test "assemble: CI failures alone are bumped even with nothing ready; pending CI and drafts aren't" {
  car 301 1 car-a "$HEAD_car_a" a.txt
  car 302 2 car-b "$HEAD_car_b" b.txt
  car 303 3 car-c "$HEAD_car_c" c.txt
  CARS="$(jq -c '
    (.[] | select(.number == 301) | .commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0]) |= (.conclusion = "FAILURE")
    | (.[] | select(.number == 302) | .commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0]) |= (.conclusion = null | .status = "IN_PROGRESS")
    | (.[] | select(.number == 303)) |= (.isDraft = true | .commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion = "FAILURE")' <<<"$CARS")"
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  assemble
  assert_failure 3
  assert_equal "$(grep -c '^arg=Train bump: ci-' "$MOCK_GH_LOG")" 1
  grep -qx 'arg=item=I1' "$MOCK_GH_LOG"
  run ! grep -qx 'arg=item=I2' "$MOCK_GH_LOG"
  run ! grep -qx 'arg=item=I3' "$MOCK_GH_LOG"
}

# ---- PR 2: the release worktree and the status line ------------------------------------

@test "worktree: made beside the checkout, then reused; a dirty one is refused" {
  local wt
  wt="$(cd -P "$HOME/git" && pwd -P)/app-train"
  run "$HOPPER" train worktree o/app
  assert_success
  assert_output "$wt"
  git -C "$HOME/git/app-train" rev-parse --git-dir >/dev/null
  run "$HOPPER" train worktree o/app
  assert_success
  : >"$HOME/git/app-train/junk"
  run "$HOPPER" train worktree o/app
  assert_failure 1
  assert_output --partial "has uncommitted changes"
  rm "$HOME/git/app-train/junk"
  # assemble uses the same worktree.
  cars_ab
  assemble
  assert_success
  assert_equal "$(cd -P "$(jq -r .worktree <<<"$output")" && pwd -P)" "$wt"
}

@test "statusline: ready, next, last train, today and lane speed, from local state only" {
  statusline() { jq -nc --arg d "$1" '{workspace: {current_dir: $d}}' | "$HOPPER" train statusline; }
  run statusline "$HOME/git/app"
  assert_success
  assert_output 'trains o/app: ? ready'
  cars_ab
  run --separate-stderr "$HOPPER" train next o/app --json
  assemble
  depart
  assert_success
  local ev="$XDG_STATE_HOME/hopper/events.jsonl" t
  t="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  for r in o/app O/App o/app; do # an event's repo is matched without case (audit 4)
    jq -nc --arg t "$t" --arg r "$r" '{time: $t, kind: "in-review", repo: $r, ref: "o/app#9", text: "x"}' >>"$ev"
  done
  jq -nc '{time: "2000-01-01T00:00:00Z", kind: "in-review", repo: "o/app", ref: "o/app#8", text: "old"}' >>"$ev"
  : >"$MOCK_GH_LOG"
  run statusline "$HOME/git/app"
  assert_success
  [[ "$output" =~ ^trains\ o/app:\ 2\ ready\ ·\ last\ ✓\ [0-9]{2}:[0-9]{2}\ ·\ 1/10\ today\ ·\ lanes\ 0\.1/h$ ]] || false
  [ ! -s "$MOCK_GH_LOG" ] || false
  "$HOPPER" train stop o/app --reason x
  run statusline "$HOME/git/app"
  [[ "$output" == "trains o/app: STOPPED · "* ]] || false
  # Not an enabled repo, or not a repo: nothing.
  run statusline "$HOME"
  assert_success
  assert_output ''
}

@test "next: the decision is kept for the status line, with its time" {
  answer HopperCars '{"data": {"repository": {"defaultBranchRef": {"name": "main"}, "pullRequests": {"nodes": []}}}}'
  run --separate-stderr "$HOPPER" train next o/app --json
  assert_success
  run bash -c 'jq -nc --arg d "$1" "{workspace: {current_dir: \$d}}" | "$2" train statusline' _ "$HOME/git/app" "$HOPPER"
  [[ "$output" == *" · next "[0-9][0-9]:[0-9][0-9]* ]] || false
}

# ---- #29: verify, hand merges, filling, sending back ------------------------------------

@test "verify: a finished deploy whose version never shows fails after the grace, not the timeout (#29)" {
  cars_ab
  fake_clock
  # It deploys the rollback, but not the train.
  # shellcheck disable=SC2016 # the fake deploy's own variables
  printf '#!/bin/bash\n[ "$1" != "%s" ] || echo "$1" >"$HOME/site/version"\n' "$BASE" >"$HOME/bin/deploy"
  SETTINGS="$(jq -c '.deploy.timeout_minutes = 45' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_failure 1
  [[ "$stderr" == *"https://app.test/version didn't show $(head -c 7 "$HOME/prs/900.merged") within 3 minutes of the deploy finishing"* ]] || false
  assert_equal "$(state | jq -r .status)" reverted
  [ "$(cat "$HOME/slept")" -ge 180 ] && [ "$(cat "$HOME/slept")" -le 240 ] || false
}

@test "verify: grace_minutes sets the grace; a version that shows within it ships (#29)" {
  cars_ab
  fake_clock
  # The site shows the new version 8 minutes after the deploy command is done.
  cat >"$HOME/bin/deploy" <<'EOF'
#!/bin/bash
echo "$1" >"$HOME/site/next"
EOF
  mv "$HOME/bin/curl" "$HOME/bin/curl-now"
  cat >"$HOME/bin/curl" <<'EOF'
#!/bin/bash
[ "$(cat "$HOME/slept")" -lt 480 ] || cp "$HOME/site/next" "$HOME/site/version"
exec "$HOME/bin/curl-now" "$@"
EOF
  chmod +x "$HOME/bin/curl"
  SETTINGS="$(jq -c '.deploy.verify.grace_minutes = 10' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_success
}

@test "verify: a slow on_merge deploy has the whole timeout (#29)" {
  cars_ab
  fake_clock
  SETTINGS="$(jq -c '.deploy.on_merge = "deploy.yml" | .deploy.timeout_minutes = 45' <<<"$SETTINGS")"
  settings '.'
  assemble
  cat >"$MOCK_GH_DIR/run-list.sh" <<'EOF'
if [ "$(cat "$HOME/slept")" -lt 1200 ]; then
  echo '[{"databaseId": 1, "status": "in_progress", "conclusion": null}]'
else
  cat "$HOME/prs/900.merged" >"$HOME/site/version"
  echo '[{"databaseId": 1, "status": "completed", "conclusion": "success"}]'
fi
EOF
  depart
  assert_success
  [ "$(cat "$HOME/slept")" -ge 1200 ] || false
}

@test "depart: a hand merge that supersedes the deploy doesn't revert the train; post_deploy uses the live commit (#29)" {
  cars_ab
  superseded_deploy 1
  SETTINGS="$(jq -c '.post_deploy = [["bash", "post.sh", "{sha}"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  depart
  assert_success
  local m n
  m="$(cat "$HOME/prs/900.merged")"
  n="$(cat "$HOME/hand")"
  assert_equal "$(paste -sd, - <"$HOME/site/tried")" "$m,$n"
  assert_equal "$(state | jq -c '[.status, .merge, .live]')" "[\"shipped\",\"$m\",\"$n\"]"
  assert_equal "$(cat "$HOME/posted")" "$n $n"
  assert_equal "$(git -C "$HOME/origin.git" rev-parse main)" "$n" # no revert
  [ ! -f "$STATE/o/app/stop" ] || false
  run "$HOPPER" train report o/app
  assert_line "- Live commit: $n (newer, and contains the merge)"
}

@test "depart: a superseded deploy that exits 0 is followed to the newer head too (#29)" {
  cars_ab
  fake_clock
  superseded_deploy 0
  assemble
  depart
  assert_success
  assert_equal "$(state | jq -r .live)" "$(cat "$HOME/hand")"
}

# The train's commit goes live but unhealthy, its deploy fails, and someone has merged by hand.
# The newer commit's deploy works, and shows (healthy) a minute after it finished.
unhealthy_then_newer() {
  export -f main_gets
  cat >"$HOME/bin/deploy" <<'EOF'
#!/bin/bash
echo "$1" >>"$HOME/site/tried"
if [ -f "$HOME/hand" ]; then
  echo "$1" >"$HOME/site/next"
  echo $(($(cat "$HOME/slept") + 60)) >"$HOME/site/next-at"
  exit 0
fi
main_gets d.txt hand >"$HOME/hand"
echo "$1" >"$HOME/site/version"
echo 500 >"$HOME/site/health"
exit 1
EOF
  mv "$HOME/bin/curl" "$HOME/bin/curl-now"
  cat >"$HOME/bin/curl" <<'EOF'
#!/bin/bash
if [ -f "$HOME/site/next-at" ] && [ "$(cat "$HOME/slept")" -ge "$(cat "$HOME/site/next-at")" ]; then
  cp "$HOME/site/next" "$HOME/site/version"
  echo 200 >"$HOME/site/health"
fi
exec "$HOME/bin/curl-now" "$@"
EOF
  chmod +x "$HOME/bin/curl"
}

@test "depart: the newer head is what gets verified, not the superseded commit still live (audit 1, #29)" {
  cars_ab
  fake_clock
  unhealthy_then_newer
  assemble
  depart
  assert_success
  assert_equal "$(state | jq -r '[.status, .live] | join(" ")')" "shipped $(cat "$HOME/hand")"
  [ ! -f "$STATE/o/app/stop" ] || false
}

@test "depart: interrupted while deploying the newer head, it deploys that, whatever is live (audit 1, #29)" {
  cars_ab
  fake_clock
  unhealthy_then_newer
  assemble
  bash "$MOCK_GH_DIR/pr-merge.sh" pr merge 900 -R o/app --merge --match-head-commit "$(state | jq -r .release.head)"
  local f m n
  m="$(cat "$HOME/prs/900.merged")"
  "$HOME/bin/deploy" "$m" || true # the failed deploy of the merge, and the hand merge
  n="$(cat "$HOME/hand")"
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq --arg m "$m" --arg n "$n" '.phase = "deploy" | .merge = $m | .before = .base | .deploying = $n' "$f" >"$f.x" && mv "$f.x" "$f"
  depart
  assert_success
  assert_equal "$(paste -sd, - <"$HOME/site/tried")" "$m,$n"
  assert_equal "$(state | jq -r .live)" "$n"
}

@test "depart: with on_merge, a cancelled run is followed to the newer head's run (#29)" {
  cars_ab
  export -f main_gets
  SETTINGS="$(jq -c '.deploy.on_merge = "deploy.yml"' <<<"$SETTINGS")"
  settings '.'
  assemble
  cat >"$MOCK_GH_DIR/run-list.sh" <<'EOF'
[ -f "$HOME/hand" ] || main_gets d.txt hand >"$HOME/hand"
case "$*" in
  *"$(cat "$HOME/hand")"*) cp "$HOME/hand" "$HOME/site/version"; echo '[{"status": "completed", "conclusion": "success"}]' ;;
  *) echo '[{"status": "completed", "conclusion": "cancelled"}]' ;;
esac
EOF
  depart
  assert_success
  assert_equal "$(state | jq -r .live)" "$(cat "$HOME/hand")"
}

@test "depart: a live version newer than the merge is accepted only when it's on the default branch (#29)" {
  cars_ab
  export -f main_gets
  # The deploy works, and then the newer push's own deploy goes live, shown by a short SHA.
  cat >"$HOME/bin/deploy" <<'EOF'
#!/bin/bash
main_gets d.txt hand >"$HOME/hand"
printf '{"built": 20261211, "commit": "%s"}\n' "$(head -c 10 "$HOME/hand")" >"$HOME/site/version"
EOF
  assemble
  depart
  assert_success
  assert_equal "$(state | jq -r .live)" "$(cat "$HOME/hand")"
}

@test "depart: a live commit that contains the merge but isn't on the default branch fails (#29)" {
  cars_ab
  fake_clock
  cat >"$HOME/bin/deploy" <<EOF
#!/bin/bash
[ "\$1" != "$BASE" ] || { echo "\$1" >"\$HOME/site/version"; exit 0; }
git commit -q --allow-empty -m stray
git push -q "\$HOME/origin.git" HEAD:refs/heads/stray
git rev-parse HEAD >"\$HOME/site/version"
EOF
  assemble
  depart
  assert_failure 1
  [[ "$stderr" == *"verification failed: https://app.test/version didn't show"* ]] || false
  assert_equal "$(state | jq -r .status)" reverted
}

@test "depart: a failed deploy with the default branch unmoved still reverts (#29)" {
  cars_ab
  # shellcheck disable=SC2016 # the fake deploy's own variables
  printf '#!/bin/bash\n[ "$1" = "%s" ] || exit 1\necho "$1" >"$HOME/site/version"\n' "$BASE" >"$HOME/bin/deploy"
  assemble
  depart
  assert_failure 1
  [[ "$stderr" == *"failed (deploy failed: the deploy command failed (see the train log)) and was rolled back; revert PR #901 merged"* ]] || false
}

@test "depart: a post_deploy checkout that fails is recorded, and the train stays shipped (#29)" {
  cars_ab
  SETTINGS="$(jq -c '.post_deploy = [["touch", "~/post1"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  local f m
  depart
  assert_success
  rm "$HOME/post1"
  f="$STATE/o/app/runs/$(train_id)/state.json"
  jq '.status = "open" | .post_deployed = false | .live = "1111111111111111111111111111111111111111"' "$f" >"$f.x" && mv "$f.x" "$f"
  depart
  assert_success
  [ ! -f "$HOME/post1" ] || false
  assert_equal "$(state | jq -r .status)" shipped
  [[ "$(kinds)" == *post-deploy-failed,shipped ]] || false
}

@test "depart: a revert reopens the issues the merge closed (#29)" {
  cars_ab
  # Once the release PR is merged, GitHub has closed both issues.
  project_page '[{"id": "I1", "ref": "o/app#1", "status": "In review"},
    {"id": "I2", "ref": "o/app#2", "status": "In review"}]' >"$MOCK_GH_DIR/open.json"
  project_page '[{"id": "I1", "ref": "o/app#1", "status": "Done", "state": "CLOSED"},
    {"id": "I2", "ref": "o/app#2", "status": "Done", "state": "CLOSED"}]' >"$MOCK_GH_DIR/closed.json"
  cat >"$MOCK_GH_DIR/HopperProject.sh" <<'EOF'
if [ -f "$HOME/prs/900.merged" ]; then cat "$MOCK_GH_DIR/closed.json"; else cat "$MOCK_GH_DIR/open.json"; fi
EOF
  assemble
  echo 500 >"$HOME/site/health"
  : >"$MOCK_GH_LOG"
  depart
  assert_failure 1
  assert_equal "$(grep -A1 -x 'arg=reopen' "$MOCK_GH_LOG" | grep -v -e 'arg=reopen' -e '^--' | paste -sd, -)" 'arg=1,arg=2'
  assert_equal "$(writes HopperSetOption)" 'item=I1 field=F_ST option=o_todo
item=I2 field=F_ST option=o_todo'
}

@test "depart: a merging event goes out before the merge, once; the conductor's waiter sees it during the deploy (#29)" {
  cars_ab
  assemble
  local cursor
  cursor="$("$HOPPER" events --end)"
  # Nothing yet: the waiter times out, and prints where to go on from.
  run "$HOPPER" events --since "$cursor" --wait 1 --repo o/app --kind merging --json
  assert_failure 3
  cursor="$(jq -r .end <<<"$output")"
  # GitHub refuses the first merge.
  mv "$MOCK_GH_DIR/pr-merge.sh" "$MOCK_GH_DIR/merge-ok"
  printf 'exit 1\n' >"$MOCK_GH_DIR/pr-merge.sh"
  depart
  assert_failure 1
  mv "$MOCK_GH_DIR/merge-ok" "$MOCK_GH_DIR/pr-merge.sh"
  cat >"$HOME/bin/deploy" <<EOF
#!/bin/bash
"$HOPPER" events --since $cursor --wait 3600 --repo o/app --kind merging --json >"\$HOME/seen"
"$HOPPER" train status o/app >"\$HOME/status"
"$HOPPER" train status o/app --json >"\$HOME/status.json"
echo "\$1" >"\$HOME/site/version"
EOF
  depart
  assert_success
  assert_equal "$(jq -r '.events[].text' "$HOME/seen")" \
    "train $(train_id) is merging and deploying; don't merge by hand until it ships"
  assert_equal "$(kinds)" assembled,merging,shipped
  grep -q "train $(train_id) deploy: don't merge by hand now" "$HOME/status"
  assert_equal "$(jq -c '.[0].open_train.hold' "$HOME/status.json")" true
}

@test "status: don't merge by hand while a train merges, deploys, verifies or reverts, only then (#29)" {
  cars_ab
  assemble
  local f p
  f="$STATE/o/app/runs/$(train_id)/state.json"
  for p in merge deploy verify revert; do
    jq --arg p "$p" '.phase = $p' "$f" >"$f.x" && mv "$f.x" "$f"
    run "$HOPPER" train status o/app
    assert_output --partial "$p: don't merge by hand now"
  done
  for p in assembled gate review ci finish; do
    jq --arg p "$p" '.phase = $p' "$f" >"$f.x" && mv "$f.x" "$f"
    run "$HOPPER" train status o/app
    refute_output --partial "by hand"
    run "$HOPPER" train status o/app --json
    assert_equal "$(jq -c '.[0].open_train.hold' <<<"$output")" false
  done
}

@test "assemble: a car that conflicts only with a car of the train is left out, and the next one fills its place (#29)" {
  car 301 1 car-a "$HEAD_car_a" a.txt
  car 303 3 car-c "$HEAD_car_c" a.txt
  car 302 2 car-b "$HEAD_car_b" b.txt
  SETTINGS="$(jq -c '.trains.cars_per_train = 2' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, .bumped, .left_out]' <<<"$output")" \
    '[["o/app#301","o/app#302"],[],[{"pr":"o/app#303","reason":"conflicts with o/app#301 in a.txt; it waits for a later train"}]]'
  [[ "$stderr" == *"left out: o/app#303 conflicts with o/app#301 in a.txt"* ]] || false
  grep -q '^- o/app#303 conflicts with o/app#301' "$MOCK_GH_LOG" # in the release PR
  assert_equal "$(writes HopperSetOption)" ''
  assert_equal "$(kinds)" assembled
  depart
  assert_success
  # That train shipped, so now it conflicts with the default branch: bumped.
  CARS='[]'
  car 303 3 car-c "$HEAD_car_c" a.txt
  : >"$MOCK_GH_LOG"
  assemble
  assert_failure 3
  assert_equal "$(writes HopperSetOption)" 'item=I3 field=F_ST option=o_todo'
  grep -q 'o/app#303 conflicts with the default branch in a.txt' "$MOCK_GH_LOG"
}

@test "assemble: after failing tests the rest is proven, then the train is filled (#29)" {
  cars_ab
  car 304 4 car-d "$HEAD_car_d" d.txt
  cat >"$HOME/bin/try" <<'EOF'
#!/bin/bash
echo "$(cat a.txt b.txt d.txt 2>/dev/null | grep -o 'car-.' | paste -sd+ -)" >>"$HOME/tried"
! grep -q car-b b.txt
EOF
  chmod +x "$HOME/bin/try"
  SETTINGS="$(jq -c '.trains.cars_per_train = 2 | .tests = [["try"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, (.bumped | map(.pr))]' <<<"$output")" '[["o/app#301","o/app#304"],["o/app#302"]]'
  assert_equal "$(paste -sd, - <"$HOME/tried")" 'car-a+car-b,car-a,car-a+car-d'
}

@test "assemble: a bad first car doesn't get the cars that would fill the train bumped (#29)" {
  cars_ab
  car 304 4 car-d "$HEAD_car_d" d.txt
  SETTINGS="$(jq -c '.trains.cars_per_train = 2 | .tests = [["grep", "-qx", "a", "a.txt"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, (.bumped | map(.pr))]' <<<"$output")" '[["o/app#304"],["o/app#302","o/app#301"]]'
}

@test "assemble: a left-out car is tried again when the car it conflicts with is dropped (#29)" {
  car 301 1 car-a "$HEAD_car_a" a.txt
  car 303 3 car-c "$HEAD_car_c" a.txt
  SETTINGS="$(jq -c '.tests = [["grep", "-qvx", "a from car-a", "a.txt"]]' <<<"$SETTINGS")"
  settings '.'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, (.bumped | map(.pr)), .left_out]' <<<"$output")" '[["o/app#303"],["o/app#301"],[]]'
}

@test "assemble: a car GitHub says conflicts with the default branch is sent back once, even with nothing ready (#29)" {
  car 303 3 car-c "$HEAD_car_c" a.txt
  car 302 2 car-b "$HEAD_car_b" b.txt
  edit_car 303 '.mergeable = "CONFLICTING"'
  edit_car 302 '.mergeable = "UNKNOWN"'
  next_action
  [[ "$NA" == "assemble|1 car(s) failed CI or conflict with the default branch"* ]] || false
  : >"$MOCK_GH_LOG"
  assemble
  assert_failure 3
  [[ "$stderr" == *"sent back to their lanes (conflict with the default branch): o/app#303"* ]] || false
  assert_equal "$(writes HopperSetOption)" 'item=I3 field=F_ST option=o_todo'
  assert_equal "$(writes HopperSetNumber)" 'item=I3 field=F_Q number=1'
  assert_equal "$(grep -c '^arg=Train bump: ' "$MOCK_GH_LOG")" 1
  grep -q '^arg=Train bump: conflict-[0-9]\{8\}$' "$MOCK_GH_LOG"
  grep -q 'Merge the default branch into its branch (never rebase or force-push)' "$MOCK_GH_LOG"
  # Its item is Todo now: not again.
  with_project '[{"id": "I2", "ref": "o/app#2", "status": "In review"},
    {"id": "I3", "ref": "o/app#3", "status": "Todo", "queue": 1}]'
  : >"$MOCK_GH_LOG"
  assemble
  assert_failure 3
  assert_equal "$(writes HopperSetOption)$(writes HopperSetNumber)" ''
}

@test "assemble: a car whose CI failed and that conflicts gets one bump naming both (#29)" {
  cars_ab
  edit_car 301 '.mergeable = "CONFLICTING" | .commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0].conclusion = "FAILURE"'
  assemble
  assert_success
  assert_equal "$(jq -c '[.cars, .ci_failed, .conflicts]' <<<"$output")" '[["o/app#302"],["o/app#301"],["o/app#301"]]'
  assert_equal "$(grep -c '^arg=Train bump: ci-' "$MOCK_GH_LOG")" 1
  grep -q 'required checks failed (test failure), and it conflicts with the default branch' "$MOCK_GH_LOG"
}

# Sets IN to the seconds until the decision's `until`.
wait_in() { IN=$(($(jq -r .until <<<"$output") - $(date +%s))); }

@test "next: a car that only waits for CI is looked at again in 3 minutes (#29)" {
  local pend='.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0] |= (.status = "IN_PROGRESS" | .conclusion = null)'
  car 301 1 car-a "$HEAD_car_a" a.txt
  edit_car 301 "$pend"
  next_action
  assert_equal "$NA" 'wait|nothing ready yet; lanes are working; CI is still running for o/app#301'
  assert_equal "$(jq -c .pending_ci <<<"$output")" '["o/app#301"]'
  wait_in
  [ "$IN" -ge 170 ] && [ "$IN" -le 180 ] || false
  # GitHub still working out whether it merges is as short-lived.
  edit_car 301 '.mergeable = "UNKNOWN"'
  next_action
  assert_equal "$(jq -c .pending_ci <<<"$output")" '["o/app#301"]'
  # A check that never ran may never run; an unreviewed car isn't nearly ready.
  edit_car 301 '.mergeable = "MERGEABLE" | .commits.nodes[0].commit.statusCheckRollup = null'
  next_action
  assert_equal "$(jq -c .pending_ci <<<"$output")" null
  wait_in
  [ "$IN" -ge 1780 ] || false
  car 304 4 car-d 1111111111111111111111111111111111111111 d.txt
  edit_car 304 "$pend | .headRefOid = \"2222222222222222222222222222222222222222\""
  next_action
  assert_equal "$(jq -c .pending_ci <<<"$output")" null
}

@test "next: a car waiting for CI also shortens the wait for the timer (#29)" {
  cars_ab
  edit_car 302 '.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[0] |= (.status = "QUEUED" | .conclusion = null)'
  mkdir -p "$STATE/o/app/runs/20000101-1"
  jq -n --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg d "$(TZ=America/New_York date +%Y-%m-%d)" \
    '{id: "20000101-1", status: "shipped", merged_at: $t, merged_day: $d}' >"$STATE/o/app/runs/20000101-1/state.json"
  next_action
  [[ "$NA" == "wait|1 car(s) ready; waiting for 5 or the timer; CI is still running for o/app#302" ]] || false
  wait_in
  [ "$IN" -le 180 ] || false
}
