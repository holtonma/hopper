# shellcheck shell=bash
# What the cases of hopper desk share: a board, and fakes for ssh, rex and rex-pair. A case must never reach
# the real ones. Sourced by them, inside scripts/same-output.

# shellcheck source=trains.bash
. "$SAME_ROOT/test/same-output/trains.bash"

# shellcheck disable=SC2034 # for the cases
DESK="$XDG_STATE_HOME/hopper/desk"

fake() { # NAME: a program, from stdin
  mkdir -p bin
  cat >"bin/$1"
  chmod +x "bin/$1"
}

# ssh runs the script hosts/HOST, with what it was told to run as $1, and keeps how it was called.
desk_setup() { # [CONFIG-LINE...]
  use_mock_gh
  write_config owner=o project=1 "$@"
  export PATH="$HOME/bin:$PATH"
  mkdir -p hosts panes
  fake ssh <<'SH'
#!/bin/bash
host="${*: -2:1}"
printf '%s\n' "$@" >"$HOME/ssh.$host.args"
[ -f "$HOME/hosts/$host" ] || { echo "no such host" >&2; exit 255; }
exec bash "$HOME/hosts/$host" "${*: -1}"
SH
  fake rex-pair <<'SH'
#!/bin/bash
printf '%s\n' "$*" >>"$HOME/rex-pair.log"
cat "$HOME/reviews.json" 2>/dev/null || exit 1
[ ! -e "$HOME/rex-pair.code" ] || exit "$(cat "$HOME/rex-pair.code")"
SH
  # A pane's file holds its program state, or gone, broken, hung or screen (no report; NAME.screen has the screen).
  fake rex <<'SH'
#!/bin/bash
cmd="$1"; shift
while [ $# -gt 0 ]; do case "$1" in -b) b="${2#block:}"; shift 2 ;; *) shift ;; esac; done
s="$(cat "$HOME/panes/$b" 2>/dev/null || echo gone)"
case "$s" in
  gone) echo "Error: block target \"block:$b\" not found" >&2; exit 3 ;;
  hung) exec sleep 300 ;;
  broken) echo "Error: connection refused" >&2; exit 1 ;;
esac
case "$cmd" in
  capture) cat "$HOME/panes/$b.screen" 2>/dev/null || true ;;
  block) [ "$s" = screen ] || printf '{"records":[{"id":"x","state":"other"},{"state":"%s"}]}\n' "$s" ;;
esac
SH
  desk_board
}

desk_board() { # [ITEMS]
  with_project "${1:-$DESK_ITEMS}"
  comments '[["o/app#3", "hello"], ["o/app#6"], ["O/Web#8", "Train bump: t-1\n\nCI failed."], ["O/Web#9"], ["O/Web#10"]]'
}
DESK_ITEMS='[
  {"id": "I1", "ref": "o/app#1", "title": "One", "status": "In Progress"},
  {"id": "I2", "ref": "O/App#2", "title": "Two \u001b[2J\ttab é", "status": "Needs you"},
  {"id": "I3", "ref": "o/app#3", "title": "Three", "status": "Todo", "queue": 1},
  {"id": "I4", "ref": "o/app#4", "title": "Four", "blocked_by": [{"ref": "o/app#3"}, {"ref": "o/x#1"}]},
  {"id": "I5", "ref": "o/app#5", "title": "Five", "status": "In review"},
  {"id": "I6", "ref": "o/app#6", "title": "Six"},
  {"id": "I7", "ref": "o/old#7", "title": "Seven", "status": "Done"},
  {"id": "I8", "ref": "O/Web#8", "title": "Eight", "labels": ["ready-for-claude"]},
  {"id": "I9", "ref": "O/Web#9", "kind": "pr", "title": "Nine", "priority": "P1"},
  {"id": "I10", "ref": "O/Web#10", "title": "Ten", "queue": 2.5},
  {"id": "I11", "ref": "O/Web#11", "title": "Eleven", "status": "In Progress"},
  {"id": "I12", "ref": "o/gone#12", "title": "Twelve", "archived": true, "status": "In Progress"},
  {"id": "I13", "ref": "o/app#13", "title": "Thirteen", "labels": ["owner-task"]}]'

comments() { # JSON: [REF, COMMENT...]...
  answer HopperLaneItems "$(jq -c '{data: {nodes: map({__typename: "Issue", id: "C_\(.[0])",
    comments: {nodes: [.[1:][] | {body: ., createdAt: "2026-12-10T10:00:00Z"}]}})}}' <<<"$1")"
}
claim() { # owner/repo N LANE-JSON [BLOCK-JSON] [CLAIMED-AT]
  mkdir -p "$XDG_STATE_HOME/hopper/lanes/$1"
  printf '{"lane": %s, "ref": "%s#%s", "claimed_at": "%s", "block": %s}\n' "$3" "$1" "$2" "${5:-2026-12-12}" "${4:-null}" \
    >"$XDG_STATE_HOME/hopper/lanes/$1/$2.json"
}
pane_file() { # NAME JSON-FIELDS
  mkdir -p "$XDG_STATE_HOME/hopper/wake"
  printf '{"block": "block:%s", %s}\n' "$1" "$2" >"$XDG_STATE_HOME/hopper/wake/block_$1.json"
}
events_log() { # COUNT
  local i
  mkdir -p "$XDG_STATE_HOME/hopper"
  for ((i = 0; i < $1; i++)); do printf '{"kind":"parked"}\n'; done >"$XDG_STATE_HOME/hopper/events.jsonl"
}
reviews() { # JSON: [RUN, REPO-DIR, STARTED, N, VERDICT, KIND]...
  jq -c --arg home "$HOME" 'map({run: .[0], repo: (if .[1] then "\($home)/\(.[1])" else null end), reviewer: "agy",
    item: {kind: .[5], n: .[3], outcome: "ok", verdict: .[4], started_at: .[2], stderr_tail: "x"}})' <<<"$1" >reviews.json
}
# The brief both ways.
briefs() {
  hopper_run desk brief --json
  hopper_run desk brief
}
