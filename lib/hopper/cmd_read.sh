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
