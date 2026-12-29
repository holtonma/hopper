# shellcheck shell=bash
# Sourced by bin/hopper and events.sh. The commands that have moved to Go (#56): which ones they
# are, and the program that has them. It is built from cli/ on first use and again after cli/
# changed, into this checkout's own .build/, so several checkouts never swap each other's.

# The moved commands. scripts/same-output asks this too.
go_command() { # NAME [SUBCOMMAND]
  case "$1 ${2:-}" in
    'lane next' | 'checkout-state '* | 'worktree '*) return 0 ;;
    'events '* | 'list '* | 'next '* | 'brief '* | 'name '* | 'where '* | 'queue '*) return 0 ;;
    'add '* | 'set '* | 'move '* | 'claim '* | 'status '* | 'done '* | 'shipped '* | 'hold '*) return 0 ;;
    'wake register' | 'wake unregister' | 'wake list' | 'wake run' | 'wake refresh' | 'wake log' | 'wake install' | 'wake uninstall') return 0 ;;
    'lane collisions' | 'slot '* | 'health '*) return 0 ;;
    'desk brief' | 'desk note' | 'desk cursor' | 'desk machine') return 0 ;;
    'report slow') return 0 ;;
    'init '* | 'doctor '* | 'install-skill '* | 'map '* | 'up '* | 'board '*) return 0 ;;
    'train guard' | 'train validate' | 'train window' | 'train settings') return 0 ;;
    'train enable' | 'train disable' | 'train stop' | 'train start') return 0 ;;
    'train check' | 'train next' | 'train status' | 'train report' | 'train budget' | 'train statusline' | 'train note') return 0 ;;
    'train assemble' | 'train worktree' | 'train abandon' | 'train bump' | 'train followups' | 'train depart') return 0 ;;
  esac
  return 1
}

# HOPPER_HOME, or the checkout this file is in when it is sourced without bin/hopper.
cli_home() { printf '%s' "${HOPPER_HOME:-$(cd "${BASH_SOURCE[0]%/*}/../.." && pwd -P)}"; }

# The program must be built: there is none, or something in cli/ is newer (a folder is, after a
# file in it was deleted).
cli_outdated() { # HOME
  [ -x "$1/.build/hopper-cli" ] || return 0
  [ -n "$(find "$1/cli" -newer "$1/.build/hopper-cli" 2>/dev/null | head -n 1)" ]
}

# The go command: the one on PATH, or else the one the last build used, because launchd, systemd
# and cron start hopper with a short PATH.
cli_go() { # HOME
  local go
  go="$(command -v go)" || go="$(cat "$1/.build/go-path" 2>/dev/null)" || return 1
  [ -x "$go" ] || return 1
  printf '%s' "$go"
}

# Build the program when it must be, and set CLI to its path. 1: it couldn't be; stderr says why.
# Two at once each build their own and swap it in whole.
cli_ready() {
  local home go new
  home="$(cli_home)"
  CLI="$home/.build/hopper-cli"
  cli_outdated "$home" || return 0
  go="$(cli_go "$home")" || {
    printf 'hopper: hopper needs Go for this: install it (brew install go, or https://go.dev/dl) and run the command again.\n' >&2
    return 1
  }
  new="$CLI.new.$$"
  (mkdir -p "$home/.build" && : >"$new.start") 2>/dev/null || {
    printf "hopper: can't write in %s, where hopper builds its Go program; check its permissions.\n" "$home/.build" >&2
    return 1
  }
  printf 'hopper: building its Go program. The first time, Go may also download the version it needs.\n' >&2
  if ! "$go" build -C "$home/cli" -trimpath -buildvcs=false -o "$new" . </dev/null >&2; then
    rm -f "$new" "$new.start"
    printf "hopper: couldn't build hopper's Go program (see above); fix that and run the command again.\n" >&2
    return 1
  fi
  # Dated from the build's start, so an edit made during it counts as newer.
  if ! { touch -r "$new.start" "$new" && mv -f "$new" "$CLI"; }; then
    rm -f "$new" "$new.start"
    printf "hopper: couldn't put hopper's Go program in %s; check its permissions.\n" "$CLI" >&2
    return 1
  fi
  rm -f "$new.start"
  # Only a help for later; without it, a short PATH finds no go.
  { printf '%s\n' "$go" >"$new.path" && mv -f "$new.path" "$home/.build/go-path"; } 2>/dev/null || true
}

# hopper train stop, by the Go program. It is the kill switch, so it never waits for a build, and the
# program's word counts only when it exits 0 and says that it stopped: one that breaks off, or an empty
# file, which bash runs as a script with nothing in it, must not pass for a stop. Otherwise this
# returns, and cmd_train_stop reads the same arguments and does it. What a program that failed said is
# dropped, as that says it again; stderr of one that exits 0 is always shown.
cli_stop() { # train stop ARGS...
  local home cli out
  home="$(cli_home)"
  cli="$home/.build/hopper-cli"
  ! cli_outdated "$home" || return 0
  # An if and no case in there: bash 3.2 takes the ) of a pattern for the end of $(.
  out="$(
    { err="$(HOPPER_HOME="$home" "$cli" "$@" 2>&1 >&3 </dev/null)"; } 3>&1
    status=$?
    if [ "$status" -eq 0 ] && [ -n "$err" ]; then printf '%s\n' "$err" >&2; fi
    printf x # keeps the line ends before it
    exit "$status"
  )" || return 0
  case "$out" in 'stopped '*) ;; *) return 0 ;; esac
  printf '%s' "${out%x}"
  exit 0
}

# Run the program that is there, even an outdated one, without a build: for what Claude Code waits for
# and shows. Nothing without a program. The guard, or any other command, builds it.
cli_as_is() { # COMMAND ARGS...
  local home
  home="$(cli_home)"
  [ ! -x "$home/.build/hopper-cli" ] || HOPPER_HOME="$home" "$home/.build/hopper-cli" "$@" 2>/dev/null
}

# Become the Go program, for a moved command. It is told where this checkout is. Not for the guard, which
# must see how it ends, nor for the status line, which never fails. HOPPER_NO_BUILD=1 is for train status in
# the plugin's session-start hook, which has only 5 seconds; no other command looks at it.
cli_exec() { # COMMAND ARGS...
  if [ "$1 ${2:-}" = 'train guard' ]; then
    shift 2
    cli_guard "$@" || exit 2 # also when guard.sh is missing
    exit 0
  fi
  case "$1 ${2:-} ${HOPPER_NO_BUILD:-}" in
    'train statusline '*)
      cli_as_is "$@"
      exit 0
      ;;
    'train status 1')
      cli_as_is "$@"
      exit
      ;;
  esac
  cli_ready || exit 1
  HOPPER_HOME="$(cli_home)" exec "$CLI" "$@"
}
