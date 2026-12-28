# shellcheck shell=bash
# Sourced by bin/hopper. Release trains: the kill switch for when the Go program can't run. The guard is in
# cli/internal/guard, and every train command in cli/internal/train.
# Nothing here merges or deploys. See docs/conductor.md.

# shellcheck source=go.sh
. "${BASH_SOURCE[0]%/*}/go.sh"

trains_dir() { printf '%s/hopper/trains' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# The registry folder of owner/repo; names are lower-cased, as GitHub ignores case.
repo_dir() { printf '%s/%s' "$(trains_dir)" "$(lower "$1")"; } # owner/repo

cmd_train() {
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  case "$sub" in
    stop) cmd_train_stop "$@" ;; # only when the Go program couldn't do it; needs neither gh nor jq
    '' | --help | -h) cmd_help train ;;
    *) usage_error "unknown train command: $sub (see hopper train --help)" ;;
  esac
}

# ---- registry and kill switch ----------------------------------------------------------

# Stop departures of REPO, or of all when it is empty.
write_stop() { # owner/repo REASON
  local d f
  if [ -n "$1" ]; then d="$(repo_dir "$1")" f=stop; else d="$(trains_dir)" f=stop-all; fi
  mkdir -p "$d" 2>/dev/null || die "can't create $d"
  { printf '%s\n%s\n' "${2:-stopped}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | publish "$d/$f"; } 2>/dev/null ||
    die "can't write $d/$f"
}

# write_stop, and its event. CODE is why, for the event; manual without one.
stop_departures() { # owner/repo REASON [CODE]
  write_stop "$1" "$2"
  events_append stopped "$(lower "$1")" "" "departures stopped for ${1:-all repos}: ${2:-stopped}" "" "" \
    "$(event_reason "${3:-manual}")"
}

# hopper train stop when the Go program isn't built or breaks off (cli_stop in go.sh): the kill switch
# always works, and writes its file before the event can start a build. Otherwise
# cli/internal/train/registry.go does it, in the same words; test/unit/cli_build.bats compares the two.
cmd_train_stop() { # ARGS...
  local repo="" all=false reason=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --all)
        all=true
        shift
        ;;
      --reason)
        [ $# -ge 2 ] || usage_error "--reason needs text."
        reason="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for train stop: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train stop takes one owner/repo."
        valid_repo "$1" || usage_error "train stop takes owner/repo: $1"
        repo="$1"
        shift
        ;;
    esac
  done
  [ -n "$repo" ] || [ "$all" = true ] || usage_error "usage: hopper train stop (OWNER/REPO | --all) [--reason TEXT]"
  { [ -n "$repo" ] && [ "$all" = true ]; } && usage_error "use either OWNER/REPO or --all."
  stop_departures "$repo" "$reason"
  say "stopped ${repo:-all repos}${reason:+: $reason}"
}
