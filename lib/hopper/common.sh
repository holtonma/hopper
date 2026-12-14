# shellcheck shell=bash disable=SC2034 # REF* and CFG_* are read by the files that source this
# Sourced by bin/hopper. Basics shared by every command: messages, config, issue refs,
# atomic writes, locks, review IDs. Nothing here talks to GitHub (that is gh.sh).

# Exit codes: 0 ok, 1 error, 2 usage, 3 nothing to do, 4 try again later (lane next only).
LATER_EXIT=1
die() {
  printf 'hopper: %s\n' "$*" >&2
  exit 1
}
usage_error() {
  printf 'hopper: %s\n' "$*" >&2
  exit 2
}
nothing() {
  printf 'hopper: %s\n' "$*" >&2
  exit 3
}
# Nothing is wrong here, and the same command can work in a few minutes.
try_later() {
  printf 'hopper: %s\n' "$*" >&2
  exit "$LATER_EXIT"
}
say() { printf '%s\n' "$*"; }

need_basics() {
  command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
  command -v gh >/dev/null 2>&1 || die "gh is needed (https://cli.github.com)."
}

# Write stdin to $1 all at once: a reader sees the old file or the new one, never half.
publish() {
  local tmp="$1.tmp.$$"
  cat >"$tmp" && mv -f "$tmp" "$1"
}

# ---- Locks -----------------------------------------------------------------------------
# A lock is a folder holding pid.<holder's pid>. mkdir's exit code can't decide who has it:
# Ubuntu 26.04's mkdir (uutils) exits 0 for both of two processes racing to make one folder
# (#51). So a process writes its own mark, then lists the marks, and has the lock only if no
# other live process has one: of two contenders, at least the later writer sees the other.
# Marks are named by pid so that clearing a dead holder can't hit a live one: only the dead
# process's own mark is deleted, and rmdir refuses a folder with a mark in it.
# Marks use $$: not reentrant, and one lock attempt per process at a time.

LOCK_HOW=""

# 0: no other process has a mark in DIR. 1: a live one has. 2: only dead ones had; cleared.
# 3: one that can't be cleared, as DIR isn't ours to write in.
lock_others() { # DIR
  local f pid rc=0
  for f in "$1"/pid.*; do
    [ -e "$f" ] || continue
    pid="${f##*/pid.}"
    [ "$pid" != "$$" ] || continue
    if kill -0 "$pid" 2>/dev/null; then return 1; fi
    rm -f "$f" 2>/dev/null || return 3
    rc=2
  done
  return "$rc"
}

# Let go. Without our mark in DIR this does nothing: an empty folder may be another
# process's, just made. An empty DIR is a lock never asked for.
lock_drop() { # DIR
  [ -n "$1" ] && [ -e "$1/pid.$$" ] || return 0
  rm -f "$1/pid.$$"
  rmdir "$1" 2>/dev/null || true
}

# 0: taken. 1: still held after TRIES polls (5 a second). 2: can't make DIR or write in it.
# Sets LOCK_HOW: fresh, dead (cleared a dead holder's mark) or abandoned (cleared a folder
# that stayed empty for 5 s).
lock_take() { # DIR TRIES
  local polls=0 empty=0 failed=0 how=fresh pause others
  LOCK_HOW=""
  rm -f "$1/pid.$$" # from a dead process that had our pid
  while :; do
    pause=0.2
    others=0
    if mkdir "$1" 2>/dev/null; then
      empty=0
      if { : >"$1/pid.$$"; } 2>/dev/null; then
        failed=0
        lock_others "$1" || others=$?
        [ "$others" -ne 2 ] || how=dead
        if [ "$others" -ne 1 ]; then
          LOCK_HOW="$how"
          return 0
        fi
        how=fresh
        lock_drop "$1"
        pause="0.$((RANDOM % 4 + 1))" # both back off: don't meet again in step
      elif [ -d "$1" ]; then
        rmdir "$1" 2>/dev/null
        failed=$((failed + 1))
        [ "$failed" -lt 5 ] || return 2
      fi # else a waiter cleared the folder before our mark: try again
    elif [ ! -w "$(dirname "$1")" ]; then
      return 2 # nobody can take it from here, held or not
    elif [ ! -d "$1" ]; then
      # Let go just now, or it can't be made (a full disk): that fails every time.
      empty=0
      failed=$((failed + 1))
      [ "$failed" -lt 5 ] || return 2
    else
      failed=0
      lock_others "$1" || others=$?
      case "$others" in
        0) empty=$((empty + 1)) ;; # just made, or left by a crash: give it 5 s
        1)
          empty=0
          how=fresh
          ;;
        2) # its holder died: clear it now
          rmdir "$1" 2>/dev/null
          empty=0
          how=dead
          pause=0
          ;;
        3) return 2 ;;
      esac
      if [ "$empty" -gt 25 ]; then
        rmdir "$1" 2>/dev/null && how=abandoned
        empty=0
      fi
    fi
    polls=$((polls + 1))
    [ "$polls" -le "$2" ] || return 1
    sleep "$pause"
  done
}

# ---- Config ----------------------------------------------------------------------------
# ${XDG_CONFIG_HOME:-~/.config}/hopper/config, lines key=value:
#   owner=<login>  project=<number>  root=<dir> (repeatable)  checkout.<owner>/<repo>=<dir>
# HOPPER_OWNER / HOPPER_PROJECT override owner and project. Blank lines and # comments are
# ignored. A leading ~ in a directory means $HOME.

config_file() { printf '%s/hopper/config' "${XDG_CONFIG_HOME:-$HOME/.config}"; }

expand_tilde() {
  # shellcheck disable=SC2088 # matching a literal ~, not expanding it
  case "$1" in
    '~') printf '%s' "$HOME" ;;
    '~/'*) printf '%s/%s' "$HOME" "${1#\~/}" ;;
    *) printf '%s' "$1" ;;
  esac
}

# Print the value of KEY from the config (the last one wins), or nothing.
config_get() { # KEY
  local f line val="" found=1
  f="$(config_file)"
  [ -f "$f" ] || return 1
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      "$1="*)
        val="${line#"$1="}"
        found=0
        ;;
    esac
  done <"$f"
  [ "$found" -eq 0 ] && printf '%s' "$val"
}

# The folder set with checkout.REPO=DIR, whatever case either is written in (GitHub ignores it);
# the last one wins. Fails when there is none.
checkout_override() { # owner/repo
  local f line want val="" found=1
  want="$(lower "checkout.$1")"
  f="$(config_file)"
  [ -f "$f" ] || return 1
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in checkout.*=*) ;; *) continue ;; esac
    [ "$(lower "${line%%=*}")" = "$want" ] || continue
    val="${line#*=}"
    found=0
  done <"$f"
  [ "$found" -eq 0 ] && printf '%s' "$val"
}

# Set KEY=VALUE in the config, replacing any KEY= lines and keeping the rest.
config_set() { # KEY VALUE
  local f dir line out=""
  f="$(config_file)"
  dir="$(dirname "$f")"
  mkdir -p "$dir" || return 1
  if [ -f "$f" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in "$1="*) ;; *) out="$out$line"$'\n' ;; esac
    done <"$f"
  fi
  printf '%s%s=%s\n' "$out" "$1" "$2" | publish "$f"
}

# The checkout roots, one per line (default ~/git).
config_roots() {
  local f line any=1
  f="$(config_file)"
  if [ -f "$f" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in
        root=?*)
          expand_tilde "${line#root=}"
          printf '\n'
          any=0
          ;;
      esac
    done <"$f"
  fi
  [ "$any" -eq 0 ] || printf '%s/git\n' "$HOME"
}

# Sets CFG_OWNER and CFG_PROJECT, or dies saying to run init.
load_project_config() {
  [ -n "${CFG_OWNER:-}" ] && [ -n "${CFG_PROJECT:-}" ] && return 0 # set by init
  CFG_OWNER="${HOPPER_OWNER:-$(config_get owner || true)}"
  CFG_PROJECT="${HOPPER_PROJECT:-$(config_get project || true)}"
  if [ -z "$CFG_OWNER" ] || [ -z "$CFG_PROJECT" ]; then
    die "no Hopper project is set up yet. Run: hopper init"
  fi
  case "$CFG_PROJECT" in
    *[!0-9]*) die "the project number in $(config_file) is not a number: $CFG_PROJECT" ;;
  esac
}

# Write owner= and project= into the config, keeping every other line.
config_write_project() { # OWNER NUMBER
  local f dir line
  f="$(config_file)"
  dir="$(dirname "$f")"
  mkdir -p "$dir" || die "can't create $dir"
  {
    if [ -f "$f" ]; then
      while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in owner=* | project=*) ;; *) printf '%s\n' "$line" ;; esac
      done <"$f"
    fi
    printf 'owner=%s\nproject=%s\n' "$1" "$2"
  } | publish "$f" || die "can't write $f"
}

# ---- Issue refs ------------------------------------------------------------------------
# Accepted: 12, #12, owner/repo#12. Sets REF_REPO (owner/repo), REF_NUM and REF
# (owner/repo#12, the canonical form). A bare number needs the current repo, found through
# current_repo (gh.sh) and asked only once, so call parse_ref in the main shell, not in $().

REF=""
REF_REPO=""
REF_NUM=""
CURRENT_REPO=""

valid_repo() { # owner/repo
  case "$1" in
    */*/* | /* | */ | *[!A-Za-z0-9._/-]*) return 1 ;;
    ?*/?*) return 0 ;;
  esac
  return 1
}

# Set CURRENT_REPO (asked of gh once per run), or return 1 when this isn't a GitHub repo.
# Call it in the main shell, not in $(), or the answer isn't kept.
resolve_current_repo() {
  [ -n "$CURRENT_REPO" ] && return 0
  CURRENT_REPO="$(current_repo)" || CURRENT_REPO=""
  [ -n "$CURRENT_REPO" ]
}

parse_ref() { # REF
  local r="$1" num repo=""
  case "$r" in
    *'#'*)
      repo="${r%%#*}"
      num="${r#*#}"
      ;;
    *) num="$r" ;;
  esac
  case "$num" in
    '' | *[!0-9]* | 0*) usage_error "not an issue ref: $r (use 12, #12 or owner/repo#12)" ;;
  esac
  if [ -z "$repo" ]; then
    resolve_current_repo || usage_error "can't tell which repo #$num is in here; use owner/repo#$num"
    repo="$CURRENT_REPO"
  fi
  valid_repo "$repo" || usage_error "not an issue ref: $r (use 12, #12 or owner/repo#12)"
  REF_REPO="$repo"
  REF_NUM="$num"
  REF="$repo#$num"
}

lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }

# Lowercase, everything outside a-z0-9 turned into -, runs of - squeezed, - trimmed at both ends.
slug_part() { lower "$1" | sed -e 's/[^a-z0-9]/-/g' -e 's/--*/-/g' -e 's/^-//' -e 's/-$//'; }

# ---- Review IDs ------------------------------------------------------------------------
# hopper-<repo>-<N> (K=1) or hopper-<repo>-<N>-<K>: always 8-64 chars of a-z, 0-9 and -,
# which is rex-pair's run ID rule. Only the repo part is shortened to fit.
review_id() { # owner/repo N [K]
  local repo="${1##*/}" n="$2" k="${3:-1}" tail max
  case "$n" in '' | *[!0-9]* | 0*) usage_error "review-id: N must be a positive number: $n" ;; esac
  case "$k" in '' | *[!0-9]* | 0*) usage_error "review-id: K must be a positive number: $k" ;; esac
  repo="$(slug_part "$repo")"
  tail="-$n"
  [ "$k" -gt 1 ] && tail="$tail-$k"
  max=$((64 - 7 - ${#tail})) # 7 = length of "hopper-"; tail carries its own dashes
  [ "$max" -ge 1 ] || usage_error "review-id: N and K are too long"
  repo="${repo:0:max}"
  repo="${repo%-}"
  [ -n "$repo" ] || repo="repo"
  printf 'hopper-%s%s\n' "$repo" "$tail"
}
