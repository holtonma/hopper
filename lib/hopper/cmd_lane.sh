# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Release-train lanes (rex-pair greenlight sessions that keep going):
# lane next picks the next item for a lane and, with --claim, claims it under a local lock
# so two lanes never take the same item. See docs/conductor.md.

# What a lane takes, in one place: lane next and hopper map both use these, so they agree.
# A lane takes the lane_todo items whose lane_hold is null. lane_hold is the label that holds
# an item back; when it has several, the first in this order.
LANE_JQ='
  def lane_hold: (.labels | map(ascii_downcase)) as $l
    | first(("owner-task", "needs-owner", "store-release", "wontfix")
            | select(. as $h | $l | index($h) != null)) // null;
  def lane_todo($repo): .items[] | select(.archived | not) | select(isdone | not)
    | select((.repo | ascii_downcase) == ($repo | ascii_downcase))
    | select(statusname == "todo");
'

cmd_lane() {
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  case "$sub" in
    next) cmd_lane_next "$@" ;;
    '' | --help | -h) cmd_help lane ;;
    *) usage_error "unknown lane command: $sub (see hopper lane --help)" ;;
  esac
}

# ---- the lock ----------------------------------------------------------------------------
# lock_take and lock_drop are in common.sh. HOPPER_LANE_TRACE=<file> appends one line per
# step, "<epoch> <pid> <event>", to see which lane held the lock when and how it got it.

LANE_LOCK_DIR=""
LANE_LOCK_HELD=0

lanes_dir() { printf '%s/hopper/lanes' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

lane_trace() { # EVENT
  [ -n "${HOPPER_LANE_TRACE:-}" ] || return 0
  { printf '%s %s %s\n' "$(date +%s)" "$$" "$1" >>"$HOPPER_LANE_TRACE"; } 2>/dev/null || true
}

# Also the exit trap, so it runs for a lane that never got the lock: lock_drop then does
# nothing, or removes a mark written just before a signal.
lane_unlock() {
  if [ "$LANE_LOCK_HELD" = 1 ]; then lane_trace release; fi
  LANE_LOCK_HELD=0
  lock_drop "$LANE_LOCK_DIR"
}

lane_lock() { # owner/repo
  local repo wait parent
  repo="$(lower "$1")"
  wait="${HOPPER_LANE_LOCK_WAIT:-60}"
  case "$wait" in '' | *[!0-9]*) usage_error "HOPPER_LANE_LOCK_WAIT takes whole seconds: $wait" ;; esac
  parent="$(lanes_dir)/${repo%%/*}"
  mkdir -p "$parent" || die "can't create $parent"
  LANE_LOCK_DIR="$parent/${repo#*/}.lock"
  trap 'lane_unlock' EXIT
  trap 'lane_unlock; exit 130' INT
  trap 'lane_unlock; exit 143' TERM
  lock_take "$LANE_LOCK_DIR" $((wait * 5))
  case $? in
    0) LANE_LOCK_HELD=1 ;;
    2) die "can't write in $LANE_LOCK_DIR" ;;
    *)
      lane_trace gave-up
      try_later "another lane is holding the lock for $1; try again in a minute."
      ;;
  esac
  lane_trace "lock $LOCK_HOW"
}

# ---- who has what --------------------------------------------------------------------------
# One file per claimed item, <lanes_dir>/<owner>/<repo>/<number>.json: {lane, ref, claimed_at,
# block}. block is the Rex pane that claimed it for itself, or null. Written by a claim, removed
# when the item leaves In progress. For hopper map, and block for hopper desk brief.

valid_lane() { # NAME
  [ "${#1}" -le 64 ] || return 1
  case "$1" in '' | -* | *[!A-Za-z0-9._:-]*) return 1 ;; esac
}

# The lane's name: the first valid one of NAME (--lane), rex-pair's lane number, the Rex pane
# and HOPPER_LANE; else nothing.
lane_name() { # [NAME]
  local n
  for n in "${1:-}" "${REX_PAIR_LANE:+lane-$REX_PAIR_LANE}" "${REX_BLOCK:-}" "${HOPPER_LANE:-}"; do
    if valid_lane "$n"; then
      printf '%s' "$n"
      return 0
    fi
  done
}

lane_records_dir() { printf '%s/%s' "$(lanes_dir)" "$(lower "$1")"; } # owner/repo

# Record that LANE (may be empty) has REF, in place of what that lane had in the same repo.
# The lock keeps two claims under one name from removing each other's record. Never fails the
# caller: a problem is a note on stderr.
lane_record_set() { # REF LANE
  local dir own f line block=""
  # A claim for another lane (--lane) says nothing about this pane.
  if [ "$2" = "$(lane_name)" ] && valid_lane "${REX_BLOCK:-}"; then block="$REX_BLOCK"; fi
  dir="$(lane_records_dir "${1%#*}")"
  own="$dir/${1##*#}.json"
  line="$(jq -cn --arg lane "$2" --arg ref "$1" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg block "$block" \
    '{lane: (if $lane == "" then null else $lane end), ref: $ref, claimed_at: $at,
      block: (if $block == "" then null else $block end)}')"
  if [ -z "$line" ] || ! mkdir -p "$dir" 2>/dev/null || ! lock_take "$dir/.lock" 45; then
    printf "hopper: couldn't record which lane has %s in %s.\n" "$1" "$dir" >&2
    return 0
  fi
  if ! { printf '%s\n' "$line" | publish "$own"; } 2>/dev/null; then
    printf "hopper: couldn't record which lane has %s in %s.\n" "$1" "$dir" >&2
  elif [ -n "$2" ]; then
    for f in "$dir"/*.json; do
      [ "$f" != "$own" ] && [ -f "$f" ] || continue
      [ "$(jq -r '.lane // empty' "$f" 2>/dev/null)" != "$2" ] || rm -f "$f"
    done
  fi
  lock_drop "$dir/.lock"
  return 0
}

# No lane has REF any more. Needs no lock: it touches no other record.
lane_record_clear() { # REF
  local f
  f="$(lane_records_dir "${1%#*}")/${1##*#}.json"
  [ -e "$f" ] || return 0
  rm -f "$f" 2>/dev/null || printf "hopper: couldn't remove the lane record %s; remove it by hand.\n" "$f" >&2
  return 0
}

# REPO's records as a JSON list, in no particular order. A damaged record, or one removed while
# this reads, is skipped. A record can outlive the claim: ask the board if the item is still In
# progress.
lane_records() { # owner/repo
  local f
  for f in "$(lane_records_dir "$1")"/*.json; do
    jq -c 'select(type == "object" and (.ref | type) == "string" and (.claimed_at | type) == "string"
                  and (.lane | type == "string" or . == null))
           | {lane, ref, claimed_at}' "$f" 2>/dev/null || true
  done | jq -sc .
}

# ---- picking -----------------------------------------------------------------------------

# The content IDs of REPO's items a lane may take, as a JSON list.
lane_candidate_ids() { # owner/repo
  pj "$LANE_JQ"'[lane_todo($repo) | select(lane_hold == null)
       | .content_id | select(. != null)]' --arg repo "$1"
}

# Comments and open PRs of the items in IDS-JSON, as one JSON list of nodes (100 per call).
lane_item_info() { # IDS-JSON owner/repo
  local ids="$1" n i chunk out rc all="[]"
  n="$(jq 'length' <<<"$ids")" || return 1
  i=0
  while [ "$i" -lt "$n" ]; do
    chunk="$(jq -c --argjson i "$i" '.[$i:$i + 100]' <<<"$ids")" || return 1
    rc=0
    out="$(gh_lane_items "$chunk")" || rc=$?
    [ "$rc" -ne "$GH_UNREACHABLE" ] ||
      try_later "can't reach GitHub to read the comments of $2's candidates; try again in a few minutes."
    [ "$rc" -eq 0 ] || die "can't read the comments of $2's candidates; check gh auth status and try again."
    jq -e '.data.nodes | type == "array"' >/dev/null 2>&1 <<<"$out" ||
      die "GitHub's answer about the comments of $2's candidates isn't what hopper expects; try again, and report it if it stays."
    # On stdin: comments can be longer than an argument may be.
    all="$(printf '%s\n' "$all" "$out" | jq -sc '.[0] + [.[1].data.nodes[] | select(. != null)]')" || return 1
    i=$((i + 100))
  done
  printf '%s\n' "$all"
}

# REPO's eligible items in lane order, each with why, bump, prep, owner_answers and pr, plus
# the internal fields claim needs (item_id, state, content_id).
lane_order() { # owner/repo INFO-JSON
  pj "$OPEN_PRS_JQ$LANE_JQ"'
    def body0: (.body // "") | gsub("\r"; "");
    def firstline: body0 | sub("^\\s+"; "") | split("\n")[0] // "" | sub("\\s+$"; "");
    def isprep: test("^Duet prep( \\(supersedes the one from [0-9]{4}-[0-9]{2}-[0-9]{2}\\))?:\\s*$");
    def ismachine: startswith("Duet prep") or startswith("Lane park:") or startswith("Train bump:")
      or startswith("Train revert:") or startswith("Train exclusion:") or startswith("Implemented in ") or startswith("Shipped")
      or test("^Merged in [0-9a-f]{7,40}\\.$")
      or startswith("No longer waiting:");
    def lines: split("\n")[];
    def verdict_line: [lines | capture("^[\\s>*_`-]*Verdict[*_]*:[*_`\\s]*(?<v>[A-Za-z0-9-]+)")] | .[0].v // null;
    def planned_line: [lines | capture("^[\\s>*_`-]*Planned at[*_]*:[*_`\\s]*(?<s>[0-9a-fA-F]{7,40})(?![0-9A-Za-z])")]
      | .[0].s // null;
    def label_verdict($labels): ($labels | map(ascii_downcase)) as $l
      | if ($l | index("ready-for-claude")) then "ready-for-claude"
        elif ($l | index("needs-owner")) then "needs-owner" else null end;
    def annotate($n):
      . as $it
      | [($n.comments.nodes // [])[] | select(. != null)]
      | to_entries | map({i: .key, at: (.value.createdAt // null), body: (.value | body0),
                          first: (.value | firstline)}) as $cs
      # The comment of a hold that ended says nothing about the bump before it.
      | ($cs | map(select(.first | startswith("No longer waiting:") | not)) | last) as $newest
      | ($cs | map(select(.first | isprep)) | last) as $prep
      | $it + {
          bump: (if $newest != null and ($newest.first | startswith("Train bump:"))
                 then {at: $newest.at, body: $newest.body} else null end),
          prep: (if $prep == null then null else {
                   at: $prep.at,
                   verdict: (($prep.body | verdict_line | if . then ascii_downcase else null end)
                             // label_verdict($it.labels)),
                   planned_at: ($prep.body | planned_line | if . then ascii_downcase else null end),
                   supersedes: ([$prep.first | capture("supersedes the one from (?<d>[0-9]{4}-[0-9]{2}-[0-9]{2})")]
                               | .[0].d // null)
                 } end),
          owner_answers: [$cs[] | select((.first | startswith("Owner answer:"))
                            or ($prep != null and .i > $prep.i and (.first | ismachine | not)))
                          | {at, body}],
          pr: (if $it.kind == "issue" then ($n.closedByPullRequestsReferences // {}) | open_pr($repo)
               else null end)
        };
    ($info[0] | map({key: (.id // ""), value: .}) | from_entries) as $by
    | [lane_todo($repo) | select(lane_hold == null)
       | annotate($by[.content_id // ""] // {})
       | .why = (if .bump != null then "bump"
                 elif .queue != null then "queue"
                 elif (.labels | map(ascii_downcase) | index("ready-for-claude")) then "ready-for-claude"
                 else "priority" end)
       | .claimed = false]
    | sort_by([({"bump": 0, "queue": 1, "ready-for-claude": 2, "priority": 3}[.why]),
               (.queue == null), (.queue // 0), prank, .position])
  ' --arg repo "$1" --slurpfile info <(printf '%s\n' "$2")
}

lane_public() {
  jq '{ref, kind, repo, number, title, url, labels, priority, status, queue, why, bump, prep,
       owner_answers, pr, claimed}'
}

# ---- lane next ---------------------------------------------------------------------------
cmd_lane_next() {
  local repo="" claim=false json=false lane="" ids info item
  while [ $# -gt 0 ]; do
    case "$1" in
      --claim) claim=true ;;
      --json) json=true ;;
      --lane)
        [ $# -ge 2 ] || usage_error "--lane needs a name."
        valid_lane "$2" || usage_error "--lane takes 1 to 64 letters, digits, dots, colons, - or _: $2"
        lane="$2"
        shift
        ;;
      -*) usage_error "unknown option for lane next: $1 (see hopper lane --help)" ;;
      *)
        [ -z "$repo" ] || usage_error "lane next takes one owner/repo."
        repo="$1"
        ;;
    esac
    shift
  done
  [ -n "$repo" ] || usage_error "usage: hopper lane next OWNER/REPO [--claim [--lane NAME]] [--json]"
  [ -z "$lane" ] || [ "$claim" = true ] || usage_error "--lane only goes with --claim."
  valid_repo "$repo" || usage_error "lane next takes owner/repo: $repo"

  # shellcheck disable=SC2034 # try_later (common.sh) reads it: a lane needn't stop for that
  LATER_EXIT=4

  # The claim writes an event. Building the program for that can take minutes, so it is done
  # before the lock, or other lanes would give up waiting. Without it the claim still works.
  [ "$claim" = false ] || cli_ready || true
  [ "$claim" = false ] || lane_lock "$repo"
  # Read the board only now, inside the lock: an earlier lane's claim is already on it.
  [ "$claim" = false ] || lane_trace board-read
  reload_project
  load_project
  [ "$claim" = false ] || lane_trace board-loaded
  ids="$(lane_candidate_ids "$repo")" || exit
  [ "$(jq 'length' <<<"$ids")" -gt 0 ] ||
    nothing "no item for a lane in $repo: nothing in Todo that a lane may take."
  info="$(lane_item_info "$ids" "$repo")" || exit
  item="$(lane_order "$repo" "$info" | jq -c '.[0]')" || exit
  # The pipe hides a lane_order that failed: then there is no answer at all, not even null.
  [ -n "$item" ] ||
    die "can't order the items of $repo, as GitHub's answer about them isn't what hopper expects; try again, and report it if it stays."
  [ "$item" != null ] || nothing "no item for a lane in $repo: nothing in Todo that a lane may take."
  if [ "$claim" = true ]; then
    claim_item "$item" "$(lane_name "$lane")"
    lane_trace claimed
    item="$(jq -c '.status = "In progress" | .claimed = true' <<<"$item")"
    lane_unlock
  fi
  if [ "$json" = true ]; then
    lane_public <<<"$item"
  else
    jq -r '"\(.priority // "-")  \(if .kind == "pr" then "PR " else "" end)\(.ref)  \(.title)"
      + (if (.labels | length) > 0 then "  [\(.labels | join(", "))]" else "" end)
      + "  (\(.status // "Todo"); \(.why))"
      + (if .pr then "  PR \(.pr.ref)" else "" end)
      + (if .claimed then "  claimed" else "" end)' <<<"$item"
  fi
}
