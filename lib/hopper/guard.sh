# shellcheck shell=bash
# Sourced by bin/hopper. Starts the release-train guard, Claude Code's PreToolUse hook; the guard
# itself is in cli/internal/guard. Claude Code goes ahead on every exit code but 2, and when a hook
# takes too long. So here everything but a clean 0 from the program becomes 2: no Go, a failed or a
# slow build, a crash, a kill.

GUARD_FAIL="the release-train guard couldn't check this command; ask the owner."
GUARD_BUILD_SECONDS=45 # with the check's 20, less than the 120 that plugin/hooks/hooks.json gives the hook

cli_guard() { # ARGS...
  local rc=0
  guard_built || return 2
  "$CLI" train-guard "$@" || rc=$?
  case "$rc" in
    0 | 2) return "$rc" ;; # it has said why
  esac
  printf 'hopper: %s\n' "$GUARD_FAIL" >&2
  return 2
}

# Set CLI to the built program. A build that takes too long goes on without us. It holds none of our
# files open, because Claude Code would wait for those.
guard_built() {
  local home log build rc=0 end
  home="$(cli_home)"
  CLI="$home/.build/hopper-cli"
  cli_outdated "$home" || return 0
  log="$(mktemp "${TMPDIR:-/tmp}/hopper-guard.XXXXXX")" || {
    printf 'hopper: %s\n' "$GUARD_FAIL" >&2
    return 1
  }
  set -m # a process group of its own, so that it outlives the hook
  cli_ready </dev/null >"$log" 2>&1 3>&- &
  build=$!
  set +m
  end=$((SECONDS + GUARD_BUILD_SECONDS))
  while kill -0 "$build" 2>/dev/null; do
    if [ "$SECONDS" -ge "$end" ]; then
      rm -f "$log"
      printf 'hopper: hopper is building its guard; run the command again in a minute.\n' >&2
      return 1
    fi
    sleep 0.1
  done
  wait "$build" || rc=$?
  [ "$rc" -eq 0 ] || {
    cat "$log" >&2
    printf 'hopper: %s\n' "$GUARD_FAIL" >&2
  }
  rm -f "$log"
  return "$rc"
}
