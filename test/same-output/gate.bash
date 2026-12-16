# shellcheck shell=bash
# What the cases of train check and train next share: an enabled repo o/app with a checkout, its cars, their
# reviews, and what GitHub says about it. Sourced by them, inside scripts/same-output.

# shellcheck source=trains.bash
. "$SAME_ROOT/test/same-output/trains.bash"
# shellcheck source=gits.bash
. "$SAME_ROOT/test/same-output/gits.bash"

REVIEWS="$HOME/.claude/plans/rex-pair-reviews/abc/runs"

# main has BASE; fix has HEAD1 and then HEAD2 on top of it.
gate() {
  gits
  mkapp
  git -C git/app remote set-url origin git@github.com:o/app.git
  git -C git/app config url."$HOME/origin/app.git".insteadOf git@github.com:o/app.git
  BASE="$(git -C seed rev-parse main)"
  pushed fix one
  # shellcheck disable=SC2034 # for the cases
  HEAD1="$(git -C seed rev-parse fix)"
  pushed fix two
  HEAD2="$(git -C seed rev-parse fix)"
  repo_folder o/app
  settings .
  answer HopperBranchHead "$BASE"
  # gh applies --jq itself.
  cat >"$MOCK_GH_DIR/api-rest.sh" <<'SH'
for a in "$@"; do
  case "$a" in
    */contents/*) f=settings ;;
    */rules/branches/*) f=rules ;;
    */files*) f=renames ;;
    */branches/*) f=classic ;;
  esac
done
cat "$MOCK_GH_DIR/$f"
[ ! -e "$MOCK_GH_DIR/$f.fails" ] || { cat "$MOCK_GH_DIR/$f.fails" >&2; exit 1; }
SH
  rules test lint
  echo '{"protection": {"enabled": false}}' >"$MOCK_GH_DIR/classic"
  echo '[]' >"$MOCK_GH_DIR/renames"
  CARS='[]'
  ITEMS='[]'
}

settings() { jq -c "$always | $1" <<<"$SETTINGS" >"$MOCK_GH_DIR/settings"; } # JQ-EDIT of the example, always open
rules() {                                                                    # CHECKS... that a ruleset requires
  jq -nc '[{type: "required_status_checks", parameters: {required_status_checks: [$ARGS.positional[] | {context: .}]}}]' \
    --args "$@" >"$MOCK_GH_DIR/rules"
}

review() { # ID HEAD [JQ-EDIT of the audit] [JQ-EDIT of the round]
  mkdir -p "$REVIEWS/$1"
  jq -n '{outcome: "ok", verdict: "SHIP", plan_sha: "P1"}' | jq "${4:-.}" >"$REVIEWS/$1/round-1.status.json"
  jq -n --arg h "$2" --arg b "$BASE" '{outcome: "ok", verdict: "SHIP", head: $h, dirty: false, base_commit: $b, plan_sha: "P1"}' |
    jq "${3:-.}" >"$REVIEWS/$1/diff-1.status.json"
}

# An open PR that closes issue NUMBER + 1, which is In review, reviewed and green, until JQ-EDIT says otherwise.
car() { # NUMBER [JQ-EDIT]
  review "hopper-app-$(($1 + 1))" "$HEAD2"
  ITEMS="$(jq -c --arg ref "o/app#$(($1 + 1))" '. + [{id: "I\($ref)", ref: $ref, status: "In review"}]' <<<"$ITEMS")"
  CARS="$(jq -c --argjson n "$1" --arg h "$HEAD2" '. + [{
    number: $n, title: "PR \($n)", url: "https://github.com/o/app/pull/\($n)",
    isDraft: false, mergeable: "MERGEABLE", headRefOid: $h, headRefName: "fix", baseRefName: "main",
    isCrossRepository: false, body: "", author: {login: "o"}, labels: {nodes: []},
    closingIssuesReferences: {nodes: [{number: ($n + 1), body: "", repository: {nameWithOwner: "o/app"}}]},
    files: {totalCount: 1, nodes: [{path: "app/x.rb", changeType: "MODIFIED"}]},
    commits: {nodes: [{commit: {oid: $h, statusCheckRollup: {contexts: {nodes: [
      {__typename: "CheckRun", name: "test", conclusion: "SUCCESS", status: "COMPLETED"},
      {__typename: "StatusContext", context: "lint", state: "SUCCESS"}]}}}}]}
  }]' <<<"$CARS" | jq -c "(.[] | select(.number == $1)) |= (${2:-.})")"
}
no_cars() {
  CARS='[]'
  ITEMS='[]'
}

# What GitHub says from now on. EPOCH-dependent answers are in the states that the cases write.
github() {
  answer HopperCars "$(jq -c '{data: {repository: {defaultBranchRef: {name: "main"}, pullRequests: {nodes: .}}}}' <<<"$CARS")"
  answer HopperDefaultBranch '{"data": {"repository": {"defaultBranchRef": {"name": "main"}}}}'
  answer HopperBranchHead "{\"data\": {\"repository\": {\"ref\": {\"target\": {\"oid\": \"$BASE\"}}}}}"
  with_project "$ITEMS"
}

ago() { # MINUTES [FORMAT]
  local at=$(($(date +%s) - $1 * 60))
  date -u -d "@$at" "${2:-+%Y-%m-%dT%H:%M:%SZ}" 2>/dev/null || date -u -r "$at" "${2:-+%Y-%m-%dT%H:%M:%SZ}"
}

# git's own files differ between any two runs.
no_git() { rm -rf git seed origin; }
