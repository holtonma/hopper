# shellcheck shell=bash disable=SC2034 # extra is only there to be read
# Sourced by bin/hopper. What is left in shell of the commands that only read: review-id, and what
# the commands here still need. list, next, queue (show), brief, name and where are in
# cli/internal/queue (#95).

# The answer of one of the moved commands. In $(), follow it with || exit $?.
cli_answer() { # COMMAND ARGS...
  local CLI=""
  cli_ready || return 1
  "$CLI" "$@" </dev/null
}

# The absolute path of the local checkout of REPO, or exit 3: hopper where. One with a line end in it
# is refused: $() drops those at the end, and what is left can be the folder of another repo.
find_checkout() { # owner/repo
  local out status=0
  out="$(
    cli_answer where "$1"
    status=$?
    printf x # keeps the line ends before it
    exit "$status"
  )" || status=$?
  [ "$status" -eq 0 ] || return "$status"
  out="${out%x}"
  out="${out%$'\n'}"
  case "$out" in
    *$'\n'*)
      printf "hopper: the checkout of %s has a line end in its path, which hopper can't use; rename the folder.\n" "$1" >&2
      return 1
      ;;
    /*) printf '%s\n' "$out" ;;
    *)
      printf "hopper: hopper where %s didn't give the path of a checkout.\n" "$1" >&2
      return 1
      ;;
  esac
}

# Set CHECKOUT to the local checkout of REPO, for the train commands, which say in their own words
# that there is none. 1: there is none. 2: looking for it failed, or the one in the config is gone.
# 3: the Go program can't run. For 2 and 3 stderr says why.
CHECKOUT=""
look_for_checkout() { # owner/repo
  local CLI="" out status=0
  CHECKOUT=""
  cli_ready || return 3
  # What it says never mixes with the path.
  # An if and no case in there: bash 3.2 takes the ) of a pattern for the end of $(.
  out="$(
    { err="$(find_checkout "$1" 2>&1 >&3)"; } 3>&1
    status=$?
    if [ "$status" -ne 0 ] && [ "$status" -ne 3 ]; then
      printf '%s\n' "${err:-hopper: hopper where $1 stopped with exit code $status and said nothing.}" >&2
    fi
    exit "$status"
  )" || status=$?
  case "$status" in
    0) CHECKOUT="$out" ;;
    3) return 1 ;;
    126 | 127) return 3 ;;
    *) return 2 ;;
  esac
}

project_configured() {
  [ -n "${HOPPER_OWNER:-$(config_get owner || true)}" ] &&
    [ -n "${HOPPER_PROJECT:-$(config_get project || true)}" ]
}

# owner/repo from a git remote URL on github.com, or nothing. The same as origin in
# cli/internal/checkout, until the guard and the trains have moved; test/unit/where.bats
# compares the two.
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

# ---- review-id (for the skill) ---------------------------------------------------------
cmd_review_id() {
  [ $# -ge 2 ] && [ $# -le 3 ] || usage_error "review-id takes owner/repo N [K]"
  valid_repo "$1" || usage_error "not a repo: $1 (use owner/repo)"
  review_id "$@"
}
