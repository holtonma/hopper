# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. What the map and the desk brief show of the lanes: who has what, and the order
# that lanes take items in. Both work without the Go program, so they can't ask hopper lane next, which
# is in cli/internal/queue with the claim (its locks are in cli/internal/lanes). This goes when they move
# (#101). See docs/conductor.md.

# What a lane takes: the lane_todo items whose lane_hold is null. lane_hold is the label that holds an
# item back; when it has several, the first in this order. laneTodo in cli/internal/queue is the same.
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

# The content IDs of REPO's items a lane may take, as a JSON list.
lane_candidate_ids() { # owner/repo
  pj "$LANE_JQ"'[lane_todo($repo) | select(lane_hold == null)
       | .content_id | select(. != null)]' --arg repo "$1"
}

# The comments of the items in IDS-JSON, as one JSON list of nodes (100 per call).
lane_item_info() { # IDS-JSON owner/repo
  local ids="$1" n i chunk out rc all="[]"
  n="$(jq 'length' <<<"$ids")" || return 1
  i=0
  while [ "$i" -lt "$n" ]; do
    chunk="$(jq -c --argjson i "$i" '.[$i:$i + 100]' <<<"$ids")" || return 1
    rc=0
    out="$(gh_lane_items "$chunk")" || rc=$?
    [ "$rc" -ne "$GH_UNREACHABLE" ] ||
      die "can't reach GitHub to read the comments of $2's candidates; try again in a few minutes."
    [ "$rc" -eq 0 ] || die "can't read the comments of $2's candidates; check gh auth status and try again."
    jq -e '.data.nodes | type == "array"' >/dev/null 2>&1 <<<"$out" ||
      die "GitHub's answer about the comments of $2's candidates isn't what hopper expects; try again, and report it if it stays."
    # On stdin: comments can be longer than an argument may be.
    all="$(printf '%s\n' "$all" "$out" | jq -sc '.[0] + [.[1].data.nodes[] | select(. != null)]')" || return 1
    i=$((i + 100))
  done
  printf '%s\n' "$all"
}

# REPO's eligible items in lane order, each with why. With '[]' for INFO-JSON, from lane_item_info, no
# item counts as one that a train sent back. laneOrder in cli/internal/queue is the same, and
# test/integration/lane_order.bats compares the two.
lane_order() { # owner/repo INFO-JSON
  pj "$LANE_JQ"'
    def firstline: (.body // "") | gsub("\r"; "") | sub("^\\s+"; "") | split("\n")[0] // "";
    # The comment of a hold that ended says nothing about the bump before it.
    def bumped: [(.comments.nodes // [])[] | select(. != null) | firstline
                 | select(startswith("No longer waiting:") | not)]
      | (last // "") | startswith("Train bump:");
    ($info[0] | map({key: (.id // ""), value: .}) | from_entries) as $by
    | [lane_todo($repo) | select(lane_hold == null)
       | .why = (if $by[.content_id // ""] // {} | bumped then "bump"
                 elif .queue != null then "queue"
                 elif (.labels | map(ascii_downcase) | index("ready-for-claude")) then "ready-for-claude"
                 else "priority" end)]
    | sort_by([({"bump": 0, "queue": 1, "ready-for-claude": 2, "priority": 3}[.why]),
               (.queue == null), (.queue // 0), prank, .position])
  ' --arg repo "$1" --slurpfile info <(printf '%s\n' "$2")
}
