# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Loads the project once per run and answers questions about it
# with jq: order, filters, lookups. PROJECT is the normalized document:
#   {project_id, title, url, fields: [{id, name, type, options}],
#    items: [{item_id, kind, ref, repo, number, title, url, state, labels, priority, status,
#             queue, position, blockers: [{id, ref, state}]}]}
# kind is issue or pr. A PR's state can also be MERGED. blockers are GitHub's "blocked by"
# links, closed ones too. status is Waiting, which no board has, for a Todo item with an open
# blocker: so nothing has to be written for it to become Todo again.

PROJECT=""

# Turn the raw pages from gh_project_pages into PROJECT's shape. Position is the item's
# index in GitHub's manual order, counted before any filtering.
normalize_project() {
  jq -c '
    (.[0].data.repositoryOwner.projectV2) as $p
    | if $p == null then error("no project") else . end
    | {
      project_id: $p.id, title: $p.title, url: $p.url,
      fields: [$p.fields.nodes[] | select(.id != null)
               | {id, name, type: .dataType, options: (.options // null)}],
      items: [[.[].data.repositoryOwner.projectV2.items.nodes[]] | to_entries[]
              | .key as $i | .value
              | select(.content.__typename == "Issue" or .content.__typename == "PullRequest")
              | (.status.name // null) as $board
              | [(.content.blockedBy.nodes // [])[] | select(. != null)
                 | {id, state, ref: "\(.repository.nameWithOwner)#\(.number)"}] as $blockers
              | {
                  item_id: .id,
                  content_id: (.content.id // null), # the issue or PR node (internal)
                  kind: (if .content.__typename == "PullRequest" then "pr" else "issue" end),
                  repo: .content.repository.nameWithOwner,
                  number: .content.number,
                  ref: "\(.content.repository.nameWithOwner)#\(.content.number)",
                  title: .content.title,
                  url: .content.url,
                  state: .content.state,
                  labels: [.content.labels.nodes[].name],
                  labels_cut: ((.content.labels.totalCount // 0) > (.content.labels.nodes | length)),
                  priority: (.priority.name // null),
                  # A closed issue (or a closed or merged PR) counts as Done, whatever the
                  # board says.
                  status: (if .content.state == "CLOSED" or .content.state == "MERGED"
                           then "Done"
                           elif ($board // "Todo" | ascii_downcase) == "todo"
                             and any($blockers[]; .state == "OPEN") then "Waiting"
                           else $board end),
                  board_status: $board, # what the board itself says (internal)
                  queue: (.queue.number // null),
                  archived: (.isArchived // false),
                  position: $i,
                  blockers: $blockers
                }]
    }'
}

load_project() {
  [ -n "$PROJECT" ] && return 0
  load_project_config
  local pages rc=0
  pages="$(gh_project_pages "$CFG_OWNER" "$CFG_PROJECT")" || rc=$?
  [ "$rc" -ne "$GH_UNREACHABLE" ] ||
    try_later "can't reach GitHub to read project $CFG_PROJECT of $CFG_OWNER; try again in a few minutes."
  [ "$rc" -eq 0 ] || die "can't read project $CFG_PROJECT of $CFG_OWNER. Check: hopper doctor"
  PROJECT="$(normalize_project <<<"$pages" 2>/dev/null)" ||
    die "project $CFG_PROJECT of $CFG_OWNER was not found. Check: hopper doctor"
  pj '.items[] | select(.labels_cut) | .ref' -r | while IFS= read -r r; do
    printf 'hopper: %s has more than 100 labels; only the first 100 are used.\n' "$r" >&2
  done
}

# Forget the loaded project, so the next question reads it again (after writes).
reload_project() { PROJECT=""; }

# Read the loaded project again, but keep it and return 1 when GitHub can't give it.
refresh_project() {
  local fresh
  fresh="$(
    reload_project
    load_project >&2
    printf '%s' "$PROJECT"
  )" && [ -n "$fresh" ] || return 1
  PROJECT="$fresh"
}

# What an item waits for. A board saved by an older hopper has no blockers.
WAITING_JQ='
  def open_blockers: [(.blockers // [])[] | select(.state == "OPEN")];
  def waiting_for: if .status == "Waiting" then [open_blockers[].ref] else [] end;
  def short_refs($repo): map(split("#") as [$r, $n]
      | if ($r | ascii_downcase) == ($repo | ascii_downcase) then "#\($n)" else . end) | join(", ");
'

# jq over PROJECT with the shared definitions.
pj() { # JQ-PROGRAM [jq args...]
  local prog="$1"
  shift
  jq -c "$@" "$WAITING_JQ"'
    def prank: {"P0": 0, "P1": 1, "P2": 2, "P3": 3}[.priority // "" | ascii_upcase] // 4;
    def isdone: ((.status // "") | ascii_downcase) == "done" or .state == "CLOSED" or .state == "MERGED";
    def statusname: (.status // "Todo") | ascii_downcase;
    def queue_order: map(select(.queue != null)) | sort_by(.queue);
    def find($ref): .items | map(select((.ref | ascii_downcase) == ($ref | ascii_downcase))) | .[0];
    def field($name): .fields | map(select(.name == $name)) | .[0];
    def option($field; $name):
      field($field).options // [] | map(select((.name | ascii_downcase) == ($name | ascii_downcase)))
      | .[0].id;
    '"$prog" <<<"$PROJECT"
}

# Open PRs that would close an issue, from a closedByPullRequestsReferences connection: same
# repo, not from a fork, newest first. lane next and worktree both use these, so they agree.
# shellcheck disable=SC2034 # used in cmd_lane.sh and cmd_checkout.sh
OPEN_PRS_JQ='
  def open_prs($repo):
    [(.nodes // [])[] | select(. != null)
     | select(.state == "OPEN" and (.isCrossRepository | not)
              and ((.repository.nameWithOwner // "") | ascii_downcase) == ($repo | ascii_downcase))]
    | sort_by(.createdAt // "") | reverse
    | map({ref: "\(.repository.nameWithOwner)#\(.number)", number, url,
           head_branch: .headRefName, draft: (.isDraft // false)});
  def open_pr($repo): open_prs($repo) | .[0] // null;
'

# The item for REF as JSON, or nothing (exit 1) when it isn't in the project. Archived
# items count: they are still on the project, just hidden from the views.
item_json() { # REF
  local out
  parse_ref "$1"
  out="$(pj 'find($r)' --arg r "$REF")"
  [ "$out" != null ] || return 1
  printf '%s\n' "$out"
}

# Like item_json, but dies with a helpful message. In $(), follow it with || exit.
need_item() { # REF
  item_json "$1" || die "$REF is not in the Hopper project. Add it: hopper add $REF"
}

field_id() { pj 'field($n).id // empty' -r --arg n "$1"; }
option_id() { pj 'option($f; $o) // empty' -r --arg f "$1" --arg o "$2"; }

need_field() { # NAME
  local id
  id="$(field_id "$1")"
  [ -n "$id" ] || die "the project has no $1 field. Run: hopper init"
  printf '%s' "$id"
}

need_option() { # FIELD NAME
  local id
  id="$(option_id "$1" "$2")"
  [ -n "$id" ] || die "the $1 field has no option \"$2\". Run: hopper init"
  printf '%s' "$id"
}

# Status slugs accepted on the command line -> the option names on the project, and Waiting,
# which can be listed but not set.
status_name() { # SLUG
  case "$(lower "$1")" in
    todo) printf 'Todo' ;;
    in-progress | 'in progress') printf 'In progress' ;;
    needs-you | 'needs you') printf 'Needs you' ;;
    in-review | 'in review') printf 'In review' ;;
    done) printf 'Done' ;;
    waiting) printf 'Waiting' ;;
    *) usage_error "unknown status: $1 (todo, in-progress, needs-you, in-review, done)" ;;
  esac
}

project_id() { pj '.project_id' -r; }

set_option() { # ITEM-ID FIELD OPTION-NAME
  local pid fid oid
  pid="$(project_id)" && fid="$(need_field "$2")" && oid="$(need_option "$2" "$3")" || exit
  gh_set_option "$pid" "$1" "$fid" "$oid" || die "couldn't set $2 to $3."
}
set_status() { set_option "$1" Status "$2"; }     # ITEM-ID STATUS-NAME
set_priority() { set_option "$1" Priority "$2"; } # ITEM-ID P0..P3

set_queue() { # ITEM-ID NUMBER|""  ("" clears it)
  local pid fid
  pid="$(project_id)" && fid="$(need_field Queue)" || exit
  if [ -n "$2" ]; then
    gh_set_number "$pid" "$1" "$fid" "$2" || die "couldn't set Queue."
  else
    gh_clear "$pid" "$1" "$fid" || die "couldn't clear Queue."
  fi
}
