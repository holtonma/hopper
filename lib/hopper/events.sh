# shellcheck shell=bash
# Sourced by bin/hopper. The events log: one JSON line per thing the owner may want to hear
# about (a train shipped, a car bumped, an item parked, ...). The /conductor and /desk
# sessions read it with `hopper events` and push it to the owner's phone. It is low-trust:
# anyone can append, and a forged line can only cause a false notification.

events_file() { printf '%s/hopper/events.jsonl' "${XDG_STATE_HOME:-$HOME/.local/state}"; }
desk_alive_file() { printf '%s/hopper/desk.alive' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# Append one event. NOTIFY is true, false or "" (left out). Never fails the caller: a problem
# is a note on stderr.
# TEXT on one line, at most 200 characters, for an event.
event_text() { # TEXT
  local t
  t="$(printf '%s' "$1" | tr '\n\r\t' '   ')"
  [ "${#t}" -le 200 ] || t="${t:0:199}…"
  printf '%s' "$t"
}

events_append() { # KIND REPO REF TEXT [TRAIN] [NOTIFY]
  local f lock i line
  f="$(events_file)"
  line="$(jq -cn --arg kind "$1" --arg repo "$2" --arg ref "$3" --arg text "$4" \
    --arg train "${5:-}" --arg notify "${6:-}" --arg time "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
    {time: $time, kind: $kind, repo: (if $repo == "" then null else $repo end),
     ref: (if $ref == "" then null else $ref end), text: $text,
     train: (if $train == "" then null else $train end)}
    + (if $notify == "" then {} else {notify: ($notify == "true")} end)' 2>/dev/null)" || {
      printf "hopper: couldn't record the %s event.\n" "$1" >&2
      return 0
    }
  mkdir -p "$(dirname "$f")" 2>/dev/null || {
    printf "hopper: couldn't record the %s event (no folder for %s).\n" "$1" "$f" >&2
    return 0
  }
  # A short lock, so two writers never interleave a line.
  lock="$f.lock"
  for i in 1 2 3 4 5 6 7 8 9 10; do
    mkdir "$lock" 2>/dev/null && break
    [ "$i" -lt 10 ] || {
      printf "hopper: couldn't record the %s event (%s is locked).\n" "$1" "$lock" >&2
      return 0
    }
    sleep 1
  done
  printf '%s\n' "$line" >>"$f" 2>/dev/null ||
    printf "hopper: couldn't record the %s event in %s.\n" "$1" "$f" >&2
  rmdir "$lock" 2>/dev/null || true
  return 0
}

events_count() {
  local f
  f="$(events_file)"
  if [ -f "$f" ]; then wc -l <"$f" | tr -d ' '; else printf '0'; fi
}

# hopper events [--since N] [--wait SECONDS] [--repo O/R] [--kind K,K] [--as desk] [--json]
# hopper events --end | --desk-alive
cmd_events() {
  local since=0 wait=0 repo="" kinds="" json=false as="" f deadline n out
  command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
  while [ $# -gt 0 ]; do
    case "$1" in
      --since | --wait | --repo | --kind | --as)
        [ $# -ge 2 ] || usage_error "$1 needs a value."
        case "$1" in
          --since)
            [[ "$2" =~ ^[0-9]+$ ]] || usage_error "--since takes a line number: $2"
            since="$2"
            ;;
          --wait)
            [[ "$2" =~ ^[0-9]+$ ]] || usage_error "--wait takes seconds: $2"
            wait="$2"
            ;;
          --repo)
            valid_repo "$2" || usage_error "--repo takes owner/repo: $2"
            repo="$(lower "$2")"
            ;;
          --kind) kinds="$2" ;;
          --as)
            [ "$2" = desk ] || usage_error "--as takes desk."
            as=desk
            ;;
        esac
        shift 2
        ;;
      --json)
        json=true
        shift
        ;;
      --end)
        [ $# -eq 1 ] || usage_error "--end goes on its own."
        events_count
        printf '\n'
        return 0
        ;;
      --desk-alive)
        [ $# -eq 1 ] || usage_error "--desk-alive goes on its own."
        f="$(desk_alive_file)"
        [ -f "$f" ] && [ -n "$(find "$f" -mmin -65 2>/dev/null)" ] && exit 0
        exit 1
        ;;
      *) usage_error "unknown option for events: $1 (see hopper --help)" ;;
    esac
  done
  if [ "$as" = desk ]; then
    mkdir -p "$(dirname "$(desk_alive_file)")" && touch "$(desk_alive_file)" ||
      printf "hopper: couldn't mark the desk as running.\n" >&2
  fi
  f="$(events_file)"
  deadline=$(($(date +%s) + wait))
  while :; do
    out=""
    n="$(events_count)"
    if [ -f "$f" ] && [ "$n" -gt "$since" ]; then
      out="$(sed -n "$((since + 1)),${n}p" "$f" | jq -c --arg repo "$repo" --arg kinds "$kinds" '
        select(type == "object")
        | select($repo == "" or ((.repo // "") | ascii_downcase) == $repo)
        | select($kinds == "" or ((.kind // "") as $k | $kinds | split(",") | index($k) != null))' 2>/dev/null)" ||
        out="$(sed -n "$((since + 1)),${n}p" "$f" | while IFS= read -r l; do
          jq -c --arg repo "$repo" --arg kinds "$kinds" '
            select(type == "object")
            | select($repo == "" or ((.repo // "") | ascii_downcase) == $repo)
            | select($kinds == "" or ((.kind // "") as $k | $kinds | split(",") | index($k) != null))' \
            <<<"$l" 2>/dev/null || true
        done)"
    fi
    if [ -n "$out" ] || [ "$wait" -eq 0 ] || [ "$(date +%s)" -ge "$deadline" ]; then break; fi
    # Only new lines can match from here on.
    if [ "$n" -gt "$since" ]; then since="$n"; fi
    sleep 2
    [ "$as" != desk ] || touch "$(desk_alive_file)" 2>/dev/null || true
  done
  if [ "$json" = true ]; then
    jq -cs --argjson end "$n" '{end: $end, events: .}' <<<"$out"
  else
    [ -z "$out" ] || jq -r '"\(.time)  \(.kind)  \(.repo // "-")\(if .ref then "  \(.ref)" else "" end)  \(.text)"' <<<"$out"
  fi
  [ -n "$out" ] || exit 3
}
