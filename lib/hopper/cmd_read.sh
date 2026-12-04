# shellcheck shell=bash disable=SC2016,SC2034 # jq programs single-quoted; F_* read in items.sh
# Sourced by bin/hopper. Commands that only read: list, next, queue (show), brief, where,
# review-id.

# ---- Filters ---------------------------------------------------------------------------
reset_filters() {
  F_LABELS='[]'
  F_REPO=""
  F_STATUS=""
  F_ALL=false
  F_LIMIT=0
  F_JSON=false
}

# Handle the filter option at $1 (ALLOWED: space-separated option names). Sets SHIFT_N to
# how many arguments it used, or 0 when $1 isn't one of them.
filter_opt() { # ALLOWED ARGS...
  local allowed=" $1 " opt="$2"
  shift
  SHIFT_N=0
  case "$allowed" in *" $opt "*) ;; *) return 0 ;; esac
  case "$opt" in
    --json | --all)
      if [ "$opt" = --json ]; then F_JSON=true; else F_ALL=true; fi
      SHIFT_N=1
      return 0
      ;;
  esac
  [ $# -ge 2 ] || usage_error "$opt needs a value."
  case "$opt" in
    --label) F_LABELS="$(jq -c --arg l "$2" '. + [$l]' <<<"$F_LABELS")" ;;
    --repo)
      valid_repo "$2" || usage_error "--repo takes owner/repo: $2"
      F_REPO="$2"
      ;;
    --status) F_STATUS="$(status_name "$2")" || exit ;;
    --limit)
      case "$2" in '' | *[!0-9]*) usage_error "--limit takes a number: $2" ;; esac
      F_LIMIT="$2"
      ;;
  esac
  SHIFT_N=2
}

print_items() { # MODE  (JSON array on stdin)
  if [ "$F_JSON" = true ]; then
    public_json
  else
    text_lines "$1"
  fi
}

# ---- list ------------------------------------------------------------------------------
cmd_list() {
  reset_filters
  while [ $# -gt 0 ]; do
    filter_opt "--label --repo --status --limit --all --json" "$@"
    [ "$SHIFT_N" -gt 0 ] || usage_error "unknown option for list: $1 (see hopper list --help)"
    shift "$SHIFT_N"
  done
  load_project
  view_items list | print_items list
}

# ---- next ------------------------------------------------------------------------------
# The first queued item still in Todo; when none, the first Todo item in hopper order.
cmd_next() {
  local item
  reset_filters
  while [ $# -gt 0 ]; do
    filter_opt "--label --repo --json" "$@"
    [ "$SHIFT_N" -gt 0 ] || usage_error "unknown option for next: $1 (see hopper next --help)"
    shift "$SHIFT_N"
  done
  load_project
  F_STATUS=Todo
  item="$(view_items queue | jq -c '.[0]')"
  [ "$item" != null ] || item="$(view_items list | jq -c '.[0]')"
  [ "$item" != null ] || nothing "nothing to do: no Todo items match."
  jq -c '[.]' <<<"$item" | if [ "$F_JSON" = true ]; then public_json | jq '.[0]'; else text_lines list; fi
}

# ---- queue (show) ----------------------------------------------------------------------
cmd_queue_show() {
  reset_filters
  while [ $# -gt 0 ]; do
    filter_opt "--json" "$@"
    [ "$SHIFT_N" -gt 0 ] || usage_error "unknown option for queue: $1 (see hopper queue --help)"
    shift "$SHIFT_N"
  done
  load_project
  view_items queue | print_items queue
}

# ---- brief -----------------------------------------------------------------------------
# Plain text to plan from: the issue, where it stands in Hopper, and its comments.
cmd_brief() {
  [ $# -eq 1 ] || usage_error "brief takes one issue ref (see hopper brief --help)"
  local issue item="null" priority="-" status="not in Hopper"
  parse_ref "$1"
  issue="$(gh_issue_view "$REF_REPO" "$REF_NUM")" || die "can't read $REF. Check the ref and gh auth status."
  if project_configured; then
    load_project
    item="$(item_json "$REF")" || item=null
  fi
  if [ "$item" != null ]; then
    priority="$(jq -r '.priority // "-"' <<<"$item")"
    status="$(jq -r '.status // "Todo"' <<<"$item")"
  fi
  jq -r --arg ref "$REF" --arg priority "$priority" --arg status "$status" '
    "\($ref): \(.title)",
    "URL: \(.url)",
    "State: \(.state)   Priority: \($priority)   Status: \($status)",
    "Labels: \(if (.labels | length) > 0 then ([.labels[].name] | join(", ")) else "-" end)",
    "Opened by \(.author.login // "unknown") on \(.createdAt // "?")",
    "",
    (if (.body // "") == "" then "(no description)" else .body end),
    "",
    "--- Comments (\(.comments | length))",
    (.comments[] | "", "@\(.author.login // "unknown"), \(.createdAt // "?"):", .body)
  ' <<<"$issue"
}

project_configured() {
  [ -n "${HOPPER_OWNER:-$(config_get owner || true)}" ] &&
    [ -n "${HOPPER_PROJECT:-$(config_get project || true)}" ]
}

# ---- where -----------------------------------------------------------------------------
# owner/repo from a git remote URL on github.com, or nothing.
origin_repo() { # URL
  local u="$1" rest
  case "$u" in
    git@github.com:*) rest="${u#git@github.com:}" ;;
    ssh://git@github.com/*) rest="${u#ssh://git@github.com/}" ;;
    https://github.com/* | http://github.com/*) rest="${u#*://github.com/}" ;;
    https://*@github.com/*) rest="${u#https://*@github.com/}" ;;
    *) return 1 ;;
  esac
  rest="${rest%/}"
  rest="${rest%.git}"
  valid_repo "$rest" || return 1
  printf '%s' "$rest"
}

# The absolute path of a local checkout of owner/repo, or exit 3.
cmd_where() {
  [ $# -eq 1 ] || usage_error "where takes one issue ref or owner/repo (see hopper where --help)"
  local repo override root d url found
  if [[ "$1" == *'#'* ]] || [[ "$1" =~ ^[0-9]+$ ]]; then
    parse_ref "$1" # an issue ref; all digits means an issue in the current repo
    repo="$REF_REPO"
  else
    valid_repo "$1" || usage_error "not a repo: $1 (use owner/repo or an issue ref)"
    repo="$1"
  fi
  override="$(config_get "checkout.$repo" || true)"
  if [ -n "$override" ]; then
    override="$(expand_tilde "$override")"
    [ -d "$override" ] || die "the checkout set for $repo in $(config_file) doesn't exist: $override"
    (cd -P "$override" && pwd -P)
    return 0
  fi
  while IFS= read -r root; do
    [ -d "$root" ] || continue
    for d in "$root"/*/; do
      [ -e "$d.git" ] || continue
      url="$(git -C "$d" remote get-url origin 2>/dev/null)" || continue
      found="$(origin_repo "$url")" || continue
      if [ "$(lower "$found")" = "$(lower "$repo")" ]; then
        (cd -P "$d" && pwd -P)
        return 0
      fi
    done
  done < <(config_roots)
  nothing "no local checkout of $repo found under: $(config_roots | paste -sd, -). Clone it, or set checkout.$repo=<dir> in $(config_file)."
}

# ---- review-id (for the skill) ---------------------------------------------------------
cmd_review_id() {
  [ $# -ge 2 ] && [ $# -le 3 ] || usage_error "review-id takes owner/repo N [K]"
  valid_repo "$1" || usage_error "not a repo: $1 (use owner/repo)"
  review_id "$@"
}
