# shellcheck shell=bash
# Sourced by bin/hopper. The claim of lane next: RunClaim in cli/internal/queue does the same for
# hopper claim. It goes when lane next moves to Go (#97). The other commands that change the board have
# moved already (#96).

jget() { jq -r "$1 // empty" <<<"$2"; } # FILTER JSON

# An issue is open while it is In progress. The reopen goes before the Status write, so a project's
# "Item reopened" workflow doesn't get the last word. NOTES collects what was done.
NOTES=""
note() { NOTES="${NOTES:+$NOTES, }$1"; }

# Pull requests are never closed or reopened by hopper: closing a Dependabot PR loses it.
is_pr() { [ "$(jget .kind "$1")" = pr ]; } # ITEM-JSON

reopen_if_closed() { # STATE
  [ "$1" = CLOSED ] || return 0
  gh_reopen_issue "$REF_REPO" "$REF_NUM" || die "couldn't reopen $REF on GitHub; nothing was changed."
  note reopened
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
