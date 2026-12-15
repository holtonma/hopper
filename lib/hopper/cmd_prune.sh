# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. hopper worktree prune: list the worktrees that are merged, clean,
# pushed, idle and not in use, and say why the others stay. --remove PATH removes one of the first.
# Whatever can't be determined is a reason to keep a worktree, and so is any file that the removal
# would lose. Never git worktree remove --force, never git branch -D, and never git worktree prune.

PRUNE_LABEL="com.github.holtonma.hopper.prune"

prune_log() { printf '%s/hopper/prune.log' "${XDG_STATE_HOME:-$HOME/.local/state}"; }
prune_now() { printf '%s' "${HOPPER_NOW:-$(date +%s)}"; } # tests set HOPPER_NOW
# The panes hopper wake has registered: one JSON file each, with the folder it works in as .dir.
prune_panes() { printf '%s/hopper/wake' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

PRUNE_TMP=""       # a temp folder, removed on exit
PRUNE_ITEMS=""     # the result: one JSON object per line
PRUNE_CWDS=""      # the folders that processes and registered panes are in, one per line
PRUNE_CWDS_WHY=""  # why that list can't be trusted, or empty
PRUNE_BOARD=""     # "", ok or bad
PRUNE_FAILED=false # a worktree couldn't be put in the result
REASONS=()         # why the worktree being looked at stays

keep() { REASONS+=("$1"); }
pgit() { git --no-optional-locks -C "$@"; } # DIR GIT-ARGS...

cmd_worktree_prune() {
  local repo="" all=false older="" only="" json=false mode="" dry=false given=$# n age i real clones=()
  while [ $# -gt 0 ]; do
    case "$1" in
      --all) all=true ;;
      --json) json=true ;;
      --dry-run) dry=true ;;
      --install | --uninstall | --report)
        [ -z "$mode" ] || usage_error "use only one of --install, --uninstall and --report."
        mode="${1#--}"
        ;;
      --older-than)
        [ $# -ge 2 ] && [ -n "$2" ] || usage_error "--older-than needs a value."
        older="$2"
        shift
        ;;
      --remove)
        [ -z "$only" ] || usage_error "--remove takes one worktree; run it once for each."
        case "${2:-}" in '' | -*) usage_error "--remove needs the path of a worktree." ;; esac
        only="$2"
        shift
        ;;
      -*) usage_error "unknown option for worktree prune: $1 (see hopper worktree --help)" ;;
      *)
        [ -z "$repo" ] || usage_error "worktree prune takes one owner/repo."
        valid_repo "$1" || usage_error "worktree prune takes owner/repo: $1"
        repo="$1"
        ;;
    esac
    shift
  done
  [ -z "$older" ] || [[ "$older" =~ ^[1-9][0-9]{0,3}[hd]$ ]] ||
    usage_error "--older-than takes hours or days, such as 24h or 7d: $older"
  [ -z "$repo" ] || [ "$all" = false ] || usage_error "name one repo or use --all, not both."
  [ "$dry" = false ] || [ "$mode" = install ] || usage_error "--dry-run goes with --install."
  if [ -n "$only" ] && { [ -n "$repo$mode" ] || [ "$all" = true ]; }; then
    usage_error "--remove takes one worktree: no repo, --all, --install, --uninstall or --report with it."
  fi
  case "$mode" in
    install | uninstall)
      n=1
      [ "$dry" = false ] || n=2
      [ "$given" -eq "$n" ] || usage_error "--$mode goes on its own (the daily run only lists, for every repo)."
      "prune_$mode" "$dry"
      return
      ;;
    report)
      [ "$json" = false ] && [ -z "$repo" ] ||
        usage_error "--report lists every repo for the daily run: no repo or --json with it."
      all=true
      ;;
  esac
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
  if [ -n "$only" ]; then
    # Only a worktree's own folder: from one inside it, git would answer for the worktree.
    prune_real "$only" && [ -e "$real/.git" ] || die "$only isn't the folder of a worktree; hopper worktree prune --all lists them."
    only="$real"
    [ "$(git -C "$only" config --local --get hopper.releaseFolder 2>/dev/null)" != true ] ||
      die "$only is a release folder, which prune never removes."
    repo="$(checkout_repo "$only")" || die "$only isn't a checkout of a GitHub repo; look at it by hand."
  fi
  if [ "$all" = false ] && [ -z "$repo" ]; then
    repo="$(checkout_repo .)" || usage_error "not in a GitHub checkout; use hopper worktree prune owner/repo, or --all."
  fi

  PRUNE_TMP="$(mktemp -d "${TMPDIR:-/tmp}/hopper-prune.XXXXXX")" || die "can't make a temp folder."
  trap 'rm -rf "$PRUNE_TMP"' EXIT
  older="${older:-24h}"
  age=$((${older%[hd]} * 3600))
  case "$older" in *d) age=$((age * 24)) ;; esac
  prune_mark "$PRUNE_TMP/idle" "$age" || die "can't set a file's time in $PRUNE_TMP."

  if [ -n "$only" ]; then
    clones=("$only")
  else
    while IFS= read -r i; do clones+=("$i"); done < <(prune_clones "$repo" "$all")
  fi
  if [ "${#clones[@]}" -eq 0 ] && [ -n "$repo" ]; then
    nothing "no local checkout of $repo found under: $(prune_roots | paste -sd, -)."
  fi
  prune_in_use
  for i in ${clones[@]+"${clones[@]}"}; do prune_clone "$i" "$only"; done
  PRUNE_ITEMS="$(jq -cs . <<<"$PRUNE_ITEMS")"

  if [ "$mode" = report ]; then
    prune_report
    [ "$PRUNE_FAILED" = false ] || exit 1
    return
  fi
  if [ -n "$only" ] && [ "$PRUNE_FAILED" = false ] && [ "$PRUNE_ITEMS" = '[]' ]; then
    die "git doesn't list $only as a worktree; hopper worktree prune --all shows those it does."
  fi
  if [ "$json" = true ]; then jq . <<<"$PRUNE_ITEMS"; else prune_text "$only"; fi
  if [ "$PRUNE_FAILED" = true ] || jq -e 'any(.[]; .error != null)' >/dev/null <<<"$PRUNE_ITEMS"; then exit 1; fi
  if [ -n "$only" ]; then
    jq -e 'any(.[]; .removed)' >/dev/null <<<"$PRUNE_ITEMS" || nothing "$only stays."
  else
    jq -e 'any(.[]; .main | not)' >/dev/null <<<"$PRUNE_ITEMS" || nothing "no worktrees besides the main checkout."
  fi
}

# Sets real to the path of DIR without links. $() alone would drop a line break at its end, and
# could then name another folder.
prune_real() { # DIR
  real="$(CDPATH="" cd -P -- "$1" 2>/dev/null && pwd -P && printf x)" || return 1
  real="${real%$'\n'x}"
}

# FILE, last changed AGE seconds ago: what -nt compares with, since stat differs per system.
prune_mark() { # FILE AGE
  local t
  t="$(date_at "$(($(prune_now) - $2))" UTC %Y%m%d%H%M.%S)" && TZ=UTC touch -t "$t" "$1"
}

# ---- what to look at -----------------------------------------------------------------------

# owner/repo of DIR's origin, also when the user's insteadOf rewrites its URL.
checkout_repo() { # DIR
  origin_repo "$(git -C "$1" remote get-url origin 2>/dev/null)" ||
    origin_repo "$(git -C "$1" config --get remote.origin.url 2>/dev/null)"
}

# The folders that hopper looks for checkouts in, one per line. The same as Roots in
# cli/internal/config, until this command has moved to Go.
prune_roots() {
  local f line any=false
  f="$(config_file)"
  if [ -f "$f" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in root=?*) expand_tilde "${line#root=}" && printf '\n' && any=true ;; esac
    done <"$f"
  fi
  [ "$any" = true ] || printf '%s/git\n' "$HOME"
}

# A folder of each local clone of REPO (of every repo when ALL is true), one per line: those
# under the roots, those set in the config, and the one we are in. Never a release folder.
prune_clones() { # REPO ALL
  local LC_ALL=C root d line common found seen=$'\n'
  {
    [ "$2" = true ] || git rev-parse --show-toplevel 2>/dev/null
    if [ -f "$(config_file)" ]; then
      while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in checkout.*=?*) expand_tilde "${line#*=}" && printf '\n' ;; esac
      done <"$(config_file)"
    fi
    while IFS= read -r root; do
      for d in "$root"/*/; do printf '%s\n' "${d%/}"; done
    done < <(prune_roots)
  } | while IFS= read -r d; do
    [ -e "$d/.git" ] || continue
    common="$(common_dir "$d")" || continue
    case "$seen" in *$'\n'"$common"$'\n'*) continue ;; esac
    seen="$seen$common"$'\n'
    [ "$(git -C "$d" config --local --get hopper.releaseFolder 2>/dev/null)" != true ] || continue
    found="$(checkout_repo "$d")" || continue
    [ "$2" = true ] || [ "$(lower "$found")" = "$(lower "$1")" ] || continue
    printf '%s\n' "$d"
  done
}

# Sets PRUNE_CWDS and PRUNE_CWDS_WHY. lsof must show our own folder, or its silence about the
# others means nothing.
prune_in_use() {
  local f out dir
  PRUNE_CWDS=""
  PRUNE_CWDS_WHY=""
  if ! command -v lsof >/dev/null 2>&1; then
    PRUNE_CWDS_WHY="can't tell whether it is in use: lsof isn't on PATH"
    return
  fi
  # lsof exits 1 for small things too; what counts is what it lists.
  out="$(lsof -w -a -d cwd -F n 2>/dev/null | sed -n -e '/^n\/proc\/[^/]*\/cwd (/d' -e 's/^n//p')"
  if ! grep -qxF -- "$(pwd -P)" <<<"$out"; then
    PRUNE_CWDS_WHY="can't tell whether it is in use: lsof doesn't show this process's own folder"
    return
  fi
  for f in "$(prune_panes)"/*.json; do
    [ -f "$f" ] || continue
    dir="$(jq -er '.dir | strings' "$f" 2>/dev/null)" || {
      PRUNE_CWDS_WHY="can't tell whether it is in use: $f is unreadable"
      return
    }
    out="$out"$'\n'"$dir"
  done
  PRUNE_CWDS="$out"
}

# ---- one clone -----------------------------------------------------------------------------

# Look at every worktree of the clone at DIR. With ONLY, the path of one without links, look at that
# one alone, and remove it if it can go.
prune_clone() { # DIR ONLY
  local dir="$1" only="$2" pick="" repo def="" fetched=true common main i n=0 line real list="$PRUNE_TMP/list"
  local paths=() heads=() branches=() locks=()
  repo="$(checkout_repo "$dir")" && common="$(common_dir "$dir")" || return 0
  # -z needs git 2.36. Without it a path with a line break is cut short, and so never matches.
  if ! git -C "$dir" worktree list --porcelain -z >"$list" 2>/dev/null &&
    ! git -C "$dir" worktree list --porcelain 2>/dev/null | tr '\n' '\0' >"$list"; then
    printf "hopper: git can't list the worktrees of %s; left alone.\n" "$dir" >&2
    return 0
  fi
  while IFS= read -r -d '' line; do
    case "$line" in
      'worktree '*)
        n=${#paths[@]}
        paths[n]="${line#worktree }"
        heads[n]=""
        branches[n]=""
        locks[n]=false
        ;;
      'HEAD '*) heads[n]="${line#HEAD }" ;;
      'branch refs/heads/'*) branches[n]="${line#branch refs/heads/}" ;;
      locked | 'locked '*) locks[n]=true ;;
    esac
  done <"$list"
  [ "${#paths[@]}" -gt 0 ] || return 0
  main="${paths[0]}"
  if [ -n "$only" ]; then
    for ((i = 0; i < ${#paths[@]}; i++)); do
      prune_real "${paths[i]}" && [ "$real" = "$only" ] && pick="$i" && break
    done
    [ -n "$pick" ] || return 0
  fi
  if [ "${pick:-0}" -eq 0 ]; then
    REASONS=("the main checkout")
    prune_item "$repo" "$main" "${branches[0]}" "${heads[0]}" '{"main": true}'
  fi
  [ "$pick" != 0 ] && [ "${#paths[@]}" -gt 1 ] || return 0

  def="$(default_branch "$dir")" || def=""
  # No automatic maintenance after the fetch: it runs git worktree prune, also for a list.
  if [ -n "$def" ] &&
    ! git_origin "$main" -c maintenance.auto=false -c gc.auto=0 fetch -q origin "$def" >/dev/null 2>&1; then
    fetched=false
    printf "hopper: couldn't fetch origin/%s in %s, so what is merged into it stays; check git fetch there.\n" "$def" "$main" >&2
  fi
  for ((i = 1; i < ${#paths[@]}; i++)); do
    [ -z "$pick" ] || [ "$i" = "$pick" ] || continue
    REASONS=()
    if [ -e "${paths[i]}" ]; then
      prune_one "$i"
    else
      prune_missing "$i"
      prune_item "$repo" "${paths[i]}" "${branches[i]}" "${heads[i]}" '{"missing": true}'
    fi
  done
}

# What to say about worktree I, whose folder is gone. Its entry is left alone: git worktree prune
# clears all such entries of the clone at once, and one can be the last to know a commit.
prune_missing() { # I
  local head="${heads[$1]}"
  if [ "${locks[$1]}" = true ]; then
    keep "its folder is gone, but it is locked (git worktree lock)"
  elif [ -z "${branches[$1]}" ] &&
    [ -z "$(git -C "$main" for-each-ref --count=1 --contains "$head" 2>/dev/null)" ]; then
    keep "its folder is gone, and no branch has its commit ${head:0:12}; to keep that, run git branch NAME ${head:0:12} in $main"
  else
    keep "its folder is gone; if it was moved, run git worktree repair in it. git worktree prune in $main clears all such entries there, so look at each first"
  fi
}

# Why worktree I stays whatever state it is in: locked, a release or lane folder, or its issue
# is being worked on. Uses prune_clone's variables, like the functions below.
prune_protected() { # I
  local p="${paths[$1]}" b="${branches[$1]}" other ref st
  [ "${locks[$1]}" = false ] || keep "locked (git worktree lock)"
  for other in "${paths[@]}"; do
    case "$p" in
      "$other-train") keep "the release folder of $other" ;;
      "$other-lane"*) [[ "${p#"$other-lane"}" =~ ^[0-9]+$ ]] && keep "a lane's folder" ;;
    esac
  done
  ref="$(prune_issue "$b")"
  [ -n "$ref" ] || return 0
  if [ -z "$PRUNE_BOARD" ]; then
    # load_project exits when it fails: only the subshell does.
    if PROJECT="$(load_project >&2 && printf '%s' "$PROJECT")" && [ -n "$PROJECT" ]; then
      PRUNE_BOARD=ok
    else
      PROJECT=""
      PRUNE_BOARD=bad
    fi
  fi
  if [ "$PRUNE_BOARD" = bad ] || ! st="$(pj 'find($r) | if . == null then "" else statusname end' -r --arg r "$ref" 2>/dev/null)"; then
    keep "can't read the board to see whether $ref is being worked on"
    return 0
  fi
  case "$st" in 'in progress' | 'in review') keep "$ref is $st" ;; esac
}

# The issue that hopper worktree recorded for BRANCH, or nothing.
prune_issue() { # BRANCH
  [ -z "$1" ] || git -C "$main" config --get "branch.$1.hopperIssue" 2>/dev/null || true
}

# The checks that need no network, for a worktree whose folder is there.
prune_local() { # I
  local p="${paths[$1]}" head="${heads[$1]}" b="${branches[$1]}" real gd f tag other out
  local files="$PRUNE_TMP/files"
  prune_protected "$1"
  # Without its .git file, git would answer for the checkout around the folder.
  if ! prune_real "$p" || [ "$(common_dir "$p")" != "$common" ] ||
    [ "$(pgit "$p" rev-parse --show-toplevel 2>/dev/null)" != "$real" ] ||
    ! gd="$(pgit "$p" rev-parse --absolute-git-dir 2>/dev/null)"; then
    keep "git can't read it as a worktree of $main"
    return 0
  fi
  if [ "$(pgit "$p" rev-parse -q --verify HEAD 2>/dev/null)" != "$head" ] ||
    [ "$(pgit "$p" symbolic-ref -q HEAD 2>/dev/null)" != "${b:+refs/heads/$b}" ]; then
    keep "its branch or commit just changed"
    return 0
  fi

  if ! pgit "$p" status --porcelain=v1 -z --untracked-files=normal --ignore-submodules=none >"$files" 2>/dev/null; then
    keep "can't read its git status"
    return 0
  fi
  [ ! -s "$files" ] || keep "uncommitted changes or untracked files"
  for f in rebase-merge rebase-apply MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG; do
    [ ! -e "$gd/$f" ] || { keep "a rebase, merge or bisect is in progress" && break; }
  done
  # Lowercase: assume-unchanged. S: skip-worktree. git status shows no edits in either.
  if ! pgit "$p" ls-files -v -z >"$files" 2>/dev/null; then
    keep "can't list its files"
    return 0
  fi
  out=""
  while IFS= read -r -d '' f; do
    tag="${f:0:1}"
    f="$p/${f:2}"
    case "$tag" in
      h | s | m | r | c | k) out=hidden ;;
      S) [ ! -e "$f" ] || out=hidden ;;
    esac
    [ "$out" != hidden ] || break
  done <"$files"
  [ -z "$out" ] || keep "git is told to ignore changes in some files (assume-unchanged or skip-worktree)"
  while IFS= read -r -d '' f; do
    [ ! "$p/${f:2}" -nt "$PRUNE_TMP/idle" ] || { keep "changed within --older-than" && break; }
  done <"$files"
  prune_ignored "$p"
  if [ -e "$gd/modules" ] || pgit "$p" ls-files -s 2>/dev/null | grep -q '^160000 '; then
    keep "it has submodules"
  fi
  for other in "${paths[@]}"; do
    case "$other" in "$p"/* | "$real"/*) keep "another worktree is inside it: $other" ;; esac
  done
  # A clone in an ignored folder, node_modules too, can hold commits that are nowhere else. A bare
  # one has no .git, but a HEAD beside its objects and refs.
  if ! (cd "$p" && find . -path ./.git -prune -o -name .git -print0 -prune -o -name HEAD -print0) >"$files" 2>/dev/null; then
    keep "can't look into all its folders"
  else
    while IFS= read -r -d '' f; do
      f="${f#./}"
      if [ "${f##*/}" = HEAD ]; then
        other="$p/$f"
        [ -d "${other%/*}/objects" ] && [ -d "${other%/*}/refs" ] || continue
      fi
      keep "another git checkout is inside it: $f"
      break
    done <"$files"
  fi

  if [ -n "$PRUNE_CWDS_WHY" ]; then
    keep "$PRUNE_CWDS_WHY"
  elif printf '%s' "$real" | LC_ALL=C grep -Eq '[^ -~]|[\]'; then
    keep "can't tell whether it is in use: lsof can't show its path plainly"
  else
    while IFS= read -r f; do
      case "$f/" in "$real"/* | "$p"/*) keep "in use: a process or a registered pane is in it" && break ;; esac
    done <<<"$PRUNE_CWDS"
  fi
}

# Whether HEAD is in origin/DEF. Sets in_default and why when it is. A copy that couldn't be fetched
# proves nothing: origin may have dropped the commit since.
prune_in_default() { # HEAD
  [ "$fetched" = true ] || return 1
  git -C "$main" merge-base --is-ancestor "$1" "refs/remotes/origin/$def" 2>/dev/null || return 1
  in_default=true
  why="merged into $def"
}

# Whether HEAD is merged and on GitHub. Sets in_default, and says in $why what makes it so.
prune_merged() { # I
  local head="${heads[$1]}" b="${branches[$1]}" name up more prs num state oid not_in="not in origin/$def"
  if [ -z "$def" ]; then
    keep "can't tell the default branch; run git remote set-head origin --auto in $main"
    return 0
  fi
  [ "$fetched" = true ] || not_in="couldn't fetch origin/$def"
  if [ -z "$b" ]; then
    prune_in_default "$head" || {
      [ "$fetched" = true ] || { keep "detached, and $not_in to see whether its commit is there" && return 0; }
      keep "detached at a commit that isn't in origin/$def"
    }
    return 0
  fi
  # GitHub first: a branch that is in origin/DEF can still have an open PR to another base, and
  # origin/DEF can move while GitHub answers.
  # The upstream can be the branch that this one was pushed to, or only the one it started from: ask
  # about both.
  name=""
  if [ "$(git -C "$main" config --get "branch.$b.remote" 2>/dev/null)" = origin ]; then
    up="$(git -C "$main" config --get "branch.$b.merge" 2>/dev/null)" || up=""
    case "$up" in "refs/heads/$def") ;; refs/heads/?*) name="${up#refs/heads/}" ;; esac
  fi
  if ! prs="$(gh_branch_prs "$repo" "$b" 2>/dev/null)"; then
    keep "GitHub can't say whether $b has an open or a merged PR"
    return 0
  fi
  if [ -n "$name" ] && [ "$name" != "$b" ]; then
    if ! more="$(gh_branch_prs "$repo" "$name" 2>/dev/null)" || ! prs="$(jq -cs 'add' <<<"$prs$more")"; then
      keep "GitHub can't say whether $name has an open or a merged PR"
      return 0
    fi
  fi
  num="$(jq -r '[.[] | select(.state == "OPEN")][0].number // empty' <<<"$prs")"
  if [ -n "$num" ]; then
    keep "PR #$num is open"
    return 0
  fi
  ! prune_in_default "$head" || return 0
  if [ "$prs" = '[]' ]; then
    keep "not merged: $not_in, and $b has no PR"
    return 0
  fi
  # GitHub keeps a PR's commits even when its branch is deleted. origin/BRANCH proves nothing: it
  # can outlive the branch, and commits pushed after the merge were never merged.
  while read -r num state oid; do
    if [ "$oid" = "$head" ] || git -C "$main" merge-base --is-ancestor "$head" "$oid" 2>/dev/null; then
      why="PR #$num merged"
      [ "$state" = MERGED ] || why="PR #$num closed, not merged"
      return 0
    fi
  done < <(jq -r 'sort_by(.state != "MERGED")[] | "\(.number) \(.state) \(.headRefOid)"' <<<"$prs")
  keep "it has commits that are in no merged or closed PR"
}

# Ignored files keep a worktree, because git worktree remove deletes them with the folder without a word.
# Only what a package manager, Python or the Finder puts back doesn't count. Such a folder ends in /: a
# file or a link with its name counts, and so does an ignored file among tracked ones in node_modules.
prune_ignored() { # PATH
  local f n=0 names=""
  if ! pgit "$1" status --porcelain=v1 -z --untracked-files=normal --ignored=matching >"$PRUNE_TMP/ignored" 2>/dev/null; then
    keep "can't list its ignored files"
    return 0
  fi
  while IFS= read -r -d '' f; do
    case "$f" in '!! '*) f="${f#'!! '}" ;; *) continue ;; esac
    case "/$f" in # .venv/*: uv and Python ignore a .venv from inside it
      */node_modules/ | */.venv/* | */vendor/bundle/ | */__pycache__/ | */__pycache__/*.pyc | */.DS_Store) continue ;;
    esac
    n=$((n + 1))
    [ "$n" -gt 3 ] || names="$names${names:+, }${f//[[:cntrl:]]/?}"
  done <"$PRUNE_TMP/ignored"
  [ "$n" -le 3 ] || names="$names and $((n - 3)) more"
  [ "$n" -eq 0 ] || keep "ignored files that can't be rebuilt: $names"
}

# Keeps the worktree if anything in it changed since look was written, besides what can be put back.
# The change time can't be set back, as the modification time can, and a rename changes it too, or
# that of the folder around.
prune_still() { # PATH
  if ! (cd "$1" && find . -type d \( -name node_modules -o -name .venv -o -name __pycache__ -o -path "*/vendor/bundle" \) -prune \
    -o -cnewer "$PRUNE_TMP/look" -print0) >"$PRUNE_TMP/changed" 2>/dev/null; then
    keep "can't look into all its folders"
  elif [ -s "$PRUNE_TMP/changed" ]; then
    keep "it changed during the last look at it"
  fi
}

# Look at worktree I, and remove it if it can go and is the one that --remove names.
prune_one() { # I
  local p="${paths[$1]}" b="${branches[$1]}" head="${heads[$1]}" size=null issue
  local in_default=false why="" err="" removed=false deleted=false note=""
  issue="$(prune_issue "$b")" # git branch -d forgets it
  prune_local "$1"
  [ "${#REASONS[@]}" -gt 0 ] || prune_merged "$1"
  if [ "${#REASONS[@]}" -eq 0 ]; then
    if size="$(du -sk "$p" 2>/dev/null)"; then
      size=$((${size%%[[:space:]]*} * 1024))
    else
      size=null
    fi
  fi
  if [ -n "$only" ] && [ "${#REASONS[@]}" -eq 0 ]; then # look once more: time has passed
    : >"$PRUNE_TMP/look" || keep "can't write in $PRUNE_TMP"
    prune_line "$repo" "$p" "$b" "$head" "$(prune_extra)" >/dev/null || keep "can't describe it"
    prune_in_use
    prune_local "$1"
    [ "${#REASONS[@]}" -gt 0 ] || prune_still "$p" # last: all of this can take long
    if [ "${#REASONS[@]}" -eq 0 ]; then
      if err="$(git -C "$main" worktree remove "$p" 2>&1)"; then
        removed=true
        err=""
        prune_branch "$b"
      else
        err="git couldn't remove it: $(head -n 1 <<<"$err")"
      fi
    fi
  fi
  prune_item "$repo" "$p" "$b" "$head" "$(prune_extra)"
}

# What prune_one found out, from its variables.
prune_extra() {
  jq -nc --argjson size "$size" --arg issue "$issue" --arg why "$why" \
    --argjson removed "$removed" --argjson deleted "$deleted" --arg note "$note" --arg err "$err" '
    def n: if . == "" then null else . end;
    {size: $size, issue: ($issue | n), why: $why,
     removed: $removed, branch_deleted: $deleted, note: $note, error: ($err | n)}'
}

# git branch -d, which refuses a branch with commits that aren't merged. It looks at the
# branch's upstream, else at what the main checkout has checked out, which is often behind: for a
# branch that is in origin/DEF, say so for this one command. Sets deleted and note.
prune_branch() { # BRANCH
  local b="$1" conf=()
  [ -n "$b" ] || return 0
  if [ "$b" = "$def" ]; then
    note="the branch $b stays: it is the default branch"
    return 0
  fi
  if [ "$in_default" = true ] && ! git -C "$main" rev-parse -q --verify "$b@{upstream}" >/dev/null 2>&1; then
    case "$b" in
      *=*) ;; # -c can't name it
      *)
        git -C "$main" branch --unset-upstream "$b" >/dev/null 2>&1 || true # one that is gone
        conf=(-c "branch.$b.remote=origin" -c "branch.$b.merge=refs/heads/$def")
        ;;
    esac
  fi
  if git -C "$main" ${conf[@]+"${conf[@]}"} branch -d "$b" >/dev/null 2>&1; then
    deleted=true
  else
    note="the branch $b stays: git branch -d can't see that it is merged"
  fi
}

# ---- output ----------------------------------------------------------------------------------

# Add a worktree to PRUNE_ITEMS. One that can't be described doesn't stop the others.
prune_item() { # REPO PATH BRANCH HEAD EXTRA-JSON
  local line
  if line="$(prune_line "$@")"; then
    PRUNE_ITEMS="$PRUNE_ITEMS$line"$'\n'
  else
    PRUNE_FAILED=true
    printf "hopper: couldn't describe the worktree %s; look at it by hand.\n" "$2" >&2
  fi
}

# A worktree as JSON, with the reasons in REASONS. EXTRA replaces the defaults. It travels on
# stdin: an argument has a size limit.
prune_line() { # REPO PATH BRANCH HEAD EXTRA-JSON
  local reasons='[]'
  [ "${#REASONS[@]}" -eq 0 ] || reasons="$(printf '%s\0' "${REASONS[@]}" | jq -Rsc 'split("\u0000")[:-1]')"
  jq -ce --arg repo "$1" --arg path "$2" --arg branch "$3" --arg head "$4" \
    --argjson reasons "$reasons" --arg main "$main" --arg issue "$(prune_issue "$3")" '
    def n: if . == "" then null else . end;
    {path: $path, repo: $repo, checkout: $main, branch: ($branch | n), head: $head, issue: ($issue | n),
     main: false, missing: false, removable: ($reasons == []), reasons: $reasons, why: "", size: null,
     removed: false, branch_deleted: false, note: "", error: null} + .' <<<"$5"
}

PRUNE_JQ='
  def human: if . == null then "size unknown" elif . < 1048576 then "\(. / 1024 | ceil) KB"
    elif . < 1073741824 then "\(. / 1048576 | round) MB"
    else "\(. / 107374182.4 | round | . / 10) GB" end;
  def total: map(.size // 0) | add // 0 | human;
  def count($one; $many): "\(length) \(if length == 1 then $one else $many end)";
  def summary: "\(count("worktree"; "worktrees")), \(total)";
'

prune_text() { # ONLY
  jq -r --arg only "$1" "$PRUNE_JQ"'
    map(select($only != "" or (.main | not))) | . as $all
    | (group_by(.checkout)[]
       | "\(.[0].repo)  \(.[0].checkout)",
         (sort_by(.removable | not)[]
          | (if .removed then "removed" elif .error then "failed" elif .removable then "removable" else "kept" end) as $s
          | "  \($s + "         "[($s | length):])  \(.path)  \(if .branch then "(\(.branch))" else "(detached)" end)  "
            + (if .error then .error elif .removable then
                 "\(.why), \(.size | human)"
                 + (if .branch_deleted then "; branch deleted" elif .note != "" then "; \(.note)" else "" end)
               else .reasons | join("; ") end))),
      (if $all == [] or $only != "" then empty
       else [$all[] | select(.removable)]
         | if . == [] then "Nothing can be removed."
           else "Can be removed: \(summary). Nothing was removed; hopper worktree prune --remove PATH removes one." end
       end)' <<<"$PRUNE_ITEMS"
}

# ---- the daily agent ---------------------------------------------------------------------------

# When the last prunable event was recorded: one UTC time. It decides only whether to notify again.
prune_notified() { printf '%s/hopper/prune.notified' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# One prunable event for the desk, at most once a day, when something can be removed.
prune_report() {
  local text last="" now since f
  now="$(date_at "$(date +%s)" UTC %Y-%m-%dT%H:%M:%SZ)"
  text="$(jq -r "$PRUNE_JQ"'map(select(.removable)) | if . == [] then "" else summary + ", merged and idle" end' <<<"$PRUNE_ITEMS")"
  if [ -z "$text" ]; then
    say "$now nothing to prune"
    return 0
  fi
  say "$now $text"
  since="$(date_at "$(($(date +%s) - 20 * 3600))" UTC %Y-%m-%dT%H:%M:%SZ)"
  f="$(prune_notified)"
  [ ! -f "$f" ] || last="$(cat "$f" 2>/dev/null)"
  # A broken time, or one in the future, doesn't count: one push too many is better than none.
  if [[ "$last" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$ && "$last" > "$since" && ! "$last" > "$now" ]]; then
    return 0
  fi
  # Without the Go program nothing is recorded, so the next run must try again. events_append
  # doesn't tell when recording fails for another reason: that waits for the next daily run.
  if ! cli_ready; then
    printf "hopper: couldn't record the prunable event.\n" >&2
    return 0
  fi
  events_append prunable "" "" "$text: hopper worktree prune --all lists them" "" true
  # Not into a folder there: mv would put the file inside it and call that done.
  { mkdir -p "${f%/*}" && [ ! -d "$f" ] && printf '%s\n' "$now" | publish "$f"; } 2>/dev/null ||
    printf "hopper: couldn't write %s, so the next report may notify again; check its permissions.\n" "$f" >&2
  return 0
}

# ---- the launchd agent -----------------------------------------------------------------------

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

# PATH for an agent: the folders of these programs (hopper, jq, ...), then /usr/bin:/bin. The PATH
# that launchd, systemd or cron gives a job may have none of them. All absolute: a relative entry
# in the shell's PATH means another folder there.
agent_path() { # PROGRAM...
  local p="" f d
  for f in "$@" /usr/bin/. /bin/.; do
    d="$(CDPATH='' cd -- "$(dirname "$f")" && pwd)" || die "can't open the folder of $f."
    case ":$p:" in *":$d:"*) ;; *) p="$p${p:+:}$d" ;; esac
  done
  printf '%s' "$p"
}

# SCHEDULE is the plist's XML that says when it runs.
agent_plist() { # LABEL PATH LOG SCHEDULE WORD...
  local label="$1" p l when="$4" w args=""
  p="$(xml_escape "$2")"
  l="$(xml_escape "$3")"
  shift 4
  for w in "$@"; do args="$args<string>$(xml_escape "$w")</string>"; done
  cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array>$args</array>
  $when
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>$p</string></dict>
  <key>StandardOutPath</key><string>$l</string>
  <key>StandardErrorPath</key><string>$l</string>
</dict>
</plist>
EOF
}

agent_file() { printf '%s/Library/LaunchAgents/%s.plist' "$HOME" "$1"; } # LABEL

# Write the agent's plist (stdin) and load it. Prints its path.
agent_install() { # LABEL LOG
  local f
  f="$(agent_file "$1")"
  mkdir -p "$(dirname "$f")" "$(dirname "$2")" || die "can't create $(dirname "$f")"
  publish "$f" || die "can't write $f"
  launchctl bootout "gui/$(id -u)/$1" >/dev/null 2>&1 || true
  launchctl bootstrap "gui/$(id -u)" "$f" >&2 || die "launchctl couldn't load $f; see its message above."
  printf '%s' "$f"
}

agent_uninstall() { # LABEL WHAT
  local f
  f="$(agent_file "$1")"
  [ -f "$f" ] || nothing "the $2 agent isn't installed."
  launchctl bootout "gui/$(id -u)/$1" >/dev/null 2>&1 || true
  rm -f "$f" || die "can't remove $f"
  say "removed $f"
}

prune_plist() { # HOPPER PATH LOG
  agent_plist "$PRUNE_LABEL" "$2" "$3" '<key>StartCalendarInterval</key>
  <dict><key>Hour</key><integer>9</integer><key>Minute</key><integer>0</integer></dict>' "$1" worktree prune --report
}

# Build the Go program now: the daily run records its event with it, and its short PATH may have no go.
prune_ready() {
  cli_ready ||
    printf "hopper: until that is fixed and hopper events works, the daily run can't record its prunable event.\n" >&2
}

prune_install() { # DRY-RUN
  local hop="$HOPPER_HOME/bin/hopper" t path log f tools=()
  for t in jq gh git lsof; do
    f="$(command -v "$t")" || die "$t isn't on PATH; install it first."
    tools+=("$f")
  done
  path="$(agent_path "$hop" "${tools[@]}" /usr/sbin/lsof)" || exit
  log="$(prune_log)"
  if [ "$(uname -s)" != Darwin ]; then
    if [ "$1" = false ]; then
      mkdir -p "${log%/*}" || die "can't create ${log%/*}; check its permissions." # cron's shell opens the log
      prune_ready
    fi
    say "launchd is macOS only. Add this line with crontab -e:"
    printf '0 9 * * * PATH=%s %s worktree prune --report >>%s 2>&1\n' "$path" "$hop" "$log"
    return 0
  fi
  if [ "$1" = true ]; then
    prune_plist "$hop" "$path" "$log"
    return 0
  fi
  prune_ready
  f="$(prune_plist "$hop" "$path" "$log" | agent_install "$PRUNE_LABEL" "$log")" || exit
  say "installed $f: hopper worktree prune --report every day at 9:00 (log: $log). It never removes anything."
}

prune_uninstall() {
  [ "$(uname -s)" = Darwin ] ||
    nothing "hopper doesn't change your crontab: delete the line with 'hopper worktree prune --report' with crontab -e."
  agent_uninstall "$PRUNE_LABEL" prune
}
