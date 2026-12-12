# shellcheck shell=bash disable=SC2016,SC2034 # jq programs single-quoted; F_* read in items.sh
# Sourced by bin/hopper. Commands that only read: list, next, queue (show), brief, where,
# review-id.

# ---- Filters ---------------------------------------------------------------------------
reset_filters() {
  F_LABELS='[]'
  F_REPO=""
  F_STATUS=""
  F_DONE=false
  F_ALL_REPOS=false
  F_SCOPED=false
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
    --json | --all | --done)
      case "$opt" in
        --json) F_JSON=true ;;
        --all) F_ALL_REPOS=true ;;
        --done) F_DONE=true ;;
      esac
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

# After parsing: --repo wins, --all means the whole board, and otherwise the current repo
# (when there is one). Says so on stderr when it scoped to the current repo by default.
apply_scope() {
  if [ -n "$F_REPO" ] && [ "$F_ALL_REPOS" = true ]; then
    usage_error "use --repo or --all, not both."
  fi
  [ -z "$F_REPO" ] && [ "$F_ALL_REPOS" = false ] || return 0
  resolve_current_repo || return 0 # not in a GitHub repo: the whole board
  F_REPO="$CURRENT_REPO"
  F_SCOPED=true
  printf 'hopper: showing %s only (--all for the whole board)\n' "$F_REPO" >&2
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
    filter_opt "--label --repo --status --limit --all --done --json" "$@"
    [ "$SHIFT_N" -gt 0 ] || usage_error "unknown option for list: $1 (see hopper list --help)"
    shift "$SHIFT_N"
  done
  apply_scope
  load_project
  view_items list | print_items list
}

# ---- next ------------------------------------------------------------------------------
# The first queued item still in Todo; when none, the first Todo item in hopper order. Both
# within the current repo unless --all or --repo says otherwise (see apply_scope).
cmd_next() {
  local item
  reset_filters
  while [ $# -gt 0 ]; do
    filter_opt "--label --repo --all --json" "$@"
    [ "$SHIFT_N" -gt 0 ] || usage_error "unknown option for next: $1 (see hopper next --help)"
    shift "$SHIFT_N"
  done
  apply_scope
  load_project
  F_STATUS=Todo
  item="$(view_items queue | jq -c '.[0]')"
  [ "$item" != null ] || item="$(view_items list | jq -c '.[0]')"
  if [ "$item" = null ]; then
    [ "$F_SCOPED" = false ] || nothing "nothing to do in $F_REPO: no Todo items match. hopper next --all looks at the whole board."
    nothing "nothing to do: no Todo items match."
  fi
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
  [ $# -eq 1 ] || usage_error "brief takes one issue or PR ref (see hopper brief --help)"
  local issue item="null" priority="-" status="not in Hopper" kind
  parse_ref "$1"
  # When GitHub can't say, read it as an issue: gh issue view also opens a PR, just
  # without the PR's branches and files.
  kind="$(gh_item_kind "$REF_REPO" "$REF_NUM" 2>/dev/null)" || kind=issue
  if [ "$kind" = pr ]; then
    issue="$(gh_pr_view "$REF_REPO" "$REF_NUM")" || die "can't read $REF. Check the ref and gh auth status."
  else
    issue="$(gh_issue_view "$REF_REPO" "$REF_NUM")" || die "can't read $REF. Check the ref and gh auth status."
  fi
  if project_configured; then
    load_project
    item="$(item_json "$REF")" || item=null
  fi
  if [ "$item" != null ]; then
    priority="$(jq -r '.priority // "-"' <<<"$item")"
    status="$(jq -r "$WAITING_JQ"'status_text' <<<"$item")"
  fi
  jq -r --arg ref "$REF" --arg priority "$priority" --arg status "$status" --arg kind "$kind" '
    "\($ref): \(.title)",
    (if $kind == "pr" then
       "Pull request: \(.headRefName // "?") -> \(.baseRefName // "?")"
       + (if .isDraft then " (draft)" else "" end)
       + (if .isCrossRepository then " (from a fork)" else "" end)
     else empty end),
    "URL: \(.url)",
    "State: \(.state)   Priority: \($priority)   Status: \($status)",
    "Labels: \(if (.labels | length) > 0 then ([.labels[].name] | join(", ")) else "-" end)",
    "Opened by \(.author.login // "unknown") on \(.createdAt // "?")",
    "",
    (if (.body // "") == "" then "(no description)" else .body end),
    "",
    (if $kind == "pr" then
       "--- Files (\(.files // [] | length))",
       (.files // [] | .[] | "\(.changeType // "?" | ascii_downcase)  \(.path)"),
       ""
     else empty end),
    "--- Comments (\(.comments | length))",
    (.comments[] | "", "@\(.author.login // "unknown"), \(.createdAt // "?"):", .body)
  ' <<<"$issue"
}

# ---- name ------------------------------------------------------------------------------
# A short session name for an issue: <repo>-<keywords> within 40 characters, or <repo>-<N>
# when the title gives no usable word. Always a valid rex-pair open --name.
NAME_MAX=40
NAME_REPO_MAX=24
# Words that say little about what an issue is: articles, prepositions, conjunctions,
# pronouns, the verbs most titles start with, and issue jargon. Words of the repo's own name
# are dropped too: the name already starts with it.
NAME_STOP='a about above after again all also an and any are as at be been before being below
between both but by can cannot could did do does doing down during each else every few for
from further had has have having here how if in into is it its itself just more most no nor
not now of off on once only onto or other our out over own same should so some such than that
the their them then there these they this those through too under until up upon very via was
we were what when where which while who why will with within without would yet you your
add adds added fix fixes fixed make makes use uses using update updates remove removes show
shows allow allows support supports stop stops check checks send sends open opens decide
default let lets get set sets run runs need needs want wants new automate automatically
better handle handles ensure improve improves change changes issue issues ref bug bugs
feature task'

cmd_name() {
  [ $# -eq 1 ] || usage_error "name takes one issue ref (see hopper name --help)"
  parse_ref "$1"
  issue_name "$REF_REPO" "$REF_NUM"
}

# The name for issue NUM of owner/repo REPO. In $(), follow it with || exit $?.
issue_name() { # REPO NUM
  local title repo room words
  title="$(gh_issue_title "$1" "$2")" || die "can't read $1#$2. Check the ref and gh auth status."
  repo="$(slug_part "${1#*/}")"
  if [ "${#repo}" -gt "$NAME_REPO_MAX" ]; then
    local cut="${repo:0:NAME_REPO_MAX}"
    # Cut at a whole segment when the limit falls inside one: a-very-long-repository, not ...-n.
    case "${repo:NAME_REPO_MAX:1}" in - | '') ;; *) case "$cut" in *-*) cut="${cut%-*}" ;; esac ;; esac
    repo="${cut%-}"
  fi
  [ -n "$repo" ] || repo=repo
  room=$((NAME_MAX - ${#repo} - 1))
  # First up to 3 kept words in title order, stopping at the first that doesn't fit.
  words="$(jq -rn --arg t "$title" --arg stop "$NAME_STOP $(printf '%s' "$repo" | tr '-' ' ')" \
    --argjson room "$room" '
    ($stop | [splits("\\s+")] | map(select(. != ""))) as $s
    | [$t | ascii_downcase | splits("[\\s!-/:-@\\[-`{-~]+")]
    | map(select(test("^[a-z0-9]{3,}$") and (test("^[0-9]+$") | not)
                 and (. as $w | $s | index([$w]) | not)))
    | reduce .[:3][] as $w ({a: "", stop: false};
        if .stop then .
        elif ((.a + $w) | length) <= $room then .a += $w
        else .stop = true end)
    | .a')" || words=""
  if [ -n "$words" ]; then
    printf '%s-%s\n' "$repo" "$words"
  else
    printf '%s-%s\n' "$repo" "$2"
  fi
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

# 0 when DIR is a repo's main checkout, 1 when it is a linked worktree or git can't say.
# Main means its git dir is the common git dir (true for --separate-git-dir checkouts too).
is_main_checkout() { # DIR
  local out git_dir common extra
  out="$(git -C "$1" rev-parse --git-dir --git-common-dir 2>/dev/null)" || return 1
  {
    IFS= read -r git_dir || return 1
    IFS= read -r common || return 1
    ! IFS= read -r extra || return 1
  } <<<"$out"
  [ -n "$git_dir" ] && [ -n "$common" ] || return 1
  git_dir="$(cd "$1" && cd -P "$git_dir" 2>/dev/null && pwd -P)" || return 1
  common="$(cd "$1" && cd -P "$common" 2>/dev/null && pwd -P)" || return 1
  [ "$git_dir" = "$common" ]
}

# The absolute path of a local checkout of owner/repo, or exit 3. Of several main checkouts,
# one named like the repo wins, else the first in scan order (app-lane1 sorts before app); a
# linked worktree is used only when there is no main checkout. Never a release folder.
cmd_where() {
  [ $# -eq 1 ] || usage_error "where takes one issue ref or owner/repo (see hopper where --help)"
  local repo
  if [[ "$1" == *'#'* ]] || [[ "$1" =~ ^[0-9]+$ ]]; then
    parse_ref "$1" # an issue ref; all digits means an issue in the current repo
    repo="$REF_REPO"
  else
    valid_repo "$1" || usage_error "not a repo: $1 (use owner/repo or an issue ref)"
    repo="$1"
  fi
  find_checkout "$repo"
}

# The absolute path of the local checkout of REPO (owner/repo), or exit 3. In $(), follow it
# with || exit $?.
find_checkout() { # REPO
  local LC_ALL=C # bytewise glob order, whatever the user's locale
  local repo="$1" override root d url found first="" worktree=""
  override="$(checkout_override "$repo" || true)"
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
      [ "$(lower "$found")" = "$(lower "$repo")" ] || continue
      # A clone hopper made for release trains isn't anyone's checkout.
      [ "$(git -C "$d" config --local --get hopper.releaseFolder 2>/dev/null)" != true ] || continue
      if is_main_checkout "$d"; then
        if [ "$(lower "$(basename "$d")")" = "$(lower "${repo##*/}")" ]; then
          (cd -P "$d" && pwd -P)
          return 0
        fi
        [ -n "$first" ] || first="$(cd -P "$d" && pwd -P)"
        continue
      fi
      [ -n "$worktree" ] || worktree="$(cd -P "$d" && pwd -P)"
    done
  done < <(config_roots)
  if [ -n "$first" ]; then
    printf '%s\n' "$first"
    return 0
  fi
  if [ -n "$worktree" ]; then
    printf 'hopper: no main checkout of %s found; using the worktree at %s\n' "$repo" "$worktree" >&2
    printf '%s\n' "$worktree"
    return 0
  fi
  nothing "no local checkout of $repo found under: $(config_roots | paste -sd, -). Clone it, or set checkout.$repo=<dir> in $(config_file)."
}

# ---- review-id (for the skill) ---------------------------------------------------------
cmd_review_id() {
  [ $# -ge 2 ] && [ $# -le 3 ] || usage_error "review-id takes owner/repo N [K]"
  valid_repo "$1" || usage_error "not a repo: $1 (use owner/repo)"
  review_id "$@"
}
