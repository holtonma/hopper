# Shared setup for every bats file: `load '../helpers'`.
# Every test gets its own HOME, config and mock gh answers under BATS_TEST_TMPDIR, so
# nothing a test does can touch the developer's real ~/.config, ~/.claude or GitHub.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
export REPO_ROOT
# Set by a running hopper for its own program alone (cli_exec in lib/hopper/go.sh): a train's tests may get it (#355).
unset HOPPER_HOME

load "$REPO_ROOT/.deps/bats-support/load"
load "$REPO_ROOT/.deps/bats-assert/load"

# shellcheck disable=SC2034 # used by the test files
HOPPER="$REPO_ROOT/bin/hopper"

# A private, empty HOME for this test. hopper's Go program is built before that, when scripts/test
# hasn't done it: in an empty HOME, Go would compile everything again.
use_temp_home() {
  (HOPPER_HOME="$REPO_ROOT" && . "$REPO_ROOT/lib/hopper/go.sh" && cli_ready) || return 1
  export HOME="$BATS_TEST_TMPDIR/home"
  export XDG_CONFIG_HOME="$HOME/.config"
  export XDG_STATE_HOME="$HOME/.local/state"
  unset CLAUDE_CONFIG_DIR HOPPER_OWNER HOPPER_PROJECT
  unset REX_BLOCK REX_PAIR_LANE HOPPER_LANE # set when the tests run in a lane's own pane
  unset HOPPER_BUILD_SLOT                   # set when they run in a build slot (hopper slot run)
  mkdir -p "$HOME"
}

# The mock gh on PATH, answering from $MOCK_GH_DIR, logging to $MOCK_GH_LOG. The current
# repo is o/app, and gh is logged in with the project scope.
use_mock_gh() {
  export MOCK_GH_DIR="$BATS_TEST_TMPDIR/gh"
  export MOCK_GH_LOG="$BATS_TEST_TMPDIR/gh.log"
  mkdir -p "$MOCK_GH_DIR"
  : >"$MOCK_GH_LOG"
  export HOPPER_RETRY_SECONDS=0 # a failed read is tried again at once
  export PATH="$REPO_ROOT/test/fixtures/bin:$PATH"
  answer repo-view '{"nameWithOwner":"o/app"}'
  answer auth-status "github.com
  ✓ Logged in to github.com account o (keyring)
  - Token scopes: 'gist', 'project', 'read:org', 'repo'"
}

# PATH as it is, but without TOOL, for the shell and the Go program alike: each folder on PATH that has
# TOOL gives way to one with links to everything else in it.
path_without() { # TOOL
  local path="" dir rest n=0
  while IFS= read -r dir; do
    if [ -e "$dir/$1" ]; then
      n=$((n + 1))
      rest="$BATS_TEST_TMPDIR/no-$1-$n"
      if [ ! -d "$rest" ]; then
        mkdir "$rest"
        ln -s "$dir"/* "$rest"
        rm "$rest/$1"
      fi
      dir="$rest"
    fi
    path="$path:$dir"
  done < <(tr : '\n' <<<"$PATH")
  printf '%s' "${path#:}"
}

# Runs COMMAND with no perl, as on a minimal Linux: neither the shell nor the Go program finds it.
without_perl() { # COMMAND...
  local path
  path="$(path_without perl)"
  run --separate-stderr env PATH="$path" "$@"
}

# hopper's Go program, up to date, in a copy of hopper at DIR that has no cli/ of its own: so a fake go
# there builds only what the test is about.
copy_cli() { # DIR
  mkdir -p "$1/cli" "$1/.build"
  cp "$REPO_ROOT/.build/hopper-cli" "$1/.build/hopper-cli"
  touch -t 202601010000 "$1/cli"
}

# A mkdir on PATH that also exits 0 when the folder is already there, as Ubuntu 26.04's
# (uutils) does for the loser of a race (#51).
use_lying_mkdir() {
  local bin="$BATS_TEST_TMPDIR/lying"
  mkdir -p "$bin"
  REAL_MKDIR="$(command -v mkdir)"
  export REAL_MKDIR
  # shellcheck disable=SC2016 # for the script to expand
  printf '%s\n' '#!/bin/bash' '"$REAL_MKDIR" "$@" || [ -d "${!#}" ]' >"$bin/mkdir"
  chmod +x "$bin/mkdir"
  export PATH="$bin:$PATH"
}

# A mkdir on PATH that stops right after making DIR, once: it touches $GATE/made and goes on
# when $GATE/go appears. That holds a lock's taker between its mkdir and its mark.
use_pausing_mkdir() { # DIR
  local bin="$BATS_TEST_TMPDIR/pausing"
  export GATE="$BATS_TEST_TMPDIR/gate" PAUSE_AT="$1"
  mkdir -p "$bin" "$GATE"
  REAL_MKDIR="$(command -v mkdir)"
  export REAL_MKDIR
  cat >"$bin/mkdir" <<'SH'
#!/bin/bash
"$REAL_MKDIR" "$@" || exit
[ "${!#}" = "$PAUSE_AT" ] && [ ! -e "$GATE/made" ] || exit 0
: >"$GATE/made"
for _ in {1..300}; do
  [ ! -e "$GATE/go" ] || exit 0
  sleep 0.1
done
SH
  chmod +x "$bin/mkdir"
  export PATH="$bin:$PATH"
}

# A jq on PATH that fails without a word when one of its arguments contains JQ_FAILS_ON (or is all
# of it, when that starts with "="). Every other call goes to the real one.
use_failing_jq() {
  local bin="$BATS_TEST_TMPDIR/failing-jq"
  mkdir -p "$bin"
  REAL_JQ="$(command -v jq)"
  export REAL_JQ JQ_FAILS_ON=""
  cat >"$bin/jq" <<'SH'
#!/bin/bash
if [ -n "${JQ_FAILS_ON:-}" ]; then
  for a in "$@"; do
    case "$JQ_FAILS_ON" in
      =*) [ "$a" != "${JQ_FAILS_ON#=}" ] || exit 5 ;;
      *) case "$a" in *"$JQ_FAILS_ON"*) exit 5 ;; esac ;;
    esac
  done
fi
exec "$REAL_JQ" "$@"
SH
  chmod +x "$bin/jq"
  export PATH="$bin:$PATH"
}

# Wait up to 30 s for FILE: much longer than it takes, for when many tests run at once.
wait_for_file() { # FILE
  for _ in {1..300}; do
    [ ! -e "$1" ] || return 0
    sleep 0.1
  done
  printf 'no %s after 30 s\n' "$1" >&2
  return 1
}

# Sets PORT to one that nothing listens on and that no other test of this run gets: each is
# claimed with a file in a folder that all the groups of scripts/test share. They are below
# the ports that macOS (49152) and Linux (32768) hand out to outgoing connections.
claim_port() {
  local dir="${HOPPER_TEST_SHARED:-$BATS_RUN_TMPDIR}" tries
  PORT=$((10000 + $$ % 20000))
  for ((tries = 0; tries < 1000; tries++)); do
    if (set -C && : >"$dir/port.$PORT") 2>/dev/null &&
      ! (exec 3<>"/dev/tcp/127.0.0.1/$PORT") 2>/dev/null; then
      return 0
    fi
    PORT=$((PORT + 1))
  done
  printf 'no free port from %s on\n' "$((PORT - tries))" >&2
  return 1
}

answer() { # ROUTE TEXT  (or ROUTE.N TEXT for the n-th call only)
  printf '%s\n' "$2" >"$MOCK_GH_DIR/$1.out"
}
answer_exit() { # ROUTE CODE [STDERR]
  printf '%s\n' "$2" >"$MOCK_GH_DIR/$1.exit"
  [ -z "${3:-}" ] || printf '%s\n' "$3" >"$MOCK_GH_DIR/$1.err"
}

write_config() { # LINES...
  mkdir -p "$XDG_CONFIG_HOME/hopper"
  printf '%s\n' "$@" >"$XDG_CONFIG_HOME/hopper/config"
}

# The standard fields: Priority P0-P3, Status (GitHub's three plus Hopper's two), Queue.
STD_FIELDS='[
  {"id": "F_PRI", "name": "Priority", "dataType": "SINGLE_SELECT", "options": [
    {"id": "o_p0", "name": "P0", "color": "RED", "description": ""},
    {"id": "o_p1", "name": "P1", "color": "ORANGE", "description": ""},
    {"id": "o_p2", "name": "P2", "color": "YELLOW", "description": ""},
    {"id": "o_p3", "name": "P3", "color": "GRAY", "description": ""}]},
  {"id": "F_ST", "name": "Status", "dataType": "SINGLE_SELECT", "options": [
    {"id": "o_todo", "name": "Todo", "color": "GRAY", "description": ""},
    {"id": "o_prog", "name": "In Progress", "color": "YELLOW", "description": ""},
    {"id": "o_need", "name": "Needs you", "color": "RED", "description": ""},
    {"id": "o_rev", "name": "In review", "color": "BLUE", "description": ""},
    {"id": "o_done", "name": "Done", "color": "GREEN", "description": ""}]},
  {"id": "F_Q", "name": "Queue", "dataType": "NUMBER"},
  {"id": "F_TITLE", "name": "Title", "dataType": "TITLE"}
]'

# One HopperProject page from a compact item list, in board order:
#   [{"id": "I1", "ref": "o/app#1", "title": "...", "labels": ["bug"], "priority": "P1",
#     "status": "Todo", "queue": 2, "state": "OPEN"}, ...]
# "blocked_by": [{"ref": "o/app#2", "state": "CLOSED"}] links it to the issues it waits for.
# "kind": "pr" makes the item a pull request (its state may be MERGED).
# "label_count": 150 is how many labels it has, when that is more than "labels" names. The page then
# has up to 100 of them, as GitHub's would: label-N for those without a name here.
# Optional: FIELDS (default STD_FIELDS), HAS_NEXT/CURSOR for pagination.
project_page() { # ITEMS [FIELDS] [HAS_NEXT] [CURSOR]
  # The items come on stdin: those of a big board are too long for an argument.
  printf '%s\n' "$1" | jq -n --argjson fields "${2:-$STD_FIELDS}" \
    --argjson next "${3:-false}" --arg cursor "${4:-}" '
    input as $items | {data: {repositoryOwner: {projectV2: {
      id: "PROJ", title: "Hopper", url: "https://github.com/users/o/projects/1",
      fields: {nodes: ($fields + [{}])},
      items: {
        pageInfo: {hasNextPage: $next, endCursor: (if $cursor == "" then null else $cursor end)},
        nodes: [$items[] | {
          id, isArchived: (.archived // false),
          content: (if .draft then {__typename: "DraftIssue"} else {
            __typename: (if .kind == "pr" then "PullRequest" else "Issue" end),
            id: (.content_id // "C_\(.ref)"),
            number: (.ref | split("#")[1] | tonumber),
            title: (.title // "Issue \(.ref)"),
            url: "https://github.com/\(.ref | split("#")[0])/\(if .kind == "pr" then "pull" else "issues" end)/\(.ref | split("#")[1])",
            state: (.state // "OPEN"),
            repository: {nameWithOwner: (.ref | split("#")[0])},
            labels: {totalCount: (.label_count // (.labels // [] | length)),
                     nodes: [((.labels // []) as $l
                              | $l + [range(($l | length) + 1; ([.label_count // 0, 100] | min) + 1) | "label-\(.)"])[]
                             | {name: .}]},
            blockedBy: (if .kind == "pr" then null else {nodes: [(.blocked_by // [])[]
              | if . == null then null else {id: "C_\(.ref)", number: (.ref | split("#")[1] | tonumber),
                 state: (.state // "OPEN"), repository: {nameWithOwner: (.ref | split("#")[0])}} end]} end)
          } end),
          priority: (if .priority then {name: .priority} else null end),
          status: (if .status then {name: .status} else null end),
          queue: (if .queue != null then {number: .queue} else null end)
        }]
      }
    }}}}'
}

# Standard setup for a test against a configured project with ITEMS.
with_project() { # ITEMS [FIELDS]
  answer HopperProject "$(project_page "$1" "${2:-$STD_FIELDS}")"
}

# A board that remembers the queue numbers written to it, where with_project's never changes.
# Reading it takes SECONDS, so that two commands at once both read it before either writes,
# unless a lock keeps them apart.
with_live_queue() { # ITEMS [SECONDS]
  export LIVE="$BATS_TEST_TMPDIR/live" LIVE_SECONDS="${2:-0}"
  mkdir -p "$LIVE"
  project_page "$1" >"$LIVE/page"
  cat >"$MOCK_GH_DIR/HopperProject.sh" <<'SH'
numbers="$(cd "$LIVE" && for f in queue.*; do
  [ ! -f "$f" ] || jq -nc --arg id "${f#queue.}" --arg n "$(cat "$f")" '{($id): $n}'
done | jq -sc 'add // {}')"
sleep "$LIVE_SECONDS"
jq --argjson q "$numbers" '.data.repositoryOwner.projectV2.items.nodes[]
  |= if $q[.id] == null then . elif $q[.id] == "" then .queue = null
     else .queue = {number: ($q[.id] | tonumber)} end' "$LIVE/page"
SH
  # Both writes: a cleared number is an empty file.
  cat >"$MOCK_GH_DIR/HopperSetNumber.sh" <<'SH'
item="" number=""
for a in "$@"; do
  case "$a" in item=*) item="${a#item=}" ;; number=*) number="${a#number=}" ;; esac
done
printf '%s' "$number" >"$LIVE/queue.$item"
printf '{"data":{}}\n'
SH
  cp "$MOCK_GH_DIR/HopperSetNumber.sh" "$MOCK_GH_DIR/HopperClear.sh"
}
live_queue() { # ITEM-ID -> its number now
  cat "$LIVE/queue.$1"
}

# Sets DEAD_PID to the pid of a process that has ended.
dead_pid() {
  sleep 0 &
  DEAD_PID=$!
  wait "$DEAD_PID"
}

# The logged calls whose route (first GraphQL op or gh subcommand) matches, as text.
calls() { cat "$MOCK_GH_LOG"; }

# Count of logged calls to a GraphQL operation.
count_op() { grep -c "^arg=query=$1\$" "$MOCK_GH_LOG" || true; }

# Skip a test that merges by rule (trains.merge_rules) where git is older than 2.38: it can't.
needs_merge_tree() {
  git merge-tree -h 2>&1 | grep -q -e --write-tree || skip "git before 2.38"
}
