# shellcheck shell=bash
# Sourced by bin/hopper. Local git only: checkout-state (is this a clean place to start an
# issue?) and worktree (a fresh one for an issue). Neither changes anyone's work: no stash,
# switch, reset or discard.

# The default branch of the checkout at DIR (main, master, ...), from origin/HEAD, else
# origin/main or origin/master. Nothing when it can't tell. No network.
default_branch() { # DIR
  local ref b
  if ref="$(git -C "$1" symbolic-ref -q --short refs/remotes/origin/HEAD 2>/dev/null)" && [ -n "$ref" ]; then
    printf '%s' "${ref#origin/}"
    return 0
  fi
  for b in main master; do
    if git -C "$1" rev-parse -q --verify "refs/remotes/origin/$b" >/dev/null 2>&1; then
      printf '%s' "$b"
      return 0
    fi
  done
  return 1
}

# ---- checkout-state ----------------------------------------------------------------------
cmd_checkout_state() {
  local dir="" json=false top branch="" detached=false def="" staged=0 unstaged=0 untracked=0
  local ahead="" behind="" issue="" linked=false entry xy counts state
  while [ $# -gt 0 ]; do
    case "$1" in
      --json) json=true ;;
      -*) usage_error "unknown option for checkout-state: $1 (see hopper checkout-state --help)" ;;
      *)
        [ -z "$dir" ] || usage_error "checkout-state takes one folder."
        dir="$1"
        ;;
    esac
    shift
  done
  dir="${dir:-.}"
  top="$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null)" && [ -n "$top" ] ||
    die "not a git checkout: $dir"
  top="$(cd -P "$top" && pwd -P)"
  branch="$(git -C "$top" symbolic-ref -q --short HEAD 2>/dev/null)" || {
    branch=""
    detached=true
  }
  def="$(default_branch "$top")" || def=""

  # One entry per path: "XY path". A rename or copy has its old path as the next field. The
  # output goes through a file: a failed status must not read as clean, and $() drops NULs.
  local st
  st="$(mktemp "${TMPDIR:-/tmp}/hopper-status.XXXXXX")" || die "can't make a temp file."
  if ! git -C "$top" status --porcelain=v1 -z --untracked-files=normal >"$st" 2>/dev/null; then
    rm -f "$st"
    die "can't read the git status of $top."
  fi
  while IFS= read -r -d '' entry; do
    xy="${entry:0:2}"
    case "$xy" in
      '??') untracked=$((untracked + 1)) ;;
      *)
        case "${xy:0:1}" in ' ' | '?') ;; *) staged=$((staged + 1)) ;; esac
        case "${xy:1:1}" in ' ') ;; *) unstaged=$((unstaged + 1)) ;; esac
        case "$xy" in R* | C*) IFS= read -r -d '' entry || true ;; esac
        ;;
    esac
  done <"$st"
  rm -f "$st"

  # rev-list prints "<behind> <ahead>": the upstream is on the left.
  if counts="$(git -C "$top" rev-list --left-right --count '@{u}...HEAD' 2>/dev/null)"; then
    behind="${counts%%[[:space:]]*}"
    ahead="${counts##*[[:space:]]}"
  fi
  [ -z "$branch" ] || issue="$(git -C "$top" config --get "branch.$branch.hopperIssue" 2>/dev/null)" || issue=""
  is_main_checkout "$top" || linked=true

  state="$(jq -n --arg path "$top" --arg branch "$branch" --argjson detached "$detached" \
    --arg def "$def" --argjson staged "$staged" --argjson unstaged "$unstaged" \
    --argjson untracked "$untracked" --arg ahead "$ahead" --arg behind "$behind" \
    --arg issue "$issue" --argjson linked "$linked" '
    def n: if . == "" then null else . end;
    {path: $path, branch: ($branch | n), detached: $detached, default_branch: ($def | n),
     staged: $staged, unstaged: $unstaged, untracked: $untracked,
     ahead: ($ahead | n | if . == null then null else tonumber end),
     behind: ($behind | n | if . == null then null else tonumber end),
     issue: ($issue | n), linked_worktree: $linked}
    | .on_default = (.branch != null and .branch == .default_branch)
    | .clean = (.staged + .unstaged + .untracked == 0)
    | .ok = (.clean and .on_default and (.detached | not) and ((.ahead // 0) == 0))')"
  if [ "$json" = true ]; then
    printf '%s\n' "$state"
    return 0
  fi
  jq -r '
    def where: if .detached then "detached HEAD" else "on \(.branch)" end;
    def parts: [
        (if .default_branch == null then "default branch unknown"
         elif .on_default | not then "default \(.default_branch)" else empty end),
        (if .staged > 0 then "\(.staged) staged" else empty end),
        (if .unstaged > 0 then "\(.unstaged) unstaged" else empty end),
        (if .untracked > 0 then "\(.untracked) untracked" else empty end),
        (if (.ahead // 0) > 0 then "\(.ahead) ahead" else empty end),
        (if (.behind // 0) > 0 then "\(.behind) behind" else empty end)];
    (if .ok then "ok: \(.path) is clean on \(.branch)"
     else "not ok: \(.path) is \(where)"
       + (parts | if length > 0 then "; " + join(", ") else "" end) end)
    + (if .issue then " (made for \(.issue))" else "" end)' <<<"$state"
}

# Fetch without prompting or hanging: sets the caller's fetch_env array. BatchMode only when
# the user hasn't chosen an ssh command of their own (GIT_SSH_COMMAND or core.sshCommand), so
# their key setup still works.
no_prompt_env() { # DIR
  fetch_env=(GIT_TERMINAL_PROMPT=0)
  if [ -z "${GIT_SSH_COMMAND:-}" ] && [ -z "$(git -C "$1" config --get core.sshCommand 2>/dev/null)" ]; then
    fetch_env+=("GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=10")
  fi
}

# A worktree for a PR goes on the PR's own head branch, so what is reviewed there and pushed
# is the PR's head.
pr_worktree() { # BASE PATH
  local head cross branch
  head="$(gh_pr_head "$REF_REPO" "$REF_NUM")" || die "can't read $REF's branch. Check the ref and gh auth status."
  branch="${head% *}"
  cross="${head##* }"
  [ "$cross" != true ] || die "$REF is from a fork; PRs from forks can't be worked here. Ask the owner."
  branch_worktree "$1" "$2" "$branch" "$REF" "$REF"
}

# A worktree on the PR branch BRANCH from origin. An existing local branch is reused only
# when it is at or behind origin's. ISSUE-REF is recorded as what the worktree is for.
branch_worktree() { # BASE PATH BRANCH PR-REF ISSUE-REF
  local base="$1" path="$2" branch="$3" pr="$4" issue="$5" err fetch_env=()
  if [ -z "$branch" ] || ! git check-ref-format --branch "$branch" >/dev/null 2>&1; then
    die "$pr's branch name isn't usable here: $branch"
  fi
  no_prompt_env "$base"
  env "${fetch_env[@]}" git -C "$base" fetch -q origin "+refs/heads/$branch:refs/remotes/origin/$branch" >/dev/null 2>&1 ||
    die "couldn't fetch $branch from origin. Check your network and access, then try again."
  if git -C "$base" rev-parse -q --verify "refs/heads/$branch" >/dev/null 2>&1; then
    if git -C "$base" worktree list --porcelain | grep -qxF "branch refs/heads/$branch"; then
      die "the branch $branch is already checked out in another worktree. Use that one."
    fi
    git -C "$base" merge-base --is-ancestor "refs/heads/$branch" "refs/remotes/origin/$branch" ||
      die "the local branch $branch has commits that aren't on origin. Push or remove them first."
    git -C "$base" branch -q -f "$branch" "origin/$branch" >/dev/null 2>&1 ||
      die "couldn't fast-forward the local branch $branch."
    err="$(git -C "$base" worktree add -q "$path" "$branch" 2>&1 >/dev/null)" ||
      die "git couldn't create the worktree $path: $(printf '%s' "$err" | head -n 1)"
  else
    err="$(git -C "$base" worktree add -q -b "$branch" "$path" "origin/$branch" 2>&1 >/dev/null)" ||
      die "git couldn't create the worktree $path: $(printf '%s' "$err" | head -n 1)"
  fi
  git -C "$path" branch -q --set-upstream-to="origin/$branch" >/dev/null 2>&1 ||
    die "made $path, but couldn't set its upstream to origin/$branch."
  git -C "$path" config "branch.$branch.hopperIssue" "$issue" ||
    die "made $path, but couldn't record which issue it is for."
  printf 'hopper: new worktree %s on %s, the branch of %s\n' "$path" "$branch" "$pr" >&2
  printf '%s\n' "$path"
}

# The open PRs (same repo, not forks, newest first) that would close the issue REF_REPO#
# REF_NUM, as a JSON list. Dies when GitHub can't say: a lane must never start a second PR
# for an issue that already has one.
issue_open_prs() {
  local out
  if ! out="$(gh_issue_prs "$REF_REPO" "$REF_NUM")" ||
    ! jq -e '.data.repository.issue | type == "object"' >/dev/null 2>&1 <<<"$out"; then
    die "can't tell whether $REF has an open PR; check gh auth status and try again."
  fi
  jq -c --arg repo "$REF_REPO" "$OPEN_PRS_JQ"'
    .data.repository.issue.closedByPullRequestsReferences // {} | open_prs($repo)' <<<"$out" ||
    die "can't tell whether $REF has an open PR; check gh auth status and try again."
}

# ---- worktree ----------------------------------------------------------------------------
# A fresh worktree for an issue, beside the base checkout, on a new branch from an up-to-date
# origin/<default>. Prints only its path.
cmd_worktree() {
  if [ "${1:-}" = prune ]; then # never an issue ref
    shift
    cmd_worktree_prune "$@"
    return
  fi
  local ref="" dir="" base name def path start
  while [ $# -gt 0 ]; do
    case "$1" in
      --dir)
        [ $# -ge 2 ] || usage_error "--dir needs a folder."
        dir="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for worktree: $1 (see hopper worktree --help)" ;;
      *)
        [ -z "$ref" ] || usage_error "worktree takes one issue ref."
        ref="$1"
        shift
        ;;
    esac
  done
  [ -n "$ref" ] || usage_error "usage: hopper worktree REF [--dir DIR]"
  parse_ref "$ref"
  [ -n "$dir" ] || dir="$(find_checkout "$REF_REPO")" || exit $?
  # The x keeps line ends at the end, which $() drops: what is left can be another repo's folder.
  base="$(git -C "$dir" rev-parse --show-toplevel 2>/dev/null && printf x)" || die "not a git checkout: $dir"
  base="${base%x}"
  base="${base%$'\n'}"
  [ -n "$base" ] || die "not a git checkout: $dir"
  case "$base" in
    *$'\n'*) die "the checkout of $REF_REPO has a line end in its path, which hopper can't use; rename the folder." ;;
  esac
  base="$(cd -P "$base" && pwd -P)"
  local kind
  kind="$(gh_item_kind "$REF_REPO" "$REF_NUM" 2>/dev/null)" || kind=issue
  name="$(issue_name "$REF_REPO" "$REF_NUM")" || exit $?
  path="$(dirname "$base")/$name"
  [ ! -e "$path" ] || die "$path already exists. Use it, or remove it first."
  if [ "$kind" = pr ]; then
    pr_worktree "$base" "$path"
    return
  fi
  local prs n
  prs="$(issue_open_prs)" || exit
  n="$(jq 'length' <<<"$prs")"
  if [ "$n" -gt 0 ]; then
    local pr_ref branch
    pr_ref="$(jq -r '.[0].ref' <<<"$prs")"
    branch="$(jq -r '.[0].head_branch // ""' <<<"$prs")"
    if [ "$n" -gt 1 ]; then
      printf 'hopper: %s has %s open PRs; using the newest, %s.
' "$REF" "$n" "$pr_ref" >&2
    fi
    branch_worktree "$base" "$path" "$branch" "$pr_ref" "$REF"
    return
  fi
  def="$(default_branch "$base")" ||
    die "can't tell the default branch of $base; run git remote set-head origin --auto there."
  if git -C "$base" rev-parse -q --verify "refs/heads/$name" >/dev/null 2>&1; then
    die "the branch $name already exists in $base. Use it, or delete it first."
  fi

  local fetch_env=()
  no_prompt_env "$base"
  if ! env "${fetch_env[@]}" git -C "$base" fetch -q origin "$def" >/dev/null 2>&1; then
    printf "hopper: couldn't fetch origin/%s; starting from the local copy, which may be behind.\n" "$def" >&2
  fi
  start="origin/$def"
  git -C "$base" rev-parse -q --verify "refs/remotes/$start" >/dev/null 2>&1 ||
    die "$base has no $start to start from. Fetch it, then try again."
  local err
  err="$(git -C "$base" worktree add -q --no-track -b "$name" "$path" "$start" 2>&1 >/dev/null)" ||
    die "git couldn't create the worktree $path: $(printf '%s' "$err" | head -n 1)"
  git -C "$path" config "branch.$name.hopperIssue" "$REF" ||
    die "made $path, but couldn't record which issue it is for."
  printf 'hopper: new worktree %s on %s, from %s\n' "$path" "$name" "$start" >&2
  printf '%s\n' "$path"
}
