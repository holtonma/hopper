# shellcheck shell=bash
# Sourced by bin/hopper. How shell commands write to the events log. The log itself, and
# `hopper events`, are in cli/internal/events: the only code that writes it. It is low-trust:
# anyone can append, and a forged line can only cause a false notification. No command may
# decide anything from it.

# shellcheck source=go.sh
. "${BASH_SOURCE[0]%/*}/go.sh"

# For the statusline and the map's live display, which read the log themselves.
events_file() { printf '%s/hopper/events.jsonl' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# TEXT on one line, at most 200 characters, for an event.
event_text() { # TEXT
  local t
  t="$(printf '%s' "$1" | tr '\n\r\t' '   ')"
  [ "${#t}" -le 200 ] || t="${t:0:199}…"
  printf '%s' "$t"
}

# Build the Go program before a lock is taken: building can take minutes, and others would give up
# waiting. This process's events then use that program, even when cli/ changes meanwhile, and
# aren't recorded when it couldn't be built: either way nothing is built under the lock. The
# command itself goes on.
EVENTS_CLI="" # "" before events_ready, "none" when there is no program, or its path
events_ready() {
  local CLI=""
  if cli_ready; then EVENTS_CLI="$CLI"; else EVENTS_CLI=none; fi
}

# {"reason": CODE} for the MORE of an event, or nothing without a code. docs/conductor.md lists them.
event_reason() { # CODE
  [ -z "$1" ] || printf '{"reason":"%s"}' "$1"
}

# Append one event. NOTIFY is true, false or "" (left out). MORE is a JSON object with the fields
# that only some events have, such as reason. Never fails the caller: a problem is a note on stderr.
events_append() { # KIND REPO REF TEXT [TRAIN] [NOTIFY] [MORE]
  local CLI="$EVENTS_CLI"
  [ "$CLI" != none ] && { [ -n "$CLI" ] || cli_ready; } && "$CLI" events-append "$1" "$2" "$3" "$4" "${5:-}" "${6:-}" ${7:+"$7"} </dev/null ||
    printf "hopper: couldn't record the %s event.\n" "$1" >&2
  return 0
}
