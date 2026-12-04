# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Commands that change the project or its issues: add, set, move,
# claim, status, done, queue add/rm/clear.

valid_priority() { # P -> upper-case P0..P3, or a usage error
  local p
  p="$(printf '%s' "$1" | tr '[:lower:]' '[:upper:]')"
  case "$p" in P0 | P1 | P2 | P3) printf '%s' "$p" ;; *) usage_error "priority must be P0, P1, P2 or P3: $1" ;; esac
}

jget() { jq -r "$1 // empty" <<<"$2"; } # FILTER JSON

# ---- add -------------------------------------------------------------------------------
# New items get Status Todo. Items already there keep their Status and Queue; --priority
# is applied to both, since it was asked for.
cmd_add() {
  local priority="" repo="" open=false refs=() r n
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
      -*) usage_error "unknown option for add: $1 (see hopper add --help)" ;;
      *)
        refs+=("$1")
        shift
        ;;
    esac
  done
  if [ "$open" = true ] || [ -n "$repo" ]; then
    [ "$open" = true ] && [ -n "$repo" ] && [ ${#refs[@]} -eq 0 ] ||
      usage_error "use either: hopper add REF... or: hopper add --repo owner/repo --open"
  else
    [ ${#refs[@]} -gt 0 ] || usage_error "add needs at least one issue ref (see hopper add --help)"
  fi
  # Check every ref before changing anything.
  for r in ${refs[@]+"${refs[@]}"}; do parse_ref "$r"; done
  load_project
  if [ "$open" = true ]; then
    local nums added=0
    nums="$(gh_open_issues "$repo")" || die "can't list the open issues of $repo."
    for n in $nums; do
      if ! item_json "$repo#$n" >/dev/null; then
        add_one "$repo#$n" "$priority"
        added=$((added + 1))
      fi
    done
    say "$added added from $repo."
    return 0
  fi
  for r in "${refs[@]}"; do
    parse_ref "$r"
    add_one "$REF" "$priority"
  done
}

add_one() { # CANONICAL-REF PRIORITY|""
  local ref="$1" item iid cid pid
  item="$(item_json "$ref")" || item=""
  if [ -n "$item" ]; then
    iid="$(jget .item_id "$item")"
    [ -z "$2" ] || set_priority "$iid" "$2"
    if [ "$(jget .archived "$item")" = true ]; then
      say "already present, archived: $ref${2:+ (priority $2)}. Unarchive it on the board to see it here."
    else
      say "already present: $ref${2:+ (priority $2)}"
    fi
    return 0
  fi
  pid="$(project_id)" || exit
  cid="$(gh_issue_id "${ref%#*}" "${ref##*#}")" && [ -n "$cid" ] && [ "$cid" != null ] ||
    die "can't find issue $ref. Check the ref and that gh can see the repo."
  iid="$(gh_add_item "$pid" "$cid")" && [ -n "$iid" ] || die "couldn't add $ref to the project."
  set_status "$iid" Todo
  [ -z "$2" ] || set_priority "$iid" "$2"
  say "added: $ref${2:+ (priority $2)}"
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
  load_project
  pid="$(project_id)" || exit
  item="$(need_item "$ref")" || exit
  iid="$(jget .item_id "$item")"
  if [ "$where" = top ]; then
    gh_move "$pid" "$iid" || die "couldn't move $ref."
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
  say "moved $ref $where $other (priority ${oprio:--})"
}

# ---- claim / status / done -------------------------------------------------------------
cmd_claim() {
  [ $# -eq 1 ] || usage_error "claim takes one issue ref (see hopper claim --help)"
  local item
  parse_ref "$1"
  load_project
  item="$(need_item "$REF")" || exit
  set_status "$(jget .item_id "$item")" "In progress"
  gh_assign_me "$REF_REPO" "$REF_NUM" || die "set $REF to In progress, but couldn't assign it to you."
  say "$REF: In progress, assigned to you"
}

cmd_status() {
  local ref="" slug="" comment="" name item
  while [ $# -gt 0 ]; do
    case "$1" in
      --comment)
        [ $# -ge 2 ] || usage_error "--comment needs text."
        comment="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for status: $1 (see hopper status --help)" ;;
      *)
        if [ -z "$ref" ]; then
          ref="$1"
        elif [ -z "$slug" ]; then
          slug="$1"
        else
          usage_error "usage: hopper status REF STATUS [--comment TEXT]"
        fi
        shift
        ;;
    esac
  done
  [ -n "$ref" ] && [ -n "$slug" ] || usage_error "usage: hopper status REF STATUS [--comment TEXT]"
  name="$(status_name "$slug")" || exit
  parse_ref "$ref"
  load_project
  item="$(need_item "$REF")" || exit
  set_status "$(jget .item_id "$item")" "$name"
  if [ -n "$comment" ]; then
    gh_comment "$REF_REPO" "$REF_NUM" "$comment" || die "set $REF to $name, but couldn't post the comment."
  fi
  say "$REF: $name${comment:+ (commented)}"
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
  load_project
  item="$(need_item "$REF")" || exit
  set_status "$(jget .item_id "$item")" "In review"
  queue_remove "$(jget .item_id "$item")"
  if [ -n "$note" ]; then
    gh_comment "$REF_REPO" "$REF_NUM" "Implemented in $note." || die "set $REF to In review, but couldn't post the PR note."
  fi
  say "$REF: In review${note:+, PR $note}"
}

# ---- queue add / rm / clear ------------------------------------------------------------
cmd_queue() {
  local sub="${1:-}"
  case "$sub" in
    '' | --json) cmd_queue_show "$@" ;;
    add | rm | clear) shift ;;
    --help | -h) cmd_help queue ;;
    *) usage_error "unknown queue command: $sub (show, add, rm, clear)" ;;
  esac
  case "$sub" in
    add) queue_add "$@" ;;
    rm) queue_rm "$@" ;;
    clear)
      [ $# -eq 0 ] || usage_error "queue clear takes no arguments."
      load_project
      local ids id
      ids="$(pj '.items | queue_order | .[].item_id' -r)"
      for id in $ids; do set_queue "$id" ""; done
      say "queue cleared"
      ;;
  esac
}

queue_add() {
  [ $# -gt 0 ] || usage_error "queue add needs at least one issue ref."
  local r refs=() max item q
  for r in "$@"; do
    parse_ref "$r"
    refs+=("$REF")
  done
  load_project
  # Check all before writing any.
  for r in "${refs[@]}"; do need_item "$r" >/dev/null || exit; done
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
    say "queued: $r (at $max)"
  done
}

queue_rm() {
  [ $# -gt 0 ] || usage_error "queue rm needs at least one issue ref."
  local r refs=() ids="" item
  for r in "$@"; do
    parse_ref "$r"
    refs+=("$REF")
  done
  load_project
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
  local gone id want
  gone="$(printf '%s\n' "$@" | jq -R . | jq -sc .)"
  for id in "$@"; do
    [ -n "$(pj '.items[] | select(.item_id == $i) | .queue // empty' -r --arg i "$id")" ] || continue
    set_queue "$id" ""
  done
  while IFS=' ' read -r id want; do
    [ -n "$id" ] || continue
    set_queue "$id" "$want"
  done < <(pj '.items | queue_order | map(select(.item_id as $i | $g | index($i) | not))
              | to_entries[] | select(.value.queue != (.key + 1))
              | "\(.value.item_id) \(.key + 1)"' -r --argjson g "$gone")
}
