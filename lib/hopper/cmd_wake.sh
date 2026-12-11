#!/bin/bash
# Sourced by bin/hopper. hopper wake: resume Claude sessions (lanes, conductors, the desk)
# that stopped at a usage limit, once the limit resets. Panes are Rex blocks; a launchd
# agent (or cron) runs `hopper wake run` every 5 minutes. Local only: never needs gh.

WAKE_LABEL="com.github.holtonma.hopper.wake"
WAKE_PATTERN_DEFAULT='usage limit|limit reached|resets?( at)? [0-9]'

wake_dir() { printf '%s/hopper/wake' "${XDG_STATE_HOME:-$HOME/.local/state}"; }
wake_log() { printf '%s/hopper/wake.log' "${XDG_STATE_HOME:-$HOME/.local/state}"; }
wake_now() { printf '%s' "${HOPPER_NOW:-$(date +%s)}"; }                                            # tests set HOPPER_NOW
wake_file() { printf '%s/%s.json' "$(wake_dir)" "$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '_')"; } # BLOCK

cmd_wake() {
  command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  case "$sub" in
    register) cmd_wake_register "$@" ;;
    unregister) cmd_wake_unregister "$@" ;;
    list) cmd_wake_list "$@" ;;
    run) cmd_wake_run "$@" ;;
    install) cmd_wake_install "$@" ;;
    uninstall) cmd_wake_uninstall "$@" ;;
    '' | --help | -h) cmd_help wake ;;
    *) usage_error "unknown wake command: $sub (see hopper wake --help)" ;;
  esac
}

# ---- registering panes -------------------------------------------------------------------

cmd_wake_register() {
  local role="" block="${REX_BLOCK:-}" repo dir f
  while [ $# -gt 0 ]; do
    case "$1" in
      --role)
        [ $# -ge 2 ] || usage_error "--role needs lane, conductor or desk."
        role="$2"
        shift 2
        ;;
      --block)
        [ $# -ge 2 ] || usage_error "--block needs a Rex block ID."
        block="$2"
        shift 2
        ;;
      *) usage_error "unknown option for wake register: $1" ;;
    esac
  done
  case "$role" in lane | conductor | desk) ;; *) usage_error "wake register needs --role lane, conductor or desk." ;; esac
  if ! command -v rex >/dev/null 2>&1 || [ -z "$block" ]; then
    nothing "resume after limits needs rex: run this session in a Rex pane (REX_BLOCK), or pass --block."
  fi
  repo="$(origin_repo "$(git config --get remote.origin.url 2>/dev/null)")" || repo=""
  dir="$(pwd -P)"
  mkdir -p "$(wake_dir)" || die "can't create $(wake_dir)"
  f="$(wake_file "$block")"
  jq -n --arg b "$block" --arg role "$role" --arg repo "$(lower "$repo")" --arg dir "$dir" \
    --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
    {block: $b, role: $role, repo: (if $repo == "" then null else $repo end), dir: $dir,
     registered: $t, paused: null}' | publish "$f" || die "can't write $f"
  say "registered $block as a $role${repo:+ for $(lower "$repo")}; hopper wake run resumes it after a usage limit"
}

cmd_wake_unregister() {
  local block="${REX_BLOCK:-}" f
  while [ $# -gt 0 ]; do
    case "$1" in
      --block)
        [ $# -ge 2 ] || usage_error "--block needs a Rex block ID."
        block="$2"
        shift 2
        ;;
      *) usage_error "unknown option for wake unregister: $1" ;;
    esac
  done
  [ -n "$block" ] || usage_error "wake unregister needs --block (or REX_BLOCK)."
  f="$(wake_file "$block")"
  [ -f "$f" ] || nothing "$block isn't registered."
  rm -f "$f" || die "can't remove $f"
  say "unregistered $block"
}

cmd_wake_list() {
  local json=false f out="[]"
  [ "${1:-}" != --json ] || json=true
  [ $# -eq 0 ] || [ "$json" = true ] || usage_error "usage: hopper wake list [--json]"
  for f in "$(wake_dir)"/*.json; do
    [ -f "$f" ] || continue
    out="$(jq -c --slurpfile x "$f" '. + $x' <<<"$out" 2>/dev/null)" || continue
  done
  if [ "$json" = true ]; then
    printf '%s\n' "$out"
  else
    jq -r '.[] | "\(.block)  \(.role)\(if .repo then "  \(.repo)" else "" end)"
      + (if .paused then "  paused until \(.paused.reset_local)\(if .paused.sent then " (continue sent)" else "" end)" else "" end)' <<<"$out"
  fi
}

# ---- the reset time ------------------------------------------------------------------------

# The machine's time zone name (from /etc/localtime), else TZ, else UTC.
local_tz() {
  local l
  [ -z "${TZ:-}" ] || {
    printf '%s' "$TZ"
    return 0
  }
  l="$(readlink /etc/localtime 2>/dev/null)" || l=""
  case "$l" in */zoneinfo/*) printf '%s' "${l##*/zoneinfo/}" ;; *) printf 'UTC' ;; esac
}

# The epoch of the reset named in TEXT ("resets 3pm", "resets at 3:30pm (America/New_York)",
# "resets 15:00"): the first such time not before SEEN minus a minute. Nothing when TEXT has
# no reset time it can read.
wake_reset_time() { # TEXT SEEN
  local m tz="" h mi ap day d t
  m="$(printf '%s\n' "$1" | grep -Eio 'resets?( at)? [0-9]{1,2}(:[0-9]{2})? ?([ap]m)?( \([A-Za-z_]+(/[A-Za-z_+-]+)+\))?' | tail -n 1)"
  [ -n "$m" ] || return 0
  case "$m" in *'('*) tz="${m##*(}" && tz="${tz%)}" && m="${m%% (*}" ;; esac
  m="$(lower "$m" | sed -E 's/^resets?( at)? //; s/ //g')"
  ap=""
  case "$m" in *am) ap=am ;; *pm) ap=pm ;; esac
  m="${m%[ap]m}"
  h="${m%%:*}"
  mi=00
  case "$m" in *:*) mi="${m#*:}" ;; esac
  [[ "$h" =~ ^[0-9]{1,2}$ ]] && [[ "$mi" =~ ^[0-9]{2}$ ]] || return 0
  h=$((10#$h))
  if [ "$ap" = pm ] && [ "$h" -lt 12 ]; then h=$((h + 12)); fi
  if [ "$ap" = am ] && [ "$h" -eq 12 ]; then h=0; fi
  [ "$h" -le 23 ] && [ $((10#$mi)) -le 59 ] || return 0
  [ -n "$tz" ] || tz="$(local_tz)"
  for day in 0 1; do
    d="$(date_at "$(($2 + day * 86400))" "$tz" '%Y-%m-%d')" || return 0
    t="$(epoch_at "$d $(printf '%02d:%s' "$h" "$mi")" "$tz")" || return 0
    if [ -n "$t" ] && [ "$t" -ge $(($2 - 60)) ]; then
      printf '%s' "$t"
      return 0
    fi
  done
}

# ---- run -----------------------------------------------------------------------------------

# One pass over the registered panes: note new usage limits, and send "continue" to a pane
# whose limit has reset (2 minutes after the reset, at most once per reset).
cmd_wake_run() {
  [ $# -eq 0 ] || usage_error "usage: hopper wake run"
  command -v rex >/dev/null 2>&1 || die "rex isn't on PATH; hopper wake run needs it."
  local pat f st block screen tail_ now_s reset paused sent role repo when
  pat="$(config_get wake_pattern 2>/dev/null)" || pat=""
  [ -n "$pat" ] || pat="$WAKE_PATTERN_DEFAULT"
  now_s="$(wake_now)"
  for f in "$(wake_dir)"/*.json; do
    [ -f "$f" ] || continue
    st="$(cat "$f")" || st=""
    if ! jq -e .block >/dev/null 2>&1 <<<"$st"; then
      rm -f "$f" # unreadable: register the pane again
      continue
    fi
    block="$(jq -r .block <<<"$st")"
    role="$(jq -r .role <<<"$st")"
    repo="$(jq -r '.repo // empty' <<<"$st")"
    if ! screen="$(rex capture -b "$block" --trim 2>/dev/null)"; then
      rm -f "$f"
      say "$block is gone; unregistered it"
      continue
    fi
    tail_="$(printf '%s\n' "$screen" | tail -n 15)"
    paused="$(jq -c '.paused' <<<"$st")"
    if ! printf '%s\n' "$tail_" | grep -Eiq "$pat"; then
      # Working (or idle) again: forget the pause.
      [ "$paused" = null ] || jq '.paused = null' <<<"$st" | publish "$f"
      continue
    fi
    sent="$(jq -r '.paused.sent // false' <<<"$st")"
    # The same limit still on screen reads as the same reset, counted from when it was first
    # seen. A new limit is one with another reset time, or text still there an hour after
    # "continue" was sent (a limit at the same clock time, a day later).
    local new=false seen
    if [ "$paused" = null ]; then
      new=true
    elif [ "$sent" = true ]; then
      seen="$(jq -r .paused.seen <<<"$st")"
      reset="$(wake_reset_time "$tail_" "$seen")"
      if { [ -n "$reset" ] && [ "$reset" != "$(jq -r .paused.reset <<<"$st")" ]; } ||
        [ "$now_s" -ge $(($(jq -r '.paused.sent_at // .paused.reset' <<<"$st") + 3600)) ]; then
        new=true
      fi
    fi
    if [ "$new" = true ]; then
      reset="$(wake_reset_time "$tail_" "$now_s")"
      local guessed=false
      if [ -z "$reset" ]; then
        reset=$((now_s + 1800))
        guessed=true
      fi
      when="$(date_at "$reset" "$(local_tz)" '%H:%M')"
      jq --argjson r "$reset" --argjson s "$now_s" --arg w "$when" --argjson g "$guessed" \
        '.paused = {reset: $r, reset_local: $w, guessed: $g, seen: $s, sent: false}' <<<"$st" | publish "$f"
      events_append paused "$repo" "" "$role $block hit a usage limit; it resumes after $when$([ "$guessed" = false ] || printf ' (reset time unreadable; trying then)')"
      say "$block ($role): usage limit, resuming after $when"
      continue
    fi
    [ "$sent" != true ] || continue
    reset="$(jq -r .paused.reset <<<"$st")"
    [ "$now_s" -ge $((reset + 120)) ] || continue
    if rex send -b "$block" continue >/dev/null 2>&1 && rex send-key -b "$block" enter >/dev/null 2>&1; then
      jq --argjson t "$now_s" '.paused.sent = true | .paused.sent_at = $t' <<<"$st" | publish "$f"
      events_append resumed "$repo" "" "$role $block resumed after its usage limit"
      say "$block ($role): sent continue"
    else
      printf "hopper: couldn't send continue to %s; trying again next run.\n" "$block" >&2
    fi
  done
}

# ---- the launchd agent -----------------------------------------------------------------------

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }

# PATH for the agent: the folders of hopper, jq and rex, then /usr/bin:/bin. launchd's own
# PATH has none of them.
wake_path() { # HOPPER JQ REX
  local p="" d
  for d in "$(dirname "$1")" "$(dirname "$2")" "$(dirname "$3")" /usr/bin /bin; do
    case ":$p:" in *":$d:"*) ;; *) p="$p${p:+:}$d" ;; esac
  done
  printf '%s' "$p"
}

wake_plist() { # HOPPER PATH LOG
  local h p l
  h="$(xml_escape "$1")"
  p="$(xml_escape "$2")"
  l="$(xml_escape "$3")"
  cat <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$WAKE_LABEL</string>
  <key>ProgramArguments</key>
  <array><string>$h</string><string>wake</string><string>run</string></array>
  <key>StartInterval</key><integer>300</integer>
  <key>RunAtLoad</key><true/>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>$p</string></dict>
  <key>StandardOutPath</key><string>$l</string>
  <key>StandardErrorPath</key><string>$l</string>
</dict>
</plist>
EOF
}

wake_plist_file() { printf '%s/Library/LaunchAgents/%s.plist' "$HOME" "$WAKE_LABEL"; }

cmd_wake_install() {
  local dry=false hop jqb rexb path log f
  case "${1:-}" in
    '') ;;
    --dry-run) dry=true ;;
    *) usage_error "usage: hopper wake install [--dry-run]" ;;
  esac
  hop="$HOPPER_HOME/bin/hopper"
  jqb="$(command -v jq)" || die "jq isn't on PATH; install it first."
  rexb="$(command -v rex)" || die "rex isn't on PATH; hopper wake needs it to read and resume panes."
  path="$(wake_path "$hop" "$jqb" "$rexb")"
  log="$(wake_log)"
  if [ "$(uname -s)" != Darwin ]; then
    say "launchd is macOS only. Add this line with crontab -e:"
    printf '*/5 * * * * PATH=%s %s wake run >>%s 2>&1\n' "$path" "$hop" "$log"
    return 0
  fi
  if [ "$dry" = true ]; then
    wake_plist "$hop" "$path" "$log"
    return 0
  fi
  f="$(wake_plist_file)"
  mkdir -p "$(dirname "$f")" "$(dirname "$log")" || die "can't create $(dirname "$f")"
  wake_plist "$hop" "$path" "$log" | publish "$f" || die "can't write $f"
  launchctl bootout "gui/$(id -u)/$WAKE_LABEL" >/dev/null 2>&1 || true
  launchctl bootstrap "gui/$(id -u)" "$f" || die "launchctl couldn't load $f; see its message above."
  say "installed $f: hopper wake run every 5 minutes (log: $log)"
}

cmd_wake_uninstall() {
  local f
  [ $# -eq 0 ] || usage_error "usage: hopper wake uninstall"
  f="$(wake_plist_file)"
  [ -f "$f" ] || nothing "the wake agent isn't installed."
  launchctl bootout "gui/$(id -u)/$WAKE_LABEL" >/dev/null 2>&1 || true
  rm -f "$f" || die "can't remove $f"
  say "removed $f"
}
