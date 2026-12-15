# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Commands that change the project or its issues: add, set, move,
# claim, status, done, shipped, hold, queue add/rm/clear.

valid_priority() { # P -> upper-case P0..P3, or a usage error
  local p
  p="$(printf '%s' "$1" | tr '[:lower:]' '[:upper:]')"
  case "$p" in P0 | P1 | P2 | P3) printf '%s' "$p" ;; *) usage_error "priority must be P0, P1, P2 or P3: $1" ;; esac
}

jget() { jq -r "$1 // empty" <<<"$2"; } # FILTER JSON

# An event for the map: the queue or the order changed. Never pushed. A caller that isn't a
# queue command turns it off with QUEUED_EVENT=false.
queued_event() { # owner/repo|"" REF|"" TEXT
  [ "${QUEUED_EVENT:-true}" = false ] || events_append queued "$(lower "$1")" "$2" "$3" "" false
}

# ---- add -------------------------------------------------------------------------------
# New items get Status Todo. Items already there keep their Status and Queue; --priority
# is applied to both, since it was asked for.
cmd_add() {
  local priority="" repo="" open=false dependabot=false refs=() r n rc
  while [ $# -gt 0 ]; do
    case "$1" in
      --priority)
        [ $# -ge 2 ] || usage_error "--priority needs a value."
        priority="$(valid_priority "$2")" || exit
        shift 2
        ;;
      --repo)
        [ $# -ge 2 ] || usage_error "--repo needs owner/repo."
        valid_repo "$2" || usage_error "--repo takes owner/repo: $2"
        repo="$2"
        shift 2
        ;;
      --open)
        open=true
        shift
        ;;
      --dependabot)
        dependabot=true
        shift
        ;;
      -*) usage_error "unknown option for add: $1 (see hopper add --help)" ;;
      *)
        refs+=("$1")
        shift
        ;;
    esac
  done
  if [ "$open" = true ] || [ "$dependabot" = true ] || [ -n "$repo" ]; then
    { [ "$open" = true ] || [ "$dependabot" = true ]; } && [ -n "$repo" ] && [ ${#refs[@]} -eq 0 ] ||
      usage_error "use either: hopper add REF... or: hopper add --repo owner/repo (--open | --dependabot)"
  else
    [ ${#refs[@]} -gt 0 ] || usage_error "add needs at least one issue or PR ref (see hopper add --help)"
  fi
  # Check every ref before changing anything.
  for r in ${refs[@]+"${refs[@]}"}; do parse_ref "$r"; done
  load_project
  if [ "$open" = true ] || [ "$dependabot" = true ]; then
    local nums="" more added=0
    if [ "$open" = true ]; then
      nums="$(gh_open_issues "$repo")" || die "can't list the open issues of $repo."
    fi
    if [ "$dependabot" = true ]; then
      more="$(gh_open_dependabot_prs "$repo")" || die "can't list the open pull requests of $repo."
      nums="$nums $more"
    fi
    local stopped=0
    for n in $nums; do
      item_json "$repo#$n" >/dev/null && continue
      # In a subshell, so that a lock it can't get, or any failure, stops the loop but not the event
      # for what was added before it (#223). 10: added. 11: added, but a later write failed (#229).
      rc=0
      (
        add_one "$repo#$n" "$priority" || exit 11
        [ "$ADDED_NEW" = false ] || exit 10
      ) || rc=$?
      case "$rc" in
        0) ;;
        10) added=$((added + 1)) ;;
        11)
          added=$((added + 1))
          stopped=1
          break
          ;;
        *)
          stopped="$rc"
          break
          ;;
      esac
    done
    [ "$added" -eq 0 ] || queued_event "$repo" "" "$added added from $repo"
    say "$added added from $repo."
    [ "$stopped" -eq 0 ] || exit "$stopped"
    return 0
  fi
  for r in "${refs[@]}"; do
    parse_ref "$r"
    rc=0
    add_one "$REF" "$priority" || rc=$?
    [ -z "$ADDED_WHAT" ] || queued_event "$REF_REPO" "$REF" "$ADDED_WHAT"
    [ "$rc" -eq 0 ] || exit "$rc"
  done
}

# Sets ADDED_WHAT to what it changed, for the event; empty when nothing. ADDED_NEW: was it added?
# Returns 1 when it added the item and a later write failed: both are set then, and the error says what
# is left to do. Any other failure exits, with nothing added.
ADDED_WHAT=""
ADDED_NEW=false
add_one() { # CANONICAL-REF PRIORITY|""
  local ref="$1" item iid cid pid added was fix="hopper set $1 --priority $2"
  ADDED_WHAT=""
  ADDED_NEW=false
  item="$(item_json "$ref")" || item=""
  if [ -n "$item" ]; then
    iid="$(jget .item_id "$item")"
  else
    pid="$(project_id)" || exit
    cid="$(gh_item_id "${ref%#*}" "${ref##*#}")" && [ -n "$cid" ] ||
      die "can't find issue or PR $ref. Check the ref and that gh can see the repo."
    cid="${cid#* }"
    need_option Status Todo >/dev/null || exit
    [ -z "$2" ] || { need_field Priority && need_option Priority "$2"; } >/dev/null || exit
    # An item with no Status counts as Todo, so a lane could claim it before its first Status is
    # written, and lose it to that Todo. Hence the lane lock around both, for this item only.
    lane_lock "${ref%#*}"
    added="$(gh_add_item "$pid" "$cid")" && [ -n "$added" ] || die "couldn't add $ref to the project."
    iid="${added%% *}"
    # Added by someone else since the board was read, and moved on: that Status stays.
    was="${added#* }"
    case "$(lower "$was")" in
      "in progress" | "needs you" | "in review" | "done") ;;
      *)
        ADDED_NEW=true
        ADDED_WHAT="$ref added"
        # In a subshell, as is the priority below: it is on the board now, whatever fails (#229).
        (set_status "$iid" Todo) || {
          lane_unlock
          case "$(lower "$was")" in
            "") was="but without a Status, which counts as Todo." ;;
            todo) was="and its Status was Todo already." ;;
            *) was="but its Status is still $was. If nobody has taken it, set it with: hopper status $ref todo." ;;
          esac
          printf 'hopper: %s was added, %s%s\n' "$ref" "$was" "${2:+ Set its priority with: $fix}" >&2
          return 1
        }
        ;;
    esac
    lane_unlock
  fi
  if [ "$ADDED_NEW" = false ]; then
    if [ -n "$2" ]; then
      (set_priority "$iid" "$2") ||
        die "$ref was on the board already, but its priority wasn't set. Set it with: $fix"
      ADDED_WHAT="$ref: priority $2"
    fi
    if [ "$(jget .archived "$item")" = true ]; then
      say "already present, archived: $ref${2:+ (priority $2)}. Unarchive it on the board to see it here."
    else
      say "already present: $ref${2:+ (priority $2)}"
    fi
    return 0
  fi
  [ -z "$2" ] || (set_priority "$iid" "$2") || {
    printf 'hopper: %s was added, but without its priority. Set it with: %s\n' "$ref" "$fix" >&2
    return 1
  }
  ADDED_WHAT="$ref added${2:+ (priority $2)}"
  say "added: $ref${2:+ (priority $2)}"
  return 0 # not what say returned: a message that can't be written is no failed add
}

# ---- set -------------------------------------------------------------------------------
cmd_set() {
  local ref="" priority="" item
  while [ $# -gt 0 ]; do
    case "$1" in
      --priority)
        [ $# -ge 2 ] || usage_error "--priority needs a value."
        priority="$(valid_priority "$2")" || exit
        shift 2
        ;;
      -*) usage_error "unknown option for set: $1 (see hopper set --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "set takes one issue ref."
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] && [ -n "$priority" ] || usage_error "usage: hopper set REF --priority P0..P3"
  parse_ref "$ref"
  load_project
  item="$(need_item "$REF")" || exit
  set_priority "$(jget .item_id "$item")" "$priority"
  queued_event "$REF_REPO" "$REF" "$REF: priority $priority"
  say "$REF: priority $priority"
}

# ---- move ------------------------------------------------------------------------------
# Moves REF in GitHub's manual order and gives it the other item's priority, so the
# priority order and the position order agree. --top keeps REF's priority.
cmd_move() {
  local ref="" where="" other="" item oitem iid oid after="" pid oprio
  while [ $# -gt 0 ]; do
    case "$1" in
      --before | --after)
        [ -z "$where" ] || usage_error "use one of --before, --after or --top."
        [ $# -ge 2 ] || usage_error "$1 needs an issue ref."
        where="${1#--}"
        other="$2"
        shift 2
        ;;
      --top)
        [ -z "$where" ] || usage_error "use one of --before, --after or --top."
        where=top
        shift
        ;;
      -*) usage_error "unknown option for move: $1 (see hopper move --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "move takes one issue ref to move."
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] && [ -n "$where" ] || usage_error "usage: hopper move REF (--before REF2 | --after REF2 | --top)"
  parse_ref "$ref"
  ref="$REF"
  if [ -n "$other" ]; then
    parse_ref "$other"
    other="$REF"
    [ "$(lower "$ref")" != "$(lower "$other")" ] || usage_error "can't move $ref relative to itself."
  fi
  lock_and_load_board
  pid="$(project_id)" || exit
  item="$(need_item "$ref")" || exit
  iid="$(jget .item_id "$item")"
  if [ "$where" = top ]; then
    gh_move "$pid" "$iid" || die "couldn't move $ref."
    queued_event "${ref%#*}" "$ref" "$ref moved to the top"
    say "moved $ref to the top"
    return 0
  fi
  oitem="$(need_item "$other")" || exit
  oid="$(jget .item_id "$oitem")"
  if [ "$where" = after ]; then
    after="$oid"
  else
    # The item just above OTHER in the full manual order, not counting REF itself.
    after="$(pj '[.items | sort_by(.position)[] | select(.item_id != $me)]
                 | (map(.item_id) | index($o)) as $i
                 | if $i == null or $i == 0 then empty else .[$i - 1].item_id end' \
      -r --arg me "$iid" --arg o "$oid")"
  fi
  gh_move "$pid" "$iid" "$after" || die "couldn't move $ref."
  oprio="$(jget .priority "$oitem")"
  if [ "$oprio" != "$(jget .priority "$item")" ]; then
    if [ -n "$oprio" ]; then
      set_priority "$iid" "$oprio"
    else
      local fid
      fid="$(need_field Priority)" || exit
      gh_clear "$pid" "$iid" "$fid" || die "couldn't clear the priority of $ref."
    fi
  fi
  queued_event "${ref%#*}" "$ref" "$ref moved $where $other"
  say "moved $ref $where $other (priority ${oprio:--})"
}

# ---- claim / status / done / shipped ---------------------------------------------------
# The issue's open/closed state follows the Status: Done closes it, and Todo, In progress and
# Needs you reopen it. A reopen goes before the Status write, so a project's "Item reopened"
# workflow doesn't get the last word; a close goes after it. NOTES collects what was done
# for the closing message.
NOTES=""
note() { NOTES="${NOTES:+$NOTES, }$1"; }

# Pull requests are never closed or reopened by hopper: closing a Dependabot PR loses it.
is_pr() { [ "$(jget .kind "$1")" = pr ]; } # ITEM-JSON

# A comment on the issue or PR named by REF_REPO/REF_NUM.
comment_on() { # ITEM-JSON BODY
  if is_pr "$1"; then
    gh_pr_comment "$REF_REPO" "$REF_NUM" "$2"
  else
    gh_comment "$REF_REPO" "$REF_NUM" "$2"
  fi
}

reopen_if_closed() { # STATE
  [ "$1" = CLOSED ] || return 0
  gh_reopen_issue "$REF_REPO" "$REF_NUM" || die "couldn't reopen $REF on GitHub; nothing was changed."
  note reopened
}

# Close as completed if open. A failed close that left the issue closed anyway (a project's
# auto-close workflow got there first) is fine.
close_if_open() { # STATE WHAT-WAS-DONE
  [ "$1" = OPEN ] || return 0
  if ! gh_close_issue "$REF_REPO" "$REF_NUM"; then
    if [ "$(gh_issue_state "$REF_REPO" "$REF_NUM" 2>/dev/null)" != CLOSED ]; then
      [ -z "$GH_CLOSE_ERR" ] || printf '%s\n' "$GH_CLOSE_ERR" >&2
      die "$2, but couldn't close the issue on GitHub."
    fi
  fi
  note closed
}

wants_open() { # STATUS-NAME
  case "$1" in Todo | "In progress" | "Needs you") return 0 ;; esac
  return 1
}

# Take ITEM off the queue only if it is on it: queue_remove renumbers the rest either way.
unqueue() { # ITEM-JSON
  [ -n "$(jget .queue "$1")" ] || return 1
  QUEUED_EVENT=false queue_remove "$(jget .item_id "$1")"
}

cmd_claim() {
  local ref="" lane="" force=false item has
  while [ $# -gt 0 ]; do
    case "$1" in
      --lane)
        [ $# -ge 2 ] || usage_error "--lane needs a name."
        valid_lane "$2" || usage_error "--lane takes 1 to 64 letters, digits, dots, colons, - or _: $2"
        lane="$2"
        shift 2
        ;;
      --force)
        force=true
        shift
        ;;
      -*) usage_error "unknown option for claim: $1 (see hopper claim --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "claim takes one issue ref (see hopper claim --help)"
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] || usage_error "claim takes one issue ref (see hopper claim --help)"
  parse_ref "$ref"
  lane="$(lane_name "$lane")"
  # As in lane next: the Go program is built before the lock, and the board is read inside it.
  events_ready
  lane_lock "$REF_REPO"
  reload_project
  load_project
  item="$(need_item "$REF")" || exit
  has="$(lane_record_lane "$REF")"
  # .status, not .board_status: a closed issue is Done, whatever column it was left in.
  if [ "$force" = false ] && [ -n "$has" ] && [ "$has" != "$lane" ] &&
    [ "$(jget '.status // "" | ascii_downcase' "$item")" = "in progress" ]; then
    die "$REF is In progress for $has; pick another item, or take it over with hopper claim $REF --force."
  fi
  claim_item "$item" "$lane"
  lane_unlock
  say "$REF: In progress, assigned to you${NOTES:+ ($NOTES)}"
}

# In progress and assigned to you, for a loaded item. Sets REF, REF_REPO and REF_NUM from the
# item and NOTES to what it did, and records who has it, with an event; prints nothing (lane
# next --json relies on that).
claim_item() { # ITEM-JSON [LANE]
  local item="$1" lane="${2:-}"
  NOTES=""
  REF_REPO="$(jget .repo "$item")"
  REF_NUM="$(jget .number "$item")"
  REF="$REF_REPO#$REF_NUM"
  need_option Status "In progress" >/dev/null || exit
  if is_pr "$item"; then
    set_status "$(jget .item_id "$item")" "In progress"
    gh_pr_assign_me "$REF_REPO" "$REF_NUM" || die "set $REF to In progress, but couldn't assign it to you."
  else
    reopen_if_closed "$(jget .state "$item")"
    set_status "$(jget .item_id "$item")" "In progress"
    gh_assign_me "$REF_REPO" "$REF_NUM" || die "set $REF to In progress, but couldn't assign it to you."
  fi
  lane_record_set "$REF" "$lane"
  events_append claimed "$(lower "$REF_REPO")" "$REF" "$REF claimed${lane:+ by $lane}" "" false
}

# The event of a Needs you item (REF), for the owner's desk. Never fails the command.
parked_event() { # STATUS-NAME COMMENT REASON DUPLICATE-OF
  [ "$1" = "Needs you" ] || return 0
  events_append parked "$(lower "$REF_REPO")" "$REF" "$(event_text "${2:-$REF needs you}")" "" "" \
    "$(park_more "$3" "$4")"
}

# What else a parked event says; nothing when neither is known. Both are checked before: a code, a ref.
park_more() { # REASON DUPLICATE-OF
  [ -z "$2" ] || { printf '{"reason":"duplicate","duplicate_of":"%s"}' "$2" && return 0; }
  event_reason "$1"
}

# Why hopper itself parks an item, for park_excluded (cmd_depart.sh); the --reason of everyone else.
PARK_CODE=""

# true: cmd_status says on fd 3, with "true", that it has written the status. For park_excluded
# (cmd_depart.sh), which has to know that even when the command fails after it.
STATUS_TO_FD3=false
# true: cmd_status leaves an item that somebody has (In progress or Needs you) as it is, and only posts
# the comment; on fd 3 that counts as written. For revert_car (cmd_depart.sh), which may come late.
# Then fd 3 says "reopened" too, before the Status is written, when the issue had to be reopened: a
# workflow of the project can make it In progress for that. With STATUS_REOPENED=true, for the next try,
# In progress with no lane's record may be that or somebody's own doing: it stays, and the comment says so.
STATUS_KEEP_TAKEN=false
STATUS_REOPENED=false

cmd_status() {
  local ref="" slug="" comment="" no_close=false name item state reason="$PARK_CODE" duplicate=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --comment)
        [ $# -ge 2 ] || usage_error "--comment needs text."
        comment="$2"
        shift 2
        ;;
      --reason)
        [ $# -ge 2 ] || usage_error "--reason needs a value."
        case "$2" in
          question | audits | limit | owner-step | not-ready) reason="$2" ;;
          *) usage_error "--reason takes question, audits, limit, owner-step or not-ready: $2" ;;
        esac
        shift 2
        ;;
      --duplicate-of)
        [ $# -ge 2 ] && [ -n "$2" ] || usage_error "--duplicate-of needs an issue ref."
        duplicate="$2"
        shift 2
        ;;
      --no-close)
        no_close=true
        shift
        ;;
      -*) usage_error "unknown option for status: $1 (see hopper status --help)" ;;
      *)
        if [ -z "$ref" ]; then
          ref="$1"
        elif [ -z "$slug" ]; then
          slug="$1"
        else
          usage_error "usage: hopper status REF STATUS [--comment TEXT] [--no-close]"
        fi
        shift
        ;;
    esac
  done
  [ -n "$ref" ] && [ -n "$slug" ] || usage_error "usage: hopper status REF STATUS [--comment TEXT] [--no-close]"
  name="$(status_name "$slug")" || exit
  [ "$name" != Waiting ] || usage_error "an item waits for other items: use hopper hold REF --until REF2."
  [ "$no_close" = false ] || [ "$name" = Done ] || usage_error "--no-close only goes with done."
  [ -z "$reason" ] || [ "$name" = "Needs you" ] || usage_error "--reason only goes with needs-you."
  if [ -n "$duplicate" ]; then
    case "$name" in "Needs you" | Done) ;; *) usage_error "--duplicate-of only goes with needs-you or done." ;; esac
    [ -z "$reason" ] || usage_error "use either --reason or --duplicate-of."
    parse_ref "$duplicate"
    duplicate="$REF"
  fi
  parse_ref "$ref"
  [ "$(lower "$REF")" != "$(lower "$duplicate")" ] || usage_error "$REF can't be a duplicate of itself."
  # The lane lock, until the comment is there: a claim then sees all of this change or none of it.
  # Only Needs you and a duplicate have an event, so only they need the Go program built before the lock.
  { [ "$name" != "Needs you" ] && [ -z "$duplicate" ]; } || events_ready
  lane_lock "$REF_REPO"
  load_project
  item="$(need_item "$REF")" || exit
  need_option Status "$name" >/dev/null || exit
  # .status, not .board_status: a closed issue is Done, whatever column it was left in.
  state="$(jget .status "$item")"
  if [ "$STATUS_KEEP_TAKEN" = true ]; then
    case "$(lower "$state")" in
      "in progress" | "needs you")
        [ "$STATUS_TO_FD3" = false ] || printf true >&3
        if [ "$STATUS_REOPENED" = true ] && [ "$(lower "$state")" = "in progress" ] && ! lane_has_record "$REF"; then
          printf "hopper: %s is In progress, but no lane is known to have it; if nobody does, run hopper status %s todo.\n" "$REF" "$REF" >&2
          [ -z "$comment" ] || comment="$comment

This issue is In progress, but no lane is known to have it: a workflow of the project may have set that when the issue was reopened. If nobody has it, run \`hopper status $REF todo\`."
        fi
        [ -z "$comment" ] || comment_on "$item" "$comment" ||
          die "left $REF as it is ($state), but couldn't post the comment."
        lane_unlock
        say "$REF: left as it is ($state)"
        return 0
        ;;
    esac
  fi
  state="$(jget .state "$item")"
  if wants_open "$name" && ! is_pr "$item"; then
    reopen_if_closed "$state"
    [ "$STATUS_KEEP_TAKEN" = false ] || [ "$state" != CLOSED ] || printf 'reopened ' >&3
  fi
  set_status "$(jget .item_id "$item")" "$name"
  [ "$STATUS_TO_FD3" = false ] || printf true >&3
  [ "$name" = "In progress" ] || lane_record_clear "$REF"
  [ -z "$duplicate" ] || events_append duplicate "$(lower "$REF_REPO")" "$REF" "$REF is a duplicate of $duplicate" \
    "" false "$(printf '{"duplicate_of":"%s"}' "$duplicate")"
  if [ -n "$comment" ]; then
    if ! comment_on "$item" "$comment"; then
      parked_event "$name" "$comment" "$reason" "$duplicate" # the item has left the queue: the owner must still hear of it
      die "set $REF to $name, but couldn't post the comment."
    fi
    note commented
  fi
  if [ "$name" = Done ] && [ "$no_close" = false ] && ! is_pr "$item"; then
    close_if_open "$state" "set $REF to Done"
  fi
  if [ "$name" = Todo ]; then
    state="$(jq -r "$WAITING_JQ"'.repo as $r | [open_blockers[].ref] | short_refs($r)' <<<"$item")"
    [ -z "$state" ] || note "still waiting for $state; hopper hold $REF --clear ends that"
  fi
  parked_event "$name" "$comment" "$reason" "$duplicate"
  lane_unlock
  say "$REF: $name${NOTES:+ ($NOTES)}"
}

# In review, off the queue, and the PR noted on the issue.
cmd_done() {
  local ref="" pr="" item note=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --pr)
        [ $# -ge 2 ] || usage_error "--pr needs a number or URL."
        pr="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for done: $1 (see hopper done --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "done takes one issue ref."
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] || usage_error "usage: hopper done REF [--pr N|URL]"
  parse_ref "$ref"
  if [ -n "$pr" ]; then
    case "$pr" in
      https://*) note="$pr" ;;
      '#'[1-9]*) note="$REF_REPO$pr" ;;
      [1-9]*) note="$REF_REPO#$pr" ;;
      *) usage_error "--pr takes a PR number or URL: $pr" ;;
    esac
    case "$note" in *[[:space:]]*) usage_error "--pr takes a PR number or URL: $pr" ;; esac
  fi
  events_ready
  lane_lock "$REF_REPO" # as in cmd_status
  load_project
  item="$(need_item "$REF")" || exit
  set_status "$(jget .item_id "$item")" "In review"
  lane_record_clear "$REF"
  unqueue "$item" || true
  if [ -n "$note" ]; then
    comment_on "$item" "Implemented in $note." || die "set $REF to In review, but couldn't post the PR note."
  fi
  events_append in-review "$(lower "$REF_REPO")" "$REF" "$REF is In review${note:+: $note}"
  lane_unlock
  if [ -n "$note" ]; then
    say "$REF: In review, PR $note (the issue stays open until the PR merges or you run hopper shipped $REF)"
  else
    say "$REF: In review (the issue stays open; run hopper shipped $REF when it's live)"
  fi
}

# It's live: Done, off the queue, a shipping comment, closed. Every step is skipped when it
# is already true, so running it again after a failure finishes the job, and running it on
# a shipped issue changes nothing.
cmd_shipped() {
  local ref="" sha="" comment="" merged=false stale=false verb=shipped item view state line body found
  while [ $# -gt 0 ]; do
    case "$1" in
      --commit | --comment)
        [ $# -ge 2 ] || usage_error "$1 needs a value."
        if [ "$1" = --commit ]; then sha="$2"; else comment="$2"; fi
        shift 2
        ;;
      --merged)
        merged=true
        shift
        ;;
      -*) usage_error "unknown option for shipped: $1 (see hopper shipped --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "shipped takes one issue ref."
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] || usage_error "usage: hopper shipped REF [--commit SHA [--merged]] [--comment TEXT]"
  if [ -n "$sha" ]; then
    [[ "$sha" =~ ^[0-9a-fA-F]{7,40}$ ]] || usage_error "--commit takes a commit SHA (7 to 40 hex digits): $sha"
    sha="$(lower "$sha")"
  fi
  # For a repo with nowhere to deploy: merged is all it is.
  if [ "$merged" = true ]; then
    [ -n "$sha" ] || usage_error "--merged needs the merge commit: --commit SHA."
    verb=merged
  fi
  parse_ref "$ref"
  lane_lock "$REF_REPO" # as in cmd_status; this writes no event
  # A train has loaded the board long before. A lane can have claimed the item since, even a Done one,
  # so without a new answer the Status is written whatever the old one says.
  if [ -z "$PROJECT" ]; then
    load_project
  else
    refresh_project || stale=true
  fi
  item="$(need_item "$REF")" || exit
  need_option Status Done >/dev/null || exit
  # Read before any write: the comments say whether shipping was already noted, and the
  # state is fresher than the project's.
  if is_pr "$item"; then
    view="$(gh_pr_view "$REF_REPO" "$REF_NUM" 2>/dev/null)"
  else
    view="$(gh_issue_view "$REF_REPO" "$REF_NUM" 2>/dev/null)"
  fi &&
    state="$(jq -r '.state // empty' <<<"$view" 2>/dev/null)" && [ -n "$state" ] ||
    die "can't read $REF's comments and state on GitHub. Nothing was changed."
  if [ -n "$sha" ]; then line="$([ "$verb" = merged ] && echo Merged || echo Shipped) in $sha."; else line="Shipped."; fi
  found="$(jq -r --arg sha "$sha" '
    [.comments[]? | (.body // "") | split("\n") | (.[0] // "") | gsub("^\\s+|\\s+$"; "") | ascii_downcase
     | select(if $sha != "" then . == "shipped in \($sha)." or . == "merged in \($sha)."
              else . == "shipped." or test("^(shipped|merged) in [0-9a-f]{7,40}\\.$") end)]
    | length > 0' <<<"$view")" || die "can't read $REF's comments on GitHub. Nothing was changed."

  if [ "$stale" = true ] || [ "$(jget '.board_status // "" | ascii_downcase' "$item")" != "done" ]; then
    set_status "$(jget .item_id "$item")" Done
    note Done
  fi
  lane_record_clear "$REF"
  if unqueue "$item"; then note "off the queue"; fi
  if [ "$found" != true ]; then
    body="$line"
    [ -z "$comment" ] || body="$(printf '%s\n\n%s' "$line" "$comment")"
    comment_on "$item" "$body" ||
      die "couldn't post the shipping comment on $REF. Run hopper shipped again to finish."
    if [ -n "$sha" ]; then note "$verb in $sha"; else note "shipping noted"; fi
  fi
  is_pr "$item" || close_if_open "$state" "$REF is Done and its shipping is noted"
  lane_unlock # what follows only comments on other items
  if [ -z "$NOTES" ]; then
    if is_pr "$item"; then
      say "$REF: already shipped (Done, shipping comment found)"
    else
      say "$REF: already shipped (Done, closed, shipping comment found)"
    fi
  else
    say "$REF: ${NOTES/closed/issue closed}"
  fi
  # They are Todo already, so this is never a failure to ship.
  (release_waiting "$item") ||
    printf "hopper: couldn't note on every item that waited for %s that it can go on; they are back in Todo anyway.\n" "$REF" >&2
  return 0
}

# ---- hold ------------------------------------------------------------------------------
# An item waits through GitHub's "blocked by" links: see normalize_project. Items are compared
# by their issue IDs, so the casing of a ref never matters.
cmd_hold() {
  local ref="" until=false clear=false deps=() r item iid dep did ids="[]" new="[]" left
  while [ $# -gt 0 ]; do
    case "$1" in
      --until) until=true ;;
      --clear) clear=true ;;
      -*) usage_error "unknown option for hold: $1 (see hopper hold --help)" ;;
      *)
        if [ "$until" = true ]; then
          deps+=("$1")
        else
          [ -z "$ref" ] || usage_error "hold takes one issue ref before --until."
          ref="$1"
        fi
        ;;
    esac
    shift
  done
  if [ -z "$ref" ] || [ "$until" = "$clear" ] || { [ "$until" = true ] && [ ${#deps[@]} -eq 0 ]; }; then
    usage_error "usage: hopper hold REF (--until REF2 [REF3...] | --clear)"
  fi
  for r in ${deps[@]+"${deps[@]}"}; do parse_ref "$r"; done
  parse_ref "$ref"
  [ "$clear" = true ] || lane_lock "$REF_REPO" # it can set Todo: as in cmd_status
  load_project
  item="$(need_item "$REF")" || exit
  REF="$(jget .ref "$item")"
  iid="$(jget .content_id "$item")"
  if [ "$clear" = true ]; then
    hold_clear "$item"
    return
  fi

  # Check everything before the first write.
  ! is_pr "$item" || die "$REF is a pull request, and GitHub can only link issues; hold the issue it closes."
  [ "$(jget '.status // "" | ascii_downcase' "$item")" != "done" ] || die "$REF is already done, so it can't wait."
  need_option Status Todo >/dev/null || exit
  for r in "${deps[@]}"; do
    dep="$(need_item "$r")" || exit
    r="$(jget .ref "$dep")"
    did="$(jget .content_id "$dep")"
    [ "$did" != "$iid" ] || usage_error "$REF can't wait for itself."
    ! is_pr "$dep" || die "$r is a pull request, and GitHub can only link issues; wait for the issue it closes."
    [ "$(jget '.status // "" | ascii_downcase' "$dep")" != "done" ] ||
      die "$r is already done, so there is nothing to wait for."
    [ "$(hold_reaches "$did" "$iid")" = false ] ||
      die "$REF can't wait for $r: $r already waits for $REF (directly or through others)."
    ids="$(jq -c --arg id "$did" --arg ref "$r" 'if any(.[]; .id == $id) then . else . + [{id: $id, ref: $ref}] end' <<<"$ids")"
  done
  new="$(jq -c "$WAITING_JQ"'[open_blockers[].id] as $have | $ids | map(select(.id as $i | $have | index([$i]) | not))' \
    --argjson ids "$ids" <<<"$item")" || die "couldn't work out what $REF waits for already."

  while IFS=' ' read -r did r; do
    [ -n "$did" ] || continue
    gh_block "$iid" "$did" ||
      die "couldn't link $REF to $r on GitHub, so its Status wasn't changed. Run hopper hold again to finish."
  done < <(jq -r '.[] | "\(.id) \(.ref)"' <<<"$new")
  [ "$(jget '.board_status // "" | ascii_downcase' "$item")" = todo ] || set_status "$(jget .item_id "$item")" Todo
  lane_record_clear "$REF"
  left="$(jq -r "$WAITING_JQ"'.repo as $r | [open_blockers[].ref] + ($new | map(.ref)) | short_refs($r)' \
    --argjson new "$new" <<<"$item")"
  lane_unlock
  say "$REF: Waiting for $left (back to Todo by itself after that)"
}

# true when the issue FROM waits for TO, through any number of open links. The visited set only
# grows, so a loop made on GitHub's own page ends too.
hold_reaches() { # FROM-ID TO-ID
  pj '([.items[] | select(.content_id != null) | {key: .content_id, value: [open_blockers[].id]}] | from_entries) as $next
    | def grow: . as $s | ($s + [$s[] | ($next[.] // [])[]] | unique)
        | if length == ($s | length) then . else grow end;
      [$from] | grow | index([$to]) != null' --arg from "$1" --arg to "$2"
}

hold_clear() { # ITEM-JSON
  local iid open id r
  iid="$(jget .content_id "$1")"
  open="$(jq -r "$WAITING_JQ"'open_blockers[] | "\(.id) \(.ref)"' <<<"$1")"
  if [ -z "$open" ]; then
    say "$REF isn't waiting for anything."
    return 0
  fi
  while IFS=' ' read -r id r; do
    gh_unblock "$iid" "$id" || die "couldn't remove the link from $REF to $r on GitHub. Run hopper hold $REF --clear again to finish."
  done <<<"$open"
  say "$REF: no longer waiting ($(jq -r '.board_status // "Todo"' <<<"$1"))"
}

# A comment on each item that waited for the shipped ITEM and has no open blocker left. The same
# comment is never posted twice, so a rerun, or the next car of the same train, adds nothing.
release_waiting() { # ITEM-JSON
  local me ids items info todo ref repo num line failed=0
  local waited='.items[] | select((.archived | not) and .state == "OPEN")
    | select((.board_status // "Todo" | ascii_downcase) == "todo")
    | select(any((.blockers // [])[]; .id == $me))'
  me="$(jget .content_id "$1")"
  [ -n "$me" ] && [ -n "$(pj "$waited | .ref" --arg me "$me")" ] || return 0
  # Read again: the cars of a train close together, and the loaded board may be from before.
  reload_project
  load_project
  items="$(pj "[$waited"' | select(all(open_blockers[]; .id == $me))
    | {ref, repo, number, content_id,
       line: ([.blockers[].ref] | sort_by(split("#") as [$r, $n] | [$r, ($n | tonumber)])
              | "No longer waiting: \(if length > 1 then (.[:-1] | join(", ")) + " and " + .[-1] else .[0] end) shipped.")}]' \
    --arg me "$me")" || return 1
  ids="$(jq -c 'map(.content_id)' <<<"$items")" || return 1
  [ "$ids" != '[]' ] || return 0
  info="$(lane_item_info "$ids" "$REF" 2>/dev/null)" || return 1
  # From a file: comments can be longer than an argument may be.
  todo="$(jq -r --slurpfile info <(printf '%s\n' "$info") '.[] | . as $it
    | select(any($info[0][] | select(.id == $it.content_id) | (.comments.nodes // [])[] | select(. != null);
                 (.body // "" | gsub("\r"; "") | split("\n")[0]) == $it.line) | not)
    | [.ref, .repo, (.number | tostring), .line] | @tsv' <<<"$items")" || return 1
  while IFS=$'\t' read -r ref repo num line; do
    [ -n "$ref" ] || continue
    if gh_comment "$repo" "$num" "$line"; then
      say "$ref: no longer waiting, back to Todo"
    else
      failed=1
    fi
  done <<<"$todo"
  return "$failed"
}

# ---- queue add / rm / clear ------------------------------------------------------------
cmd_queue() {
  local sub="${1:-}"
  case "$sub" in
    add | rm | clear) shift ;;
    --help | -h) cmd_help queue ;;
    *) usage_error "unknown queue command: $sub (show, add, rm, clear)" ;;
  esac
  case "$sub" in
    add) queue_add "$@" ;;
    rm) queue_rm "$@" ;;
    clear)
      [ $# -eq 0 ] || usage_error "queue clear takes no arguments."
      lock_and_load_board
      local ids id n=0
      ids="$(pj '.items | queue_order | .[].item_id' -r)"
      for id in $ids; do
        set_queue "$id" ""
        n=$((n + 1))
      done
      [ "$n" -eq 0 ] || queued_event "" "" "queue cleared ($n items)"
      say "queue cleared"
      ;;
  esac
}

queue_add() {
  local front=false
  if [ "${1:-}" = --front ]; then
    front=true
    shift
  fi
  [ $# -gt 0 ] || usage_error "queue add needs at least one issue ref."
  local r refs=() max item q
  for r in "$@"; do
    parse_ref "$r"
    refs+=("$REF")
  done
  lock_and_load_board
  # Check all before writing any.
  for r in "${refs[@]}"; do need_item "$r" >/dev/null || exit; done
  if [ "$front" = true ]; then
    queue_front "${refs[@]}"
    return
  fi
  max="$(pj '[.items[].queue // 0] | max // 0 | floor' -r)"
  for r in "${refs[@]}"; do
    item="$(item_json "$r")"
    q="$(jget '.queue | if . == null then null else floor end' "$item")"
    if [ -n "$q" ]; then
      say "already queued: $r (at $q)"
      continue
    fi
    max=$((max + 1))
    set_queue "$(jget .item_id "$item")" "$max"
    # Later refs in this call see the new value.
    PROJECT="$(jq -c --arg id "$(jget .item_id "$item")" --argjson q "$max" \
      '.items |= map(if .item_id == $id then .queue = $q else . end)' <<<"$PROJECT")"
    queued_event "${r%#*}" "$r" "$r queued (at $max)"
    say "queued: $r (at $max)"
  done
}

# Put REFs at the front of the queue, in the order given (moving any already queued), and
# renumber the rest after them in their order, writing only what changes.
queue_front() { # REF...
  local ids="[]" r id want ref
  for r in "$@"; do
    id="$(jget .item_id "$(item_json "$r")")"
    ids="$(jq -c --arg i "$id" 'if index([$i]) then . else . + [$i] end' <<<"$ids")"
  done
  while IFS=' ' read -r id want ref; do
    [ -n "$id" ] || continue
    set_queue "$id" "$want"
    [ -z "$ref" ] || queued_event "${ref%#*}" "$ref" "$ref queued (at $want)"
  done < <(pj '
    . as $p
    | ($ids | map(. as $i | $p.items[] | select(.item_id == $i)))
      + (.items | queue_order | map(select(.item_id as $i | $ids | index($i) | not)))
    | to_entries[] | select(.value.queue != (.key + 1))
    | "\(.value.item_id) \(.key + 1) \(.value | if .item_id as $i | $ids | index($i) then .ref else "" end)"' \
    -r --argjson ids "$ids")
  for r in "$@"; do say "queued first: $r"; done
}

queue_rm() {
  [ $# -gt 0 ] || usage_error "queue rm needs at least one issue ref."
  local r refs=() ids="" item
  for r in "$@"; do
    parse_ref "$r"
    refs+=("$REF")
  done
  lock_and_load_board
  for r in "${refs[@]}"; do
    item="$(need_item "$r")" || exit
    if [ "$(jget .queue "$item")" = "" ]; then
      say "not queued: $r"
    else
      ids="$ids $(jget .item_id "$item")"
    fi
  done
  [ -n "$ids" ] || return 0
  # shellcheck disable=SC2086 # item IDs have no spaces
  queue_remove $ids
  say "removed from the queue:$(printf ' %s' "${refs[@]}")"
}

# Take ITEM-IDs off the queue and renumber the rest 1..n, writing only what changes.
queue_remove() { # ITEM-ID...
  local gone id want ref
  gone="$(printf '%s\n' "$@" | jq -R . | jq -sc .)"
  for id in "$@"; do
    ref="$(pj '.items[] | select(.item_id == $i and .queue != null) | .ref' -r --arg i "$id")"
    [ -n "$ref" ] || continue
    set_queue "$id" ""
    queued_event "${ref%#*}" "$ref" "$ref taken off the queue"
  done
  while IFS=' ' read -r id want; do
    [ -n "$id" ] || continue
    set_queue "$id" "$want"
  done < <(pj '.items | queue_order | map(select(.item_id as $i | $g | index($i) | not))
              | to_entries[] | select(.value.queue != (.key + 1))
              | "\(.value.item_id) \(.key + 1)"' -r --argjson g "$gone")
}
