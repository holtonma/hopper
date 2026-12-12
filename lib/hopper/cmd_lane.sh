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
# A folder made with mkdir (atomic) holding pid.<holder's pid>. Stale locks are cleared with
# rm of the dead holder's pid file and rmdir, never rm -rf: if another lane took the lock
# over in between, its own pid file is there and rmdir fails harmlessly.

LANE_LOCK_DIR=""
LANE_LOCK_HELD=0

lanes_dir() { printf '%s/hopper/lanes' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

lane_unlock() {
  [ "$LANE_LOCK_HELD" = 1 ] || return 0
  rm -f "$LANE_LOCK_DIR/pid.$$"
  rmdir "$LANE_LOCK_DIR" 2>/dev/null
  LANE_LOCK_HELD=0
}

lane_lock() { # owner/repo
  local repo wait tries polls=0 nopid=0 f pid parent
  repo="$(lower "$1")"
  wait="${HOPPER_LANE_LOCK_WAIT:-60}"
  case "$wait" in '' | *[!0-9]*) usage_error "HOPPER_LANE_LOCK_WAIT takes whole seconds: $wait" ;; esac
  tries=$((wait * 5))
  parent="$(lanes_dir)/${repo%%/*}"
  mkdir -p "$parent" || die "can't create $parent"
  LANE_LOCK_DIR="$parent/${repo#*/}.lock"
  trap 'lane_unlock' EXIT
  trap 'lane_unlock; exit 130' INT
  trap 'lane_unlock; exit 143' TERM
  while :; do
    if mkdir "$LANE_LOCK_DIR" 2>/dev/null; then
      if ! : >"$LANE_LOCK_DIR/pid.$$"; then
        rmdir "$LANE_LOCK_DIR" 2>/dev/null
        die "can't write in $LANE_LOCK_DIR"
      fi
      LANE_LOCK_HELD=1
      return 0
    fi
    pid=""
    for f in "$LANE_LOCK_DIR"/pid.*; do
      [ -e "$f" ] || continue
      pid="${f##*/pid.}"
      break
    done
    polls=$((polls + 1))
    if [ -n "$pid" ]; then
      nopid=0
      if ! kill -0 "$pid" 2>/dev/null; then
        # The holder is gone: clear its lock and try again at once.
        rm -f "$LANE_LOCK_DIR/pid.$pid"
        rmdir "$LANE_LOCK_DIR" 2>/dev/null
        [ "$polls" -le "$tries" ] && continue
      fi
    else
      # Just made and its pid not written yet, or left half-made by a crash: give it 5 s.
      nopid=$((nopid + 1))
      if [ "$nopid" -gt 25 ]; then
        rmdir "$LANE_LOCK_DIR" 2>/dev/null
        nopid=0
      fi
    fi
    [ "$polls" -le "$tries" ] || die "another lane is holding the lock for $1; try again in a minute."
    sleep 0.2
  done
}

# ---- picking -----------------------------------------------------------------------------

# The content IDs of REPO's items a lane may take, as a JSON list.
lane_candidate_ids() { # owner/repo
  pj "$LANE_JQ"'[lane_todo($repo) | select(lane_hold == null)
       | .content_id | select(. != null)]' --arg repo "$1"
}

# Comments and open PRs of the items in IDS-JSON, as one JSON list of nodes (100 per call).
lane_item_info() { # IDS-JSON owner/repo
  local ids="$1" n i chunk out all="[]"
  n="$(jq 'length' <<<"$ids")" || return 1
  i=0
  while [ "$i" -lt "$n" ]; do
    chunk="$(jq -c --argjson i "$i" '.[$i:$i + 100]' <<<"$ids")" || return 1
    if ! out="$(gh_lane_items "$chunk" 2>/dev/null)" ||
      ! jq -e '.data.nodes | type == "array"' >/dev/null 2>&1 <<<"$out"; then
      die "can't read the comments of $2's candidates; check gh auth status and try again."
    fi
    all="$(jq -c --argjson out "$out" '. + [$out.data.nodes[] | select(. != null)]' <<<"$all")" || return 1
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
      or startswith("Train revert:") or startswith("Implemented in ") or startswith("Shipped");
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
      | ($cs | last) as $newest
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
    ($info | map({key: (.id // ""), value: .}) | from_entries) as $by
    | [lane_todo($repo) | select(lane_hold == null)
       | annotate($by[.content_id // ""] // {})
       | .why = (if .bump != null then "bump"
                 elif .queue != null then "queue"
                 elif (.labels | map(ascii_downcase) | index("ready-for-claude")) then "ready-for-claude"
                 else "priority" end)
       | .claimed = false]
    | sort_by([({"bump": 0, "queue": 1, "ready-for-claude": 2, "priority": 3}[.why]),
               (.queue == null), (.queue // 0), prank, .position])
  ' --arg repo "$1" --argjson info "$2"
}

lane_public() {
  jq '{ref, kind, repo, number, title, url, labels, priority, status, queue, why, bump, prep,
       owner_answers, pr, claimed}'
}

# ---- lane next ---------------------------------------------------------------------------
cmd_lane_next() {
  local repo="" claim=false json=false ids info item
  while [ $# -gt 0 ]; do
    case "$1" in
      --claim) claim=true ;;
      --json) json=true ;;
      -*) usage_error "unknown option for lane next: $1 (see hopper lane --help)" ;;
      *)
        [ -z "$repo" ] || usage_error "lane next takes one owner/repo."
        repo="$1"
        ;;
    esac
    shift
  done
  [ -n "$repo" ] || usage_error "usage: hopper lane next OWNER/REPO [--claim] [--json]"
  valid_repo "$repo" || usage_error "lane next takes owner/repo: $repo"

  [ "$claim" = false ] || lane_lock "$repo"
  # Read the board only now, inside the lock: an earlier lane's claim is already on it.
  reload_project
  load_project
  ids="$(lane_candidate_ids "$repo")" || exit
  [ "$(jq 'length' <<<"$ids")" -gt 0 ] ||
    nothing "no item for a lane in $repo: nothing in Todo that a lane may take."
  info="$(lane_item_info "$ids" "$repo")" || exit
  item="$(lane_order "$repo" "$info" | jq -c '.[0]')" || exit
  [ "$item" != null ] || nothing "no item for a lane in $repo: nothing in Todo that a lane may take."
  if [ "$claim" = true ]; then
    claim_item "$item"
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
