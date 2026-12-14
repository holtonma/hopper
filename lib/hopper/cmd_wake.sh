#!/bin/bash
# Sourced by bin/hopper. hopper wake: resume Claude sessions (lanes, conductors, the desk)
# that stopped at a usage limit, once the limit resets. Panes are Rex blocks; a launchd
# agent, a systemd user timer or cron runs `hopper wake run` every 5 minutes. Local only: never needs gh.

WAKE_LABEL="com.github.holtonma.hopper.wake"
WAKE_UNIT="hopper-wake" # the systemd service and timer
# How Claude Code's limit banner starts, without its reset time. The config's wake_pattern
# replaces it. WAKE_REACHED is the part that counts even with no reset time after it.
WAKE_REACHED='(claude )?(usage |weekly |session |[0-9]+-hour )limit reached'
WAKE_PATTERN_DEFAULT="you( have|'ve|’ve) hit your ([a-z0-9-]+ ){0,3}limit|$WAKE_REACHED"
WAKE_MONTHS='jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec'
# "resets 3pm", "resets at 3:30pm (America/New_York)", "resets 15:00", "resets Nov 20 at 11pm".
WAKE_RESET="resets?( at)? (($WAKE_MONTHS)[a-z]* [0-9]{1,2},?( at)? )?[0-9]{1,2}(:[0-9]{2})? ?([ap]m)?( \\((utc|[a-z_]+(/[a-z_+-]+)+)\\))?"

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
    log) cmd_wake_log "$@" ;;
    install) cmd_wake_install "$@" ;;
    uninstall) cmd_wake_uninstall "$@" ;;
    '' | --help | -h) cmd_help wake ;;
    *) usage_error "unknown wake command: $sub (see hopper wake --help)" ;;
  esac
}

# ---- Rex -----------------------------------------------------------------------------------

# rex SUB on BLOCK. -s takes a full block ID too, and without it rex looks for -b only in the
# session it runs in.
wake_rex() { # SUB BLOCK [ARG...]
  local sub="$1" block="$2"
  shift 2
  rex "$sub" -s "$block" -b "$block" "$@"
}

# BLOCK's screen in WAKE_SCREEN, or 1 with rex's message in WAKE_ERR.
WAKE_SCREEN=""
WAKE_ERR=""
wake_capture() { # BLOCK
  local tmp rc=0
  tmp="$(mktemp "${TMPDIR:-/tmp}/hopper-wake.XXXXXX")" || die "can't make a temp file."
  WAKE_SCREEN="$(wake_rex capture "$1" --trim 2>"$tmp")" || rc=1
  WAKE_ERR="$(cat "$tmp")"
  rm -f "$tmp"
  return "$rc"
}

# True when WAKE_ERR says that BLOCK doesn't exist, not that rex failed in some other way.
wake_not_found() { # BLOCK
  case "$WAKE_ERR" in *"target \"$1\" not found"*) return 0 ;; esac
  return 1
}

# The state that the program in BLOCK reports (working, idle, waiting, ...), or nothing. Records
# with an id belong to other programs (rex-pair).
wake_program_state() { # BLOCK
  rex block call -s "$1" -b "$1" program_status '{}' 2>/dev/null |
    jq -r '[.records[]? | select(has("id") | not)][0].state // empty' 2>/dev/null || true
}

# True when the program in BLOCK says it is working or waiting for an answer. With no report, the
# two-run rule decides alone.
wake_busy() { # BLOCK
  case "$(wake_program_state "$1")" in '' | idle | "done" | error | failed) return 1 ;; esac
  return 0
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
  if ! wake_capture "$block"; then
    ! wake_not_found "$block" ||
      die "Rex can't find $block; run this in the session's own pane or pass its --block."
    die "couldn't read $block with rex ($(event_text "${WAKE_ERR:-no message}")); try again."
  fi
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
  local json=false f out="[]" new
  [ "${1:-}" != --json ] || json=true
  [ $# -eq 0 ] || [ "$json" = true ] || usage_error "usage: hopper wake list [--json]"
  for f in "$(wake_dir)"/*.json; do
    [ -f "$f" ] || continue
    # A damaged file, or one removed just now, leaves the others listed.
    new="$(jq -c --slurpfile x "$f" '. + $x' <<<"$out" 2>/dev/null)" || continue
    out="$new"
  done
  if [ "$json" = true ]; then
    printf '%s\n' "$out"
  else
    jq -r '.[] | "\(.block)  \(.role)\(if .repo then "  \(.repo)" else "" end)"
      + (if .paused then "  paused until \(.paused.reset_local)\(if .paused.sent then " (continue sent)" else "" end)" else "" end)' <<<"$out"
  fi
}

# The last lines of the log, so that a session never has to name its path (the guard protects
# that folder).
cmd_wake_log() {
  local n=20 f
  if [ $# -gt 0 ]; then
    [ $# -eq 2 ] && [ "$1" = -n ] && [[ "$2" =~ ^[1-9][0-9]{0,5}$ ]] ||
      usage_error "usage: hopper wake log [-n N] (N is a number of lines, 1 or more)"
    n="$2"
  fi
  f="$(wake_log)"
  [ -s "$f" ] || nothing "the wake log is empty; hopper wake install starts the agent that writes it."
  tail -n "$n" "$f"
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
# "resets 15:00"): the first such time not before SEEN minus a minute. With a date ("resets Nov
# 20 at 11pm") it is that date in the year nearest SEEN, also when it has passed. Nothing when
# TEXT has no reset time it can read.
wake_reset_time() { # TEXT SEEN
  local m tz="" h mi ap day d t mon="" dom="" y rest
  local dated="^($WAKE_MONTHS)[a-z]* ([0-9]{1,2}),?( at)? (.*)\$"
  m="$(printf '%s\n' "$1" | LC_ALL=C grep -aEio "$WAKE_RESET" | tail -n 1)"
  [ -n "$m" ] || return 0
  case "$m" in *'('*) tz="${m##*(}" && tz="${tz%)}" && m="${m%% (*}" ;; esac
  m="$(lower "$m" | sed -E 's/^resets?( at)? //')"
  if [[ "$m" =~ $dated ]]; then
    mon="${BASH_REMATCH[1]}"
    dom="${BASH_REMATCH[2]}"
    m="${BASH_REMATCH[4]}"
  fi
  m="${m// /}"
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
  if [ -n "$mon" ]; then
    rest="${WAKE_MONTHS%%"$mon"*}" # 4 characters for each month before it
    mon=$((${#rest} / 4 + 1))
    y="$(date_at "$2" "$tz" '%Y')" || return 0
    for d in 0 1 -1; do
      t="$(epoch_at "$(printf '%04d-%02d-%02d %02d:%s' $((y + d)) "$mon" $((10#$dom)) "$h" "$mi")" "$tz")" || continue
      if [ -n "$t" ] && [ "$t" -ge $(($2 - 180 * 86400)) ] && [ "$t" -le $(($2 + 186 * 86400)) ]; then
        printf '%s' "$t"
        return 0
      fi
    done
    return 0
  fi
  for day in 0 1; do
    d="$(date_at "$(($2 + day * 86400))" "$tz" '%Y-%m-%d')" || return 0
    t="$(epoch_at "$d $(printf '%02d:%s' "$h" "$mi")" "$tz")" || return 0
    if [ -n "$t" ] && [ "$t" -ge $(($2 - 60)) ]; then
      printf '%s' "$t"
      return 0
    fi
  done
}

# ---- reading the screen --------------------------------------------------------------------

# What a captured screen (stdin) shows, as JSON. jq, since launchd's C locale breaks sed and
# grep on these characters.
#   prompt  the whole input box is there and empty: one line, only ❯ or >, between two rules
#   auto    Claude Code is working, or will go on by itself
#   above   what is above the box: the same on two runs means an idle pane. The footer isn't
#           part of it: status lines change while nothing happens.
#   line    the last message line above the box (of 5), without its bullet; hints and the
#           "Worked for 3m" line that can follow a limit banner are passed over
#   near    the last line with limit words, for the log
wake_read_screen() {
  tail -n 60 | jq -Rsc '
    def rule: test("^\\s*[╭╰┌└├]?[─━]{3,}");
    def promptline: test("^\\s*[│┃]?\\s*[❯>]\\s*[│┃]?$");
    def hint: test("^\\s*(⎿\\s*)?/[a-z][a-z-]*( |$)")
      or test("^\\s*[✻✽✶✳✢·*]\\s+\\S+ for [0-9]+[smhd]");
    def drop_hints: if length > 0 and (.[-1] | hint) then .[:-1] | drop_hints else . end;
    def near: [.[] | select(. != "")][-15:]
      | [.[] | select(test("usage limit|hit your .*limit|limit reached|resets? (at )?[0-9]"; "i"))][-1] // "";
    (split("\n") | map(gsub(" "; " ") | sub("\\s+$"; ""))) as $l
    | [range($l | length) | select($l[.] | rule)] as $r
    | (if ($r | length) >= 2 and $r[-1] == $r[-2] + 2 and ($l[$r[-2] + 1] | promptline)
       then $r[-2] else null end) as $box
    | (if $box == null then [] else $l[$box + 3:] | until(length == 0 or .[-1] != ""; .[:-1]) end) as $below
    | if $box == null or ($below | length) > 8 or any($below[]; test("^\\s*[│┃]?\\s*[❯>]( |$)"))
      then {prompt: false, auto: false, above: "", line: "", near: ($l | near)}
      else $l[:$box] as $up
        | [$up[] | select(. != "" and (rule | not))][-5:] as $last
        | {prompt: true,
           auto: any($below[], $last[]; test("esc to interrupt|continu(e|ing) automatically"; "i")),
           above: ($up[-40:] | join("\n")),
           line: (($last | drop_hints | .[-1] // "") | sub("^[\\s⎿⏺●•│]+"; "")),
           near: ($up | near)}
      end'
}

# True when LINE, all of it, is a limit banner: PATTERN and a reset time, or a "limit reached"
# (or the owner's own wake_pattern) alone. Limit words in a sentence or in quotes don't match.
wake_is_banner() { # LINE PATTERN
  local bare="$2"
  [ "$2" != "$WAKE_PATTERN_DEFAULT" ] || bare="$WAKE_REACHED"
  printf '%s\n' "$1" | LC_ALL=C grep -aEiq "^($2)[^a-z0-9]*(your limit )?$WAKE_RESET\.?\$" ||
    printf '%s\n' "$1" | LC_ALL=C grep -aEiq "^($bare)[^a-z0-9]*(try again later)?\.?\$"
}

wake_dated() { printf '%s\n' "$1" | LC_ALL=C grep -aEiq "resets?( at)? ($WAKE_MONTHS)"; } # LINE
wake_sum() { printf '%s' "$1" | cksum | tr ' ' '-'; }                                     # TEXT

# ---- run -----------------------------------------------------------------------------------

WAKE_LOCK_DIR=""
wake_unlock() { lock_drop "$WAKE_LOCK_DIR"; }

# One pass over the registered panes: note new usage limits, and send "continue" to a pane
# whose limit has reset (2 minutes after the reset, at most once per reset). Typing into a
# working session is worse than missing a limit, so a pane counts as stopped only when the
# banner is the last thing above an empty prompt and two runs saw the same screen. One pass at
# a time: two at once (the timer and an old cron line) would both send "continue".
cmd_wake_run() {
  [ $# -eq 0 ] || usage_error "usage: hopper wake run"
  command -v rex >/dev/null 2>&1 || die "rex isn't on PATH; hopper wake run needs it."
  local pat f st block scr line near sum old at now_s reset paused sent role repo when new guessed dated
  local locked=0
  [ -d "$(wake_dir)" ] || return 0 # no pane was ever registered
  WAKE_LOCK_DIR="$(wake_dir)/.run"
  trap 'wake_unlock' EXIT
  trap 'wake_unlock; exit 130' INT
  trap 'wake_unlock; exit 143' TERM
  lock_take "$WAKE_LOCK_DIR" 30 || locked=$?
  case "$locked" in
    0) ;;
    1)
      printf 'hopper: another hopper wake run is still going; this one did nothing.\n' >&2
      return 0
      ;;
    *) die "can't write in $(wake_dir); check its permissions." ;;
  esac
  pat="$(config_get wake_pattern 2>/dev/null)" || pat=""
  [ -n "$pat" ] || pat="$WAKE_PATTERN_DEFAULT"
  now_s="$(wake_now)"
  for f in "$(wake_dir)"/*.json; do
    [ -f "$f" ] || continue
    st="$(jq -c . "$f" 2>/dev/null)" || st=""
    if ! jq -e .block >/dev/null 2>&1 <<<"$st"; then
      rm -f "$f" # unreadable: register the pane again
      continue
    fi
    block="$(jq -r .block <<<"$st")"
    role="$(jq -r .role <<<"$st")"
    repo="$(jq -r '.repo // empty' <<<"$st")"
    if ! wake_capture "$block"; then
      if wake_not_found "$block"; then
        rm -f "$f"
        say "$block is gone; unregistered it"
      else
        printf "hopper: couldn't read %s with rex (%s); it stays registered, trying again next run.\n" \
          "$block" "$(event_text "${WAKE_ERR:-no message}")" >&2
      fi
      continue
    fi
    if ! scr="$(wake_read_screen <<<"$WAKE_SCREEN")" || [ -z "$scr" ]; then
      printf "hopper: couldn't make sense of %s's screen; trying again next run.\n" "$block" >&2
      continue
    fi
    sent="$(jq -r '.paused.sent // false' <<<"$st")"
    line="$(jq -r 'if .prompt and (.auto | not) then .line else "" end' <<<"$scr")"
    if [ -z "$line" ] || ! wake_is_banner "$line" "$pat" || wake_busy "$block"; then
      # Working (or idle) again: forget the pause. Say once which limit words were passed over,
      # so that a banner hopper doesn't know shows in the log.
      near="$(jq -r .near <<<"$scr")"
      sum=""
      [ -z "$near" ] || sum="$(wake_sum "$near")"
      if [ -n "$sum" ] && [ "$sum" != "$(jq -r '.near // empty' <<<"$st")" ]; then
        # Not the banner that "continue" was just sent for, still in view above it.
        old="$(jq -r 'if .paused.sent then .paused.line // "" else "" end' <<<"$st")"
        if [ -z "$old" ] || [ "${near%"$old"}" = "$near" ]; then
          say "$block ($role): limit words on screen, but not a limit banner over an empty, idle prompt; left alone: $(event_text "$near")"
        fi
      fi
      old="$st"
      st="$(jq -c --arg n "$sum" '.paused = null | del(.screen, .screen_at, .near)
        | if $n == "" then . else .near = $n end' <<<"$st")"
      [ "$st" = "$old" ] || publish "$f" <<<"$st"
      continue
    fi
    sum="$(wake_sum "$(jq -r .above <<<"$scr")")"
    if [ "$sum" != "$(jq -r '.screen // empty' <<<"$st")" ]; then
      jq --arg s "$sum" --argjson t "$now_s" '.screen = $s | .screen_at = $t' <<<"$st" | publish "$f"
      continue
    fi
    at="$(jq -r .screen_at <<<"$st")"
    [ "$now_s" -ge $((at + 60)) ] || continue # a run right after another proves nothing
    dated=false
    ! wake_dated "$line" || dated=true
    # A date never means another day, so one "continue" is all it gets.
    if [ "$dated" = true ] && jq -e --arg l "$line" '.sent_dated // [] | index([$l])' >/dev/null <<<"$st"; then continue; fi
    # A pause belongs to its banner: another text is a new limit, sent or not.
    paused="$(jq -c '.paused' <<<"$st")"
    old="$(jq -r '.paused.line // empty' <<<"$st")"
    new=false
    if [ "$paused" = null ]; then
      new=true
    elif [ -z "$old" ]; then
      # Noted by an older hopper, which didn't keep the text: the same limit only if it resets
      # at the same time.
      if [ "$(jq -r .paused.guessed <<<"$st")" = true ] ||
        [ "$(wake_reset_time "$line" "$(jq -r .paused.seen <<<"$st")")" != "$(jq -r .paused.reset <<<"$st")" ]; then
        new=true
      else
        st="$(jq -c --arg l "$line" '.paused.line = $l' <<<"$st")"
        publish "$f" <<<"$st"
      fi
    elif [ "$old" != "$line" ]; then
      new=true
    fi
    # The same text still there an hour after "continue" was sent is a new limit at the same
    # clock time, a day later.
    if [ "$new" = false ] && [ "$sent" = true ] && [ "$dated" = false ] &&
      [ "$now_s" -ge $(($(jq -r '.paused.sent_at // .paused.reset' <<<"$st") + 3600)) ]; then
      new=true
    fi
    if [ "$new" = true ]; then
      # Counted from when this screen was first seen: the reset may have passed since.
      reset="$(wake_reset_time "$line" "$at")"
      guessed=false
      if [ -z "$reset" ]; then
        reset=$((at + 1800))
        guessed=true
      fi
      when='%H:%M'
      [ $((reset - now_s)) -le 86400 ] || when='%Y-%m-%d %H:%M'
      when="$(date_at "$reset" "$(local_tz)" "$when")"
      jq --argjson r "$reset" --argjson s "$at" --arg w "$when" --argjson g "$guessed" --arg l "$line" \
        '.paused = {reset: $r, reset_local: $w, guessed: $g, seen: $s, sent: false, line: $l}' <<<"$st" | publish "$f"
      events_append paused "$repo" "" "$role $block hit a usage limit; it resumes after $when$([ "$guessed" = false ] || printf ' (reset time unreadable; trying then)')"
      say "$block ($role): usage limit, resuming after $when"
      continue
    fi
    [ "$sent" != true ] || continue
    reset="$(jq -r .paused.reset <<<"$st")"
    [ "$now_s" -ge $((reset + 120)) ] || continue
    if ! wake_rex send "$block" continue >/dev/null 2>&1; then
      printf "hopper: couldn't send continue to %s; trying again next run.\n" "$block" >&2
    elif ! wake_rex send-key "$block" enter >/dev/null 2>&1; then
      printf "hopper: typed continue in %s but couldn't press Enter; press it there.\n" "$block" >&2
    else
      jq --argjson t "$now_s" --arg l "$line" --argjson d "$dated" '.paused.sent = true | .paused.sent_at = $t
        | del(.screen, .screen_at) | if $d then .sent_dated = (.sent_dated // []) + [$l] else . end' <<<"$st" | publish "$f"
      events_append resumed "$repo" "" "$role $block resumed after its usage limit"
      say "$block ($role): sent continue"
    fi
  done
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

wake_plist() { # HOPPER PATH LOG
  agent_plist "$WAKE_LABEL" "$2" "$3" '<key>StartInterval</key><integer>300</integer>
  <key>RunAtLoad</key><true/>' "$1" wake run
}

# ---- the systemd user timer ------------------------------------------------------------------

# True when this user's systemd answers. Not is-system-running: one failed unit of any kind
# makes that fail.
wake_systemd() { systemctl --user show-environment >/dev/null 2>&1; }

# The folders the units can be in, one per line: the shell's, the usual one, and where systemd
# has them from. The shell that installed them may have had another XDG_CONFIG_HOME.
wake_unit_dirs() {
  local u f
  printf '%s\n' "${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user" "$HOME/.config/systemd/user"
  for u in timer service; do
    f="$(systemctl --user show -p FragmentPath --value "$WAKE_UNIT.$u" 2>/dev/null)" || f=""
    case "$f" in */"$WAKE_UNIT.$u") printf '%s\n' "${f%/*}" ;; esac
  done
}

# The one to install in: the first that systemd reads. It doesn't see what the shell exports, so
# XDG_CONFIG_HOME counts only when systemd lists that folder too.
wake_unit_dir() {
  local d paths
  paths="$(systemctl --user show -p UnitPath --value 2>/dev/null)" || paths=""
  while IFS= read -r d; do
    case " $paths " in
      *" $d "*)
        printf '%s' "$d"
        return 0
        ;;
    esac
  done <<<"$(wake_unit_dirs)"
  printf '%s' "$HOME/.config/systemd/user"
}

# TEXT for a double-quoted value in a unit file.
unit_escape() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/%/%%/g'; }

# The oneshot that the timer starts. The variables that say where hopper's files are, and TZ,
# are passed on when set. The time limit is for a rex that hangs: no other run starts meanwhile.
wake_service() { # HOPPER PATH LOG
  local log v
  log="$(printf '%s' "$3" | sed 's/%/%%/g')" # not a quoted value
  cat <<EOF
[Unit]
Description=hopper wake run: resume sessions stopped at a usage limit

[Service]
Type=oneshot
TimeoutStartSec=4min
Environment="PATH=$(unit_escape "$2")"
EOF
  for v in XDG_STATE_HOME XDG_CONFIG_HOME TZ; do
    [ -z "${!v:-}" ] || printf 'Environment="%s=%s"\n' "$v" "$(unit_escape "${!v}")"
  done
  cat <<EOF
ExecStart="$(unit_escape "$1")" wake run
StandardOutput=append:$log
StandardError=append:$log
EOF
}

wake_timer() {
  cat <<EOF
[Unit]
Description=hopper wake run every 5 minutes

[Timer]
OnActiveSec=0
OnCalendar=*:0/5

[Install]
WantedBy=timers.target
EOF
}

# What can keep the timer from working as expected: lingering, and an old cron line.
wake_timer_notes() {
  case "$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null)" in
    yes) ;;
    no) say "Lingering is off, so the timer stops when you log out. To keep it running: loginctl enable-linger" ;;
    *) say "Couldn't tell whether lingering is on; if it's off, the timer stops when you log out. To turn it on: loginctl enable-linger" ;;
  esac
  if crontab -l 2>/dev/null | grep -v '^[[:space:]]*#' | grep 'hopper wake run' >/dev/null; then
    say "Your crontab runs hopper wake run too; remove that line with crontab -e"
  fi
}

wake_install_systemd() { # HOPPER PATH LOG DRY
  local d
  d="$(wake_unit_dir)"
  if [ "$4" = true ]; then
    printf '# %s\n' "$d/$WAKE_UNIT.service"
    wake_service "$1" "$2" "$3"
    printf '\n# %s\n' "$d/$WAKE_UNIT.timer"
    wake_timer
    return 0
  fi
  mkdir -p "$d" "$(dirname "$3")" || die "can't create $d or $(dirname "$3")"
  wake_service "$1" "$2" "$3" | publish "$d/$WAKE_UNIT.service" || die "can't write $d/$WAKE_UNIT.service"
  wake_timer | publish "$d/$WAKE_UNIT.timer" || die "can't write $d/$WAKE_UNIT.timer"
  systemctl --user daemon-reload || die "systemd couldn't reload its units; see its message above."
  systemctl --user enable "$WAKE_UNIT.timer" || die "systemd couldn't enable $WAKE_UNIT.timer; see its message above."
  # Not enable --now: that leaves a timer from an earlier install as it was.
  systemctl --user restart "$WAKE_UNIT.timer" || die "systemd couldn't start $WAKE_UNIT.timer; see its message above."
  say "installed $d/$WAKE_UNIT.timer: hopper wake run every 5 minutes (log: $3)"
  wake_timer_notes
}

wake_uninstall_systemd() {
  local d dirs found="" up=false
  ! wake_systemd || up=true
  dirs="$(wake_unit_dirs)"
  while IFS= read -r d; do
    if [ -f "$d/$WAKE_UNIT.timer" ] || [ -f "$d/$WAKE_UNIT.service" ]; then found="$d"; fi
  done <<<"$dirs"
  if [ -z "$found" ]; then
    [ "$up" = true ] ||
      nothing "the wake agent isn't in $HOME/.config/systemd/user, and systemd can't be asked; if you installed it with another XDG_CONFIG_HOME, set that and try again."
    # It can still run without its files.
    [ "$(systemctl --user is-active "$WAKE_UNIT.timer" 2>/dev/null)" = active ] ||
      nothing "the wake agent isn't installed."
  fi
  if [ "$up" = true ]; then
    # Both fail for a timer that isn't there, as after a partial install, so what counts is
    # whether it still runs. A pass that is going may finish: cutting it off could leave
    # "continue" typed without Enter.
    systemctl --user stop "$WAKE_UNIT.timer" >/dev/null 2>&1 || true
    systemctl --user disable "$WAKE_UNIT.timer" >/dev/null 2>&1 || true
    case "$(systemctl --user is-active "$WAKE_UNIT.timer" 2>/dev/null)" in
      inactive | failed | unknown) ;;
      *) die "systemd couldn't stop $WAKE_UNIT.timer, so its files were kept; run systemctl --user stop $WAKE_UNIT.timer, then try again." ;;
    esac
  fi
  while IFS= read -r d; do
    rm -f "$d/$WAKE_UNIT.timer" "$d/$WAKE_UNIT.service" "$d/timers.target.wants/$WAKE_UNIT.timer" ||
      die "can't remove $WAKE_UNIT's files in $d"
  done <<<"$dirs"
  if [ "$up" = true ]; then
    systemctl --user daemon-reload || die "systemd couldn't reload its units; see its message above."
  else
    say "couldn't reach systemd, so a timer that is already running stops at the next logout or reboot"
  fi
  if [ -n "$found" ]; then
    say "removed $found/$WAKE_UNIT.timer"
  else
    say "stopped $WAKE_UNIT.timer; its files were already gone"
  fi
}

# ---- install and uninstall -------------------------------------------------------------------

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
  path="$(agent_path "$hop" "$jqb" "$rexb")" || exit
  log="$(wake_log)"
  if [ "$(uname -s)" != Darwin ]; then
    if wake_systemd; then
      wake_install_systemd "$hop" "$path" "$log" "$dry"
      return 0
    fi
    say "no systemd user session here. Add this line with crontab -e:"
    printf '*/5 * * * * PATH=%s %s wake run >>%s 2>&1\n' "$path" "$hop" "$log"
    return 0
  fi
  if [ "$dry" = true ]; then
    wake_plist "$hop" "$path" "$log"
    return 0
  fi
  f="$(wake_plist "$hop" "$path" "$log" | agent_install "$WAKE_LABEL" "$log")" || exit
  say "installed $f: hopper wake run every 5 minutes (log: $log)"
}

cmd_wake_uninstall() {
  [ $# -eq 0 ] || usage_error "usage: hopper wake uninstall"
  if [ "$(uname -s)" != Darwin ]; then
    wake_uninstall_systemd
    return 0
  fi
  agent_uninstall "$WAKE_LABEL" wake
}
