# shellcheck shell=bash disable=SC2016 # GraphQL $variables are single-quoted on purpose
# Sourced by bin/hopper. Every call to gh lives here. Project reads and writes go through
# GitHub's GraphQL API with named operations (query HopperX / mutation HopperX), so the
# mock gh in tests can answer each one by name. Values always travel as gh -f/-F fields,
# never pasted into the query text.

GH="${HOPPER_GH:-gh}"

# ---- reads are tried again ---------------------------------------------------------------
# Every read goes through gh_read, so a short network problem doesn't fail a command. A write
# never does: when its answer is lost, nobody knows whether GitHub made the change.

GH_TRIES=3
GH_UNREACHABLE=75 # what gh_read returns when GitHub can't be reached; gh uses 1, 2 and 4 itself

# Does what gh said on stderr, in FILE, mean that GitHub couldn't be reached or couldn't answer
# now? An answer about the request itself (HTTP 4xx, no such thing) doesn't, whatever names it has.
gh_unreachable() { # FILE
  ! grep -qiE 'HTTP 4[0-9][0-9]|Could not resolve to a' "$1" || return 1
  grep -qiw 'EOF' "$1" ||
    grep -qiE 'HTTP 5[0-9][0-9]|timeout|timed out|deadline exceeded|connection (reset|refused)|connection lost|broken pipe|no such host|name resolution|network is unreachable|no route to host|error connecting to|something went wrong while executing your query' "$1"
}

# gh ARGS... for a read, up to GH_TRIES times, with HOPPER_RETRY_SECONDS (2) and then twice that
# in between. Only the last try's output is printed, byte for byte. Returns gh's exit code,
# GH_UNREACHABLE, or 1 when the output couldn't be written: half an answer is no answer.
gh_read() { gh_read_input "" "$@"; }

gh_read_input() { # STDIN-TEXT ARGS...
  local text="$1" pause="${HOPPER_RETRY_SECONDS:-2}" dir rc=0 try
  shift
  case "$pause" in 0) ;; '' | *[!0-9]* | 0* | ?????*) pause=2 ;; esac
  dir="$(mktemp -d "${TMPDIR:-/tmp}/hopper-read.XXXXXX" 2>/dev/null)" || {
    printf "hopper: can't make a temporary folder in %s; check its space and permissions.\n" "${TMPDIR:-/tmp}" >&2
    return 1
  }
  for ((try = 1; try <= GH_TRIES; try++)); do
    rc=0
    if [ -n "$text" ]; then
      "$GH" "$@" <<<"$text" >"$dir/out" 2>"$dir/err" || rc=$?
    else
      "$GH" "$@" </dev/null >"$dir/out" 2>"$dir/err" || rc=$?
    fi
    if [ "$rc" -eq 0 ] || ! gh_unreachable "$dir/err"; then break; fi
    rc="$GH_UNREACHABLE"
    [ "$try" -lt "$GH_TRIES" ] || break
    [ -z "$GH_UNTIL" ] || [ "$(gh_left)" -gt $((pause * try)) ] || break # no time for another (gh_within)
    sleep $((pause * try))
  done
  cat "$dir/err" >&2
  # What hopper says next starts on a line of its own.
  [ -z "$(tail -c 1 "$dir/err")" ] || printf '\n' >&2
  cat "$dir/out" || [ "$rc" -ne 0 ] || rc=1
  rm -rf "$dir"
  return "$rc"
}

gql() { # QUERY [gh -f/-F args...]  -> JSON on stdout
  local q="$1"
  shift
  case "$q" in
    'query '*) gh_read api graphql -f query="$q" "$@" ;;
    *) "$GH" api graphql -f query="$q" "$@" ;;
  esac
}

current_repo() {
  gh_read repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null
}

# 0 when gh is logged in and the token can use Projects. Prints a reason when not.
check_auth() {
  local out scopes
  if ! out="$("$GH" auth status 2>&1)"; then
    printf 'gh is not logged in. Run: gh auth login'
    return 1
  fi
  scopes="$(printf '%s\n' "$out" | grep -i 'token scopes:' | head -n 1)"
  # No scopes line (GH_TOKEN, an app token): let the API decide.
  [ -n "$scopes" ] || return 0
  case "$scopes" in
    *"'project'"*) return 0 ;;
  esac
  printf "gh's token lacks the project scope. Run: gh auth refresh -s project"
  return 1
}

Q_VIEWER='query HopperViewer { viewer { login } }'

Q_OWNER='query HopperOwner($owner: String!) {
  repositoryOwner(login: $owner) {
    id
    ... on User { projectsV2(first: 100) { nodes { id number title } } }
    ... on Organization { projectsV2(first: 100) { nodes { id number title } } }
  }
}'

Q_PROJECT='query HopperProject($owner: String!, $number: Int!, $cursor: String) {
  repositoryOwner(login: $owner) {
    ... on ProjectV2Owner {
      projectV2(number: $number) {
        id title url
        fields(first: 50) {
          nodes {
            ... on ProjectV2FieldCommon { id name dataType }
            ... on ProjectV2SingleSelectField { options { id name color description } }
          }
        }
        items(first: 100, after: $cursor, orderBy: {field: POSITION, direction: ASC},
          archivedStates: [ARCHIVED, NOT_ARCHIVED]) {
          pageInfo { hasNextPage endCursor }
          nodes {
            id isArchived
            content {
              __typename
              ... on Issue {
                id number title url state
                repository { nameWithOwner }
                labels(first: 100) { totalCount nodes { name } }
                blockedBy(first: 50) { nodes { id number state repository { nameWithOwner } } }
              }
              ... on PullRequest {
                id number title url state
                repository { nameWithOwner }
                labels(first: 100) { totalCount nodes { name } }
              }
            }
            priority: fieldValueByName(name: "Priority") {
              ... on ProjectV2ItemFieldSingleSelectValue { name }
            }
            status: fieldValueByName(name: "Status") {
              ... on ProjectV2ItemFieldSingleSelectValue { name }
            }
            queue: fieldValueByName(name: "Queue") {
              ... on ProjectV2ItemFieldNumberValue { number }
            }
          }
        }
      }
    }
  }
}'

# An issue or a pull request: they share one number space per repo.
Q_ITEM_ID='query HopperItemId($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issueOrPullRequest(number: $number) {
      __typename
      ... on Issue { id }
      ... on PullRequest { id }
    }
  }
}'

M_CREATE_PROJECT='mutation HopperCreateProject($ownerId: ID!, $title: String!) {
  createProjectV2(input: {ownerId: $ownerId, title: $title}) { projectV2 { id number } }
}'

M_ADD='mutation HopperAdd($project: ID!, $content: ID!) {
  addProjectV2ItemById(input: {projectId: $project, contentId: $content}) {
    item {
      id
      fieldValueByName(name: "Status") { ... on ProjectV2ItemFieldSingleSelectValue { name } }
    }
  }
}'

M_SET_OPTION='mutation HopperSetOption($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field,
    value: {singleSelectOptionId: $option}}) { projectV2Item { id } }
}'

M_SET_NUMBER='mutation HopperSetNumber($project: ID!, $item: ID!, $field: ID!, $number: Float!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field,
    value: {number: $number}}) { projectV2Item { id } }
}'

M_CLEAR='mutation HopperClear($project: ID!, $item: ID!, $field: ID!) {
  clearProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field}) {
    projectV2Item { id }
  }
}'

M_MOVE='mutation HopperMove($project: ID!, $item: ID!, $after: ID) {
  updateProjectV2ItemPosition(input: {projectId: $project, itemId: $item, afterId: $after}) {
    items(first: 1) { nodes { id } }
  }
}'

# "Blocked by" links between issues (GitHub has none for pull requests; at most 50 per issue).
M_BLOCK='mutation HopperBlock($issue: ID!, $blocker: ID!) {
  addBlockedBy(input: {issueId: $issue, blockingIssueId: $blocker}) { issue { id } }
}'

M_UNBLOCK='mutation HopperUnblock($issue: ID!, $blocker: ID!) {
  removeBlockedBy(input: {issueId: $issue, blockingIssueId: $blocker}) { issue { id } }
}'

# These two take a list of option objects, so they are sent whole with gql_json.
M_CREATE_FIELD='mutation HopperCreateField($project: ID!, $name: String!, $type: ProjectV2CustomFieldType!, $options: [ProjectV2SingleSelectFieldOptionInput!]) {
  createProjectV2Field(input: {projectId: $project, name: $name, dataType: $type,
    singleSelectOptions: $options}) { projectV2Field { ... on ProjectV2FieldCommon { id } } }
}'

M_UPDATE_OPTIONS='mutation HopperUpdateOptions($field: ID!, $options: [ProjectV2SingleSelectFieldOptionInput!]) {
  updateProjectV2Field(input: {fieldId: $field, singleSelectOptions: $options}) {
    projectV2Field { ... on ProjectV2FieldCommon { id } }
  }
}'

# A GraphQL request whose variables include JSON values: built with jq, sent on stdin.
gql_json() { # QUERY VARIABLES-JSON
  local body
  body="$(jq -n --arg q "$1" --argjson v "$2" '{query: $q, variables: $v}')" || return 1
  case "$1" in
    'query '*) gh_read_input "$body" api graphql --input - ;;
    *) "$GH" api graphql --input - <<<"$body" ;;
  esac
}

gh_viewer_login() { gql "$Q_VIEWER" --jq .data.viewer.login; }
gh_owner() { gql "$Q_OWNER" -f owner="$1"; }

# Every page of the project, as a JSON array of responses. Fails with gh_read's code.
gh_project_pages() { # OWNER NUMBER
  local cursor="" page pages="[]" more
  while :; do
    if [ -n "$cursor" ]; then
      page="$(gql "$Q_PROJECT" -f owner="$1" -F number="$2" -f cursor="$cursor")" || return
    else
      page="$(gql "$Q_PROJECT" -f owner="$1" -F number="$2")" || return
    fi
    pages="$(printf '%s\n' "$pages" "$page" | jq -cn 'input as $all | input as $p | $all + [$p]')" || return 1
    more="$(jq -r '.data.repositoryOwner.projectV2.items.pageInfo | "\(.hasNextPage) \(.endCursor)"' <<<"$page")" || return 1
    case "$more" in
      'true '?*) cursor="${more#true }" ;;
      *) break ;;
    esac
  done
  printf '%s\n' "$pages"
}

# "Issue <id>" or "PullRequest <id>", or nothing when there is no such issue or PR.
gh_item_id() { # owner/repo NUMBER
  gql "$Q_ITEM_ID" -f owner="${1%%/*}" -f name="${1#*/}" -F number="$2" \
    --jq '.data.repository.issueOrPullRequest | select(. != null) | "\(.__typename) \(.id)"'
}

# issue or pr, from GitHub. In $(), follow it with || exit.
gh_item_kind() { # owner/repo NUMBER
  local out
  out="$(gh_item_id "$1" "$2")" && [ -n "$out" ] || return 1
  case "$out" in PullRequest\ *) printf 'pr' ;; *) printf 'issue' ;; esac
}

gh_create_project() { gql "$M_CREATE_PROJECT" -f ownerId="$1" -f title="$2"; }
# "<item id> <status>". One that is in the project already is answered as it is, with its Status; a new
# one has none, or what a workflow of the project gave it.
gh_add_item() { # PROJECT CONTENT-ID
  gql "$M_ADD" -f project="$1" -f content="$2" \
    --jq '.data.addProjectV2ItemById.item | select(.id != null) | "\(.id) \(.fieldValueByName.name // "")"'
}
gh_set_option() { gql "$M_SET_OPTION" -f project="$1" -f item="$2" -f field="$3" -f option="$4" >/dev/null; }
gh_set_number() { gql "$M_SET_NUMBER" -f project="$1" -f item="$2" -f field="$3" -F number="$4" >/dev/null; }
gh_clear() { gql "$M_CLEAR" -f project="$1" -f item="$2" -f field="$3" >/dev/null; }

gh_block() { gql "$M_BLOCK" -f issue="$1" -f blocker="$2" >/dev/null; }     # ISSUE-ID BLOCKER-ID
gh_unblock() { gql "$M_UNBLOCK" -f issue="$1" -f blocker="$2" >/dev/null; } # ISSUE-ID BLOCKER-ID

gh_move() { # PROJECT ITEM [AFTER]  (no AFTER: to the top)
  if [ -n "${3:-}" ]; then
    gql "$M_MOVE" -f project="$1" -f item="$2" -f after="$3" >/dev/null
  else
    gql "$M_MOVE" -f project="$1" -f item="$2" >/dev/null
  fi
}

gh_create_field() { # PROJECT NAME TYPE OPTIONS-JSON|null
  gql_json "$M_CREATE_FIELD" "$(jq -n --arg p "$1" --arg n "$2" --arg t "$3" --argjson o "$4" \
    '{project: $p, name: $n, type: $t, options: $o}')" >/dev/null
}

gh_update_options() { # FIELD OPTIONS-JSON
  gql_json "$M_UPDATE_OPTIONS" "$(jq -n --arg f "$1" --argjson o "$2" '{field: $f, options: $o}')" >/dev/null
}

gh_assign_me() { "$GH" issue edit "$2" -R "$1" --add-assignee @me >/dev/null; }
gh_comment() { "$GH" issue comment "$2" -R "$1" --body "$3" >/dev/null; }
gh_pr_assign_me() { "$GH" pr edit "$2" -R "$1" --add-assignee @me >/dev/null; }
gh_pr_comment() { "$GH" pr comment "$2" -R "$1" --body "$3" >/dev/null; }

# gh's own messages for these are shown only when the call fails.
quiet_gh() {
  local out
  out="$("$GH" "$@" 2>&1)" && return 0
  [ -z "$out" ] || printf '%s\n' "$out" >&2
  return 1
}
# On failure, gh's message is left in GH_CLOSE_ERR: the caller shows it only if the issue
# turns out not to be closed after all.
GH_CLOSE_ERR=""
# shellcheck disable=SC2034 # GH_CLOSE_ERR is read in cmd_edit.sh
gh_close_issue() { GH_CLOSE_ERR="$("$GH" issue close "$2" -R "$1" --reason completed 2>&1)"; }
gh_reopen_issue() { quiet_gh issue reopen "$2" -R "$1"; }
gh_issue_state() { gh_read issue view "$2" -R "$1" --json state -q .state; } # -> OPEN|CLOSED

gh_issue_view() { # owner/repo NUMBER
  gh_read issue view "$2" -R "$1" --json number,title,url,state,body,labels,author,createdAt,comments
}

# "<headRefName> <isCrossRepository>" of a PR.
gh_pr_head() { # owner/repo NUMBER
  gh_read pr view "$2" -R "$1" --json headRefName,isCrossRepository -q '"\(.headRefName) \(.isCrossRepository)"'
}

gh_pr_view() { # owner/repo NUMBER
  gh_read pr view "$2" -R "$1" --json number,title,url,state,body,labels,author,createdAt,comments,headRefName,baseRefName,isDraft,isCrossRepository,files
}

gh_open_issues() { # owner/repo -> numbers, one per line (every page; pull requests left out)
  gh_read api --paginate "repos/$1/issues?state=open&per_page=100" \
    --jq '.[] | select(.pull_request == null) | .number'
}

gh_open_dependabot_prs() { # owner/repo -> numbers, one per line (every page)
  gh_read api --paginate "repos/$1/pulls?state=open&per_page=100" \
    --jq '.[] | select(.user.login == "dependabot[bot]") | .number'
}

# ---- release trains ----------------------------------------------------------------------

Q_DEFAULT_BRANCH='query HopperDefaultBranch($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) { defaultBranchRef { name } }
}'

Q_CARS='query HopperCars($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    defaultBranchRef { name }
    pullRequests(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: ASC}) {
      nodes {
        number title url isDraft mergeable headRefOid headRefName baseRefName isCrossRepository body
        author { login }
        labels(first: 50) { nodes { name } }
        closingIssuesReferences(first: 10) { nodes { number body repository { nameWithOwner } } }
        files(first: 100) { totalCount nodes { path changeType } }
        commits(last: 1) { nodes { commit { oid statusCheckRollup { contexts(first: 100) { nodes {
          __typename
          ... on CheckRun { name conclusion status }
          ... on StatusContext { context state }
        } } } } } }
      }
    }
  }
}'

gh_default_branch() { # owner/repo
  gql "$Q_DEFAULT_BRANCH" -f owner="${1%%/*}" -f name="${1#*/}" --jq '.data.repository.defaultBranchRef.name // empty'
}

gh_cars() { gql "$Q_CARS" -f owner="${1%%/*}" -f name="${1#*/}"; } # owner/repo

# The committed settings file at BRANCH, raw. gh's error (with "HTTP 404" when it is
# missing) goes to stderr.
gh_settings_file() { # owner/repo BRANCH
  local branch
  branch="$(jq -rn --arg b "$2" '$b | @uri')" || return 1 # a # or an & would end the name
  gh_read api -H 'Accept: application/vnd.github.raw' "repos/$1/contents/.hopper/conductor.json?ref=$branch"
}

# A PR's renamed files, one JSON object {path, previous} per line.
gh_pr_renames() { # owner/repo NUMBER
  gh_read api --paginate "repos/$1/pulls/$2/files?per_page=100" \
    --jq '.[] | select(.status == "renamed" and .previous_filename != null)
      | {path: .filename, previous: .previous_filename} | tojson'
}

gh_pr_diff() { gh_read pr diff "$2" -R "$1"; } # owner/repo NUMBER

# The checks that GitHub requires before anything gets into BRANCH, one per line: by its rulesets, and
# by its classic protection. Each fails when the answer can't be read, or isn't what it should be.
gh_rule_checks() { # owner/repo BRANCH
  local branch page
  branch="$(jq -rn --arg b "$2" '$b | @uri')" || return 1
  page="$(gh_read api --paginate "repos/$1/rules/branches/$branch?per_page=100")" || return 1
  # Everything is looked at before the first name is printed.
  jq -rs 'if length > 0 and all(.[]; type == "array") then add else error("not a list of rules") end
    | if all(.[]; type == "object" and (.type | type) == "string") then . else error("not a rule") end
    | [.[] | select(.type == "required_status_checks") | .parameters.required_status_checks
       | if type == "array" then .[].context else error("no list of checks") end]
    | if all(.[]; type == "string") then .[] else error("a check without a name") end' <<<"$page"
}

gh_protection_checks() { # owner/repo BRANCH
  local branch page
  branch="$(jq -rn --arg b "$2" '$b | @uri')" || return 1
  page="$(gh_read api "repos/$1/branches/$branch")" || return 1
  # checks is newer than contexts: GitHub can leave one of the two out.
  jq -rs 'if length == 1 and (.[0].protection | type) == "object" then .[0].protection else error("no protection in it") end
    | if (.enabled | type) == "boolean" then . else error("is it on?") end
    | select(.enabled) | .required_status_checks | select(. != null)
    | if type == "object" and (.contexts != null or .checks != null) then . else error("no list of checks") end
    | if .enforcement_level == null or (.enforcement_level | type) == "string" then . else error("is it on?") end
    | (.contexts | if . == null then [] else . end) as $names | (.checks | if . == null then [] else . end) as $checks
    | if ($names | type) == "array" and all($names[]; type == "string") and ($checks | type) == "array"
        and all($checks[]; type == "object" and (.context | type) == "string") then . else error("not a list of checks") end
    | select(.enforcement_level != "off")
    | $names + [$checks[].context] | unique[]' <<<"$page"
}

# Files an issue and prints its URL.
gh_issue_create() { "$GH" issue create -R "$1" --title "$2" --body "$3"; } # owner/repo TITLE BODY

# The issues that LOGIN opened and that changed since then (every page; pull requests left out), newest
# first: one JSON object {ref, author, body} per line.
gh_own_issues() { # owner/repo LOGIN SINCE
  gh_read api --paginate -X GET "repos/$1/issues" -f state=all -f creator="$2" -f since="$3" -f per_page=100 \
    --jq '.[] | select(.pull_request == null)
      | {ref: "\(.html_url | split("/") | .[-4:-2] | join("/"))#\(.number)", author: .user.login, body} | tojson'
}

# ---- lanes -------------------------------------------------------------------------------

# Open, closed or merged PRs that would close an issue: the fields lane next and worktree
# need. Only open ones are asked for.
PR_REFS_FIELDS='closedByPullRequestsReferences(first: 10, includeClosedPrs: false) {
      nodes { number url state isDraft isCrossRepository headRefName createdAt
              repository { nameWithOwner } }
    }'

# Comments (newest 100, oldest first) of board items by their content IDs, and for issues
# their open PRs. Sent with gql_json: the IDs are a JSON list.
Q_LANE_ITEMS='query HopperLaneItems($ids: [ID!]!) {
  nodes(ids: $ids) {
    __typename
    ... on Issue {
      id
      comments(last: 100) { nodes { body createdAt } }
      '"$PR_REFS_FIELDS"'
    }
    ... on PullRequest {
      id
      comments(last: 100) { nodes { body createdAt } }
    }
  }
}'

Q_ISSUE_PRS='query HopperIssuePrs($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      '"$PR_REFS_FIELDS"'
    }
  }
}'

gh_lane_items() { gql_json "$Q_LANE_ITEMS" "$(jq -nc --argjson ids "$1" '{ids: $ids}')"; }  # IDS-JSON
gh_issue_prs() { gql "$Q_ISSUE_PRS" -f owner="${1%%/*}" -f name="${1#*/}" -F number="$2"; } # owner/repo NUMBER

# ---- worktree prune ----------------------------------------------------------------------

Q_BRANCH_PRS='query HopperBranchPrs($owner: String!, $name: String!, $branch: String!) {
  repository(owner: $owner, name: $name) {
    pullRequests(headRefName: $branch, first: 50, orderBy: {field: CREATED_AT, direction: DESC}) {
      totalCount
      nodes { number state headRefOid isCrossRepository }
    }
  }
}'

# The PRs, in any state, from this repo's branch BRANCH, newest first, as a JSON list of {number,
# state, headRefOid}. A failure when GitHub didn't give them all: one left out could be open.
gh_branch_prs() { # owner/repo BRANCH
  local out # not a pipe: gh also fails with part of an answer
  out="$(gql "$Q_BRANCH_PRS" -f owner="${1%%/*}" -f name="${1#*/}" -f branch="$2")" || return 1
  jq -ce '.data.repository.pullRequests | select((.nodes | type) == "array" and (.nodes | length) >= .totalCount)
    | [.nodes[] | select(.isCrossRepository | not) | {number, state, headRefOid}]' <<<"$out"
}

# ---- departures (train assemble and depart) ----------------------------------------------

Q_PULL_STATE='query HopperPullState($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      number state headRefOid body mergeCommit { oid }
      commits(last: 1) { nodes { commit { oid statusCheckRollup { contexts(first: 100) { nodes {
        __typename
        ... on CheckRun { name conclusion status }
        ... on StatusContext { context state }
      } } } } } }
    }
  }
}'

Q_BRANCH_HEAD='query HopperBranchHead($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) { ref(qualifiedName: $ref) { target { oid } } }
}'

# What says how a commit's checks did, and which event ran them (merge-only trains).
BRANCH_CONTEXTS='statusCheckRollup { contexts(first: 100) { totalCount pageInfo { hasNextPage endCursor } nodes {
        __typename
        ... on CheckRun { name conclusion status steps(first: 1) { totalCount }
          checkSuite { app { slug } workflowRun { databaseId event workflow { databaseId } } } }
        ... on StatusContext { context state }
      } } }'

Q_COMMIT_CHECKS='query HopperCommitChecks($owner: String!, $name: String!, $oid: GitObjectID!, $after: String) {
  repository(owner: $owner, name: $name) {
    object(oid: $oid) { ... on Commit { oid '"${BRANCH_CONTEXTS/first: 100/first: 100, after: \$after}"' } }
  }
}'

# Without the steps: 20 commits with them are often too much for GitHub (HTTP 502).
Q_BRANCH_CHECKS='query HopperBranchChecks($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) { defaultBranchRef { target { ... on Commit {
    history(first: 20, after: $after) {
      pageInfo { hasNextPage endCursor }
      nodes { oid parents(first: 1) { nodes { oid } } '"${BRANCH_CONTEXTS/ steps(first: 1) { totalCount \}/}"' }
    }
  } } } }
}'

# All the checks of a commit, as a JSON list of contexts. A failure when there is no such commit, or
# when GitHub didn't give the whole list: a check that isn't in it could be the one that failed.
gh_commit_checks() { # owner/repo SHA
  local all="[]" page after="" next more
  while :; do
    more=()
    [ -z "$after" ] || more=(-f after="$after")
    page="$(gql "$Q_COMMIT_CHECKS" -f owner="${1%%/*}" -f name="${1#*/}" -f oid="$2" ${more[@]+"${more[@]}"} |
      jq -ce '.data.repository.object | select(.oid) | if .statusCheckRollup == null
        then {totalCount: 0, pageInfo: {hasNextPage: false}, nodes: []} else .statusCheckRollup.contexts end')" || return 1
    all="$(printf '%s\n%s\n' "$all" "$page" | jq -cse '.[0] + .[1].nodes')" || return 1
    case "$(jq -r .pageInfo.hasNextPage <<<"$page")" in
      false) break ;;
      true) ;;
      *) return 1 ;;
    esac
    next="$(jq -r '.pageInfo.endCursor // empty' <<<"$page")"
    [ -n "$next" ] && [ "$next" != "$after" ] || return 1
    after="$next"
  done
  printf '%s\n%s\n' "$all" "$page" |
    jq -cse 'select((.[1].totalCount | type) == "number" and (.[0] | length) >= .[1].totalCount) | .[0]'
}

# A page of the default branch's history, newest first, each commit with its first 100 checks; its
# contexts.pageInfo says whether there are more (gh_commit_checks has them all).
gh_branch_checks() { # owner/repo AFTER
  local more=()
  [ -z "$2" ] || more=(-f after="$2")
  gql "$Q_BRANCH_CHECKS" -f owner="${1%%/*}" -f name="${1#*/}" ${more[@]+"${more[@]}"} |
    jq -ce '.data.repository.defaultBranchRef.target.history | select(.nodes)'
}

# A PR's state, head, merge commit, body and the head commit's checks.
gh_pull_state() { # owner/repo NUMBER
  gql "$Q_PULL_STATE" -f owner="${1%%/*}" -f name="${1#*/}" -F number="$2" --jq '.data.repository.pullRequest'
}

gh_branch_head() { # owner/repo BRANCH -> commit SHA
  gql "$Q_BRANCH_HEAD" -f owner="${1%%/*}" -f name="${1#*/}" -f ref="refs/heads/$2" \
    --jq '.data.repository.ref.target.oid // empty'
}

# Opens a PR and prints its URL.
gh_pr_create() { # owner/repo BASE HEAD TITLE BODY
  printf '%s\n' "$5" | "$GH" pr create -R "$1" --base "$2" --head "$3" --title "$4" --body-file -
}

Q_RELEASE_PRS='query HopperReleasePrs($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(first: 100, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { createdAt headRefName isCrossRepository }
    }
  }
}'

# The release branches that this repo's PRs since SINCE were opened from, one per line, whatever
# became of the PR or the branch. A failure when GitHub didn't give the whole list. It isn't a
# search, since GitHub's search runs behind.
gh_release_branches() { # owner/repo SINCE (like 2026-12-13T00:00:00Z)
  local page after="" next more
  while :; do
    more=()
    [ -z "$after" ] || more=(-f after="$after")
    # Not piped into jq: that would hide a failed request whose answer still has some of the PRs.
    page="$(gql "$Q_RELEASE_PRS" -f owner="${1%%/*}" -f name="${1#*/}" ${more[@]+"${more[@]}"})" || return 1
    page="$(jq -ce 'select(.errors == null) | .data.repository.pullRequests | select(.nodes)' <<<"$page")" || return 1
    jq -r '.nodes[] | select(.isCrossRepository | not) | .headRefName | select(startswith("release/"))' <<<"$page" || return 1
    case "$(jq -r --arg since "$2" 'if any(.nodes[]; .createdAt < $since) then false else .pageInfo.hasNextPage end' <<<"$page")" in
      false) return 0 ;;
      true) ;;
      *) return 1 ;;
    esac
    next="$(jq -r '.pageInfo.endCursor // empty' <<<"$page")"
    [ -n "$next" ] && [ "$next" != "$after" ] || return 1
    after="$next"
  done
}

# Merges a PR with a merge commit, only if its head is still SHA.
gh_pr_merge() { # owner/repo NUMBER SHA
  "$GH" pr merge "$2" -R "$1" --merge --match-head-commit "$3"
}

gh_pr_close() { # owner/repo NUMBER COMMENT
  "$GH" pr close "$2" -R "$1" --comment "$3" >/dev/null
}

# The runs of WORKFLOW for commit SHA, as JSON [{databaseId, status, conclusion, event}].
gh_workflow_runs() { # owner/repo WORKFLOW SHA
  gh_read run list -R "$1" --workflow "$2" --commit "$3" --json databaseId,status,conclusion,event
}

# One workflow run, as {id, status, conclusion, run_attempt, path, html_url}.
gh_run() { # owner/repo RUN-ID
  "$GH" api "repos/$1/actions/runs/$2" | jq -ce 'select(.id) | {id, status, conclusion, run_attempt, path, html_url}'
}

# Ask GitHub to re-run a finished run's failed jobs, and the jobs that need them. Prints what is known
# of the request from the HTTP status: accepted, refused (nothing was started), or unknown when the
# answer doesn't say. GitHub's answer itself goes to stderr.
gh_ask_rerun() { # owner/repo RUN-ID
  local out code="" rc=0
  out="$("$GH" api -i -X POST "repos/$1/actions/runs/$2/rerun-failed-jobs")" || rc=$?
  printf '%s\n' "$out" >&2
  # Cut off (gh_until) or killed: what it printed until then may not be the whole answer.
  if [ "$rc" -ge 124 ]; then
    echo unknown
    return 0
  fi
  [[ "${out%%$'\n'*}" =~ ^HTTP/[0-9.]+[[:space:]]+([0-9]{3}) ]] && code="${BASH_REMATCH[1]}"
  case "$code" in
    2??) echo accepted ;;
    408) echo unknown ;;
    4??) echo refused ;;
    *) echo unknown ;;
  esac
}

# A workflow file at REF ("" for the default branch), raw.
gh_workflow_file() { # owner/repo FILE REF
  "$GH" api -H 'Accept: application/vnd.github.raw' "repos/$1/contents/.github/workflows/$2${3:+?ref=$3}"
}

# Runs CMD in a subshell whose gh calls all end within SECONDS: each gets what is left, is killed
# when that is over, and isn't started when nothing is left. GH_UNTIL is when that is. Without perl a
# call that has started isn't cut off (gh_until).
GH_UNTIL=""
gh_within() { # SECONDS CMD...
  local GH_REAL="$GH" GH_UNTIL
  GH_UNTIL=$(($(now) + $1))
  local GH=gh_until
  shift
  ("$@")
}

# Seconds left for gh calls; plenty outside gh_within.
gh_left() { if [ -n "$GH_UNTIL" ]; then printf '%s' $((GH_UNTIL - $(now))); else printf 3600; fi; }

# gh with the time that is left; 124 when it ran out. macOS has no timeout command. The command gets
# a process group of its own, so that whatever it started ends with it. The gate refuses a train that
# needs this when perl is missing, but one that has merged goes on: gh then runs without the limit, as
# a deploy that can't be watched would be reverted (#230).
gh_until() { # gh's arguments
  local left
  left="$(gh_left)"
  [ "$left" -gt 0 ] || return 124
  if ! command -v perl >/dev/null 2>&1; then
    "$GH_REAL" "$@"
    return
  fi
  perl -e '
    use strict;
    my ($limit, $pid, $cut) = (shift, 0, 0);
    my $end = sub { kill "KILL", -$pid, $pid if $pid };
    for my $s (qw(INT TERM HUP)) {
      $SIG{$s} = sub { $end->(); $SIG{$s} = "DEFAULT"; kill $s, $$ };
    }
    $SIG{ALRM} = sub { $cut = 1; $end->() };
    $pid = fork;
    defined $pid or exit 125;
    if (!$pid) {
      $SIG{$_} = "DEFAULT" for qw(INT TERM HUP ALRM);
      setpgrp(0, 0);
      exec { $ARGV[0] } @ARGV or exit 127;
    }
    setpgrp($pid, $pid); # both sides do it, so the group is there whoever comes first
    alarm $limit;
    my $got;
    do { $got = waitpid($pid, 0) } while ($got < 0 && $!{EINTR});
    my $status = $?;
    kill "KILL", -$pid; # what it left running could hold the output open past the limit
    exit 124 if $cut;
    exit($status & 127 ? 128 + ($status & 127) : $status >> 8);
  ' "$left" "$GH_REAL" "$@"
}

# The same for a caller that looks at the run afterwards, whatever the answer was.
gh_run_rerun() { "$GH" run rerun "$2" --failed -R "$1"; } # owner/repo RUN-ID

# Cancel a workflow run that hasn't finished.
gh_run_cancel() { "$GH" run cancel "$2" -R "$1"; } # owner/repo RUN-ID

# The names of the jobs that failed in a run's last attempt, as a JSON list.
gh_run_failed_jobs() { # owner/repo RUN-ID
  "$GH" run view "$2" -R "$1" --json jobs |
    jq -ce '[.jobs[] | select(.conclusion == "failure" or .conclusion == "timed_out") | .name]'
}

# The workflow runs that could have changed production: those on BRANCH created at or after
# SINCE (epoch), and those of COMMIT ("" for none). A JSON list, every page, or a failure when
# GitHub didn't give the whole list: a missing run could be a deploy that is still going.
gh_runs_since() { # owner/repo BRANCH SINCE COMMIT
  local from out
  from="$(jq -rn --argjson t "$3" '$t | todate')" || return 1
  out="$(
    runs_page "$1" -f branch="$2" -f created=">=$from" || exit
    [ -z "$4" ] || runs_page "$1" -f head_sha="$4"
  )" || return 1
  jq -cs 'add | unique_by(.id)' <<<"$out"
}

runs_page() { # owner/repo FILTER...
  local repo="$1" out
  shift
  out="$(gh_read api --paginate -X GET "repos/$repo/actions/runs" "$@" -f per_page=100 --jq '
    {total: .total_count, runs: [.workflow_runs[] | {id, status, conclusion, event, created_at, name, path}]}')" || return 1
  jq -cse 'if length == 0 then error("no answer")
    else (map(.runs[]) | unique_by(.id)) as $r
      | if ($r | length) < (map(.total) | max) then error("only \($r | length) of the workflow runs were listed") else $r end
    end' <<<"$out"
}

# This repo's PR from branch HEAD into BASE as {number, state, url, headRefOid}: the merged one,
# else the open one, else nothing (a closed one doesn't count).
gh_pr_for_branch() { # owner/repo HEAD BASE
  gh_read pr list -R "$1" --head "$2" --base "$3" --state all --json number,state,url,headRefOid,isCrossRepository --jq '
    map(select(.isCrossRepository != true)) as $p
    | [($p[] | select(.state == "MERGED")), ($p[] | select(.state == "OPEN"))][0] // empty'
}
