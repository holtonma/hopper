# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. What the map shows of the lanes: who has what, and the order that lanes take items
# in. It works without the Go program, so it can't ask hopper lane next, which is in cli/internal/queue with
# the claim (the order is in cli/internal/candidates, the locks in cli/internal/lanes). This goes when the map
# moves (#101). See docs/conductor.md.

# What a lane takes: the lane_todo items whose lane_hold is null. lane_hold is the label that holds an
# item back; when it has several, the first in this order. Todo in cli/internal/candidates is the same.
LANE_JQ='
  def lane_hold: (.labels | map(ascii_downcase)) as $l
    | first(("owner-task", "needs-owner", "store-release", "wontfix")
            | select(. as $h | $l | index($h) != null)) // null;
  def lane_todo($repo): .items[] | select(.archived | not) | select(isdone | not)
    | select((.repo | ascii_downcase) == ($repo | ascii_downcase))
    | select(statusname == "todo");
'

# ---- who has what --------------------------------------------------------------------------
# One file per claimed item, <lanes_dir>/<owner>/<repo>/<number>.json: {lane, ref, claimed_at,
# block}. block is the Rex pane that claimed it for itself, or null. cli/internal/lanes writes it.

lanes_dir() { printf '%s/hopper/lanes' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# REPO's records as a JSON list, in no particular order. A damaged record, or one removed while
# this reads, is skipped. A record can outlive the claim: ask the board if the item is still In
# progress.
lane_records() { # owner/repo
  local f
  for f in "$(lanes_dir)/$(lower "$1")"/*.json; do
    jq -c 'select(type == "object" and (.ref | type) == "string" and (.claimed_at | type) == "string"
                  and (.lane | type == "string" or . == null))
           | {lane, ref, claimed_at}' "$f" 2>/dev/null || true
  done | jq -sc .
}

# ---- the order ---------------------------------------------------------------------------

# REPO's eligible items in lane order, each with why. Without their comments, no item counts as one that a
# train sent back. Order in cli/internal/candidates is the same but for that, and
# test/integration/lane_order.bats compares the two.
lane_order() { # owner/repo
  pj "$LANE_JQ"'
    [lane_todo($repo) | select(lane_hold == null)
       | .why = (if .queue != null then "queue"
                 elif (.labels | map(ascii_downcase) | index("ready-for-claude")) then "ready-for-claude"
                 else "priority" end)]
    | sort_by([({"queue": 0, "ready-for-claude": 1, "priority": 2}[.why]),
               (.queue == null), (.queue // 0), prank, .position])
  ' --arg repo "$1"
}
