#!/usr/bin/env bats
# hopper wake: resume panes stopped at a usage limit. A fake rex serves each block's screen
# from a file and logs what is sent; HOPPER_NOW sets the clock. A limit counts only when two
# runs see the same screen, so most tests run twice (wake_twice).

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  export TZ=America/New_York
  mkdir -p "$HOME/bin" "$HOME/screens" "$HOME/elsewhere" "$HOME/fail" "$HOME/status"
  # Like the real one: a block in another session is found only with -s, an unknown one exits 3.
  cat >"$HOME/bin/rex" <<'EOF'
#!/bin/bash
cmd="$1"
shift
block=""
session=""
args=""
while [ $# -gt 0 ]; do
  case "$1" in
    -b) block="$2"; shift 2 ;;
    -s) session="$2"; shift 2 ;;
    --trim) shift ;;
    *) args="$args${args:+ }$1"; shift ;;
  esac
done
n="$(printf '%s' "$block" | tr -c 'A-Za-z0-9._-' '_')"
if [ -f "$HOME/fail/$n" ]; then
  echo "Error: connection refused" >&2
  exit 1
fi
if [ ! -f "$HOME/screens/$n" ] || { [ -f "$HOME/elsewhere/$n" ] && [ "$session" != "$block" ]; }; then
  echo "Error: block target \"$block\" not found" >&2
  exit 3
fi
case "$cmd" in
  capture) cat "$HOME/screens/$n" ;;
  block) [ ! -f "$HOME/status/$n" ] || printf '{"records":[{"id":"rex-pair","state":"working"},{"state":"%s"}]}\n' "$(cat "$HOME/status/$n")" ;;
  send-key) [ ! -f "$HOME/nokey" ] || exit 1; printf '%s -s %s %s %s\n' "$cmd" "$session" "$block" "$args" >>"$HOME/rex.log" ;;
  send) printf '%s -s %s %s %s\n' "$cmd" "$session" "$block" "$args" >>"$HOME/rex.log" ;;
esac
EOF
  chmod +x "$HOME/bin/rex"
  export PATH="$HOME/bin:$PATH"
  export REX_BLOCK="block:lane-1"
  cd "$HOME" || return 1 # not inside a repo, unless a test says so
  # 2026-12-11 14:00 in New York.
  T1400=1797015600
  NBSP="$(printf '\302\240')"
  RULE='────────────────────────'
  REAL="  ⎿  You've hit your 5-hour limit · resets 3pm (America/New_York)"
}

mangle() { printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '_'; }
raw_screen() { printf '%s\n' "$2" >"$HOME/screens/$(mangle "$1")"; } # BLOCK TEXT
# A Claude Code pane: TEXT, the input box (INPUT in it, empty by default), the footer.
screen() { # BLOCK TEXT [INPUT] [FOOTER]
  raw_screen "$1" "⏺ Earlier output.

$2

$RULE
❯$NBSP${3:-}
$RULE
  ${4:-~/git/app · 12% context}
  ⏵⏵ accept edits on (shift+tab to cycle)"
}
register() { # [BLOCK] [ROLE]: registers a pane that exists
  [ -f "$HOME/screens/$(mangle "${1:-block:lane-1}")" ] || screen "${1:-block:lane-1}" 'all good'
  "$HOPPER" wake register --role "${2:-lane}" --block "${1:-block:lane-1}" >/dev/null
}
wake_at() { HOPPER_NOW="$1" run --separate-stderr "$HOPPER" wake run; }
wake_twice() { # EPOCH: the second run, at EPOCH, sees the screen of 5 minutes before
  wake_at $(($1 - 300))
  wake_at "$1"
}
kinds() { jq -r .kind "$XDG_STATE_HOME/hopper/events.jsonl" 2>/dev/null | paste -sd, -; }
sends() { if [ -f "$HOME/rex.log" ]; then grep -c '^send ' "$HOME/rex.log"; else echo 0; fi; }
state() { jq -c "$1" "$XDG_STATE_HOME/hopper/wake/block_lane-1.json"; }
paused_at() { date -r "$(state .paused.reset)" '+%Y-%m-%d %H:%M' 2>/dev/null || date -d "@$(state .paused.reset)" '+%Y-%m-%d %H:%M'; }
# Nothing is noted or sent for the screen as it is, however long it stays.
assert_left_alone() { # WHAT
  local t
  for t in 0 300 7200 7500 90000; do wake_at $((T1400 + t)); done
  [ "$(state .paused)" = null ] && [ "$(kinds)" = "" ] && [ "$(sends)" = 0 ] || {
    echo "not left alone: $1"
    return 1
  }
}

@test "register: needs rex and a block; records the role and repo" {
  run "$HOPPER" wake register
  assert_failure 2
  PATH="/usr/bin:/bin" REX_BLOCK="" run "$HOPPER" wake register --role lane
  assert_failure 3
  assert_output --partial "resume after limits needs rex"
  git init -q "$HOME/app"
  git -C "$HOME/app" remote add origin git@github.com:O/App.git
  cd "$HOME/app"
  screen block:lane-1 'all good'
  run "$HOPPER" wake register --role lane
  assert_success
  assert_output --partial "registered block:lane-1 as a lane for o/app"
  run "$HOPPER" wake list --json
  assert_equal "$(jq -c '.[0] | [.block, .role, .repo, .paused]' <<<"$output")" '["block:lane-1","lane","o/app",null]'
  run "$HOPPER" wake unregister
  assert_success
  run "$HOPPER" wake unregister
  assert_failure 3
}

@test "register: refuses a block rex can't find or read, and writes nothing" {
  run "$HOPPER" wake register --role lane --block block:nope
  assert_failure 1
  assert_output "hopper: Rex can't find block:nope; run this in the session's own pane or pass its --block."
  touch "$HOME/fail/block_nope"
  run "$HOPPER" wake register --role lane --block block:nope
  assert_failure 1
  assert_output --partial "couldn't read block:nope with rex (Error: connection refused)"
  [ ! -e "$XDG_STATE_HOME/hopper/wake/block_nope.json" ] || false
  screen block:far 'in another session'
  touch "$HOME/elsewhere/block_far"
  run "$HOPPER" wake register --role lane --block block:far
  assert_success
}

@test "run: a limit is noted once, on the second run; continue is sent once, 2 minutes after the reset" {
  register block:lane-1 conductor
  screen block:lane-1 "$REAL"
  wake_at "$T1400"
  assert_success
  assert_output ''
  assert_equal "$(kinds)" ''
  wake_at $((T1400 + 300))
  assert_output 'block:lane-1 (conductor): usage limit, resuming after 15:00'
  assert_equal "$(kinds)" paused
  wake_at $((T1400 + 1800))
  assert_output ''
  wake_at $((T1400 + 3600 + 60)) # 15:01: not yet
  assert_output ''
  assert_equal "$(sends)" 0
  wake_at $((T1400 + 3600 + 120))
  assert_output 'block:lane-1 (conductor): sent continue'
  assert_equal "$(cat "$HOME/rex.log")" 'send -s block:lane-1 block:lane-1 continue
send-key -s block:lane-1 block:lane-1 enter'
  wake_at $((T1400 + 3600 + 420)) # still showing the old text: no second send, no new pause
  wake_at $((T1400 + 3600 + 720))
  assert_equal "$(sends)" 1
  assert_equal "$(kinds)" paused,continued
  # A new limit with another reset time is noted again.
  screen block:lane-1 "You've hit your weekly limit · resets 8pm"
  wake_twice $((T1400 + 3600 + 1320))
  assert_output 'block:lane-1 (conductor): usage limit, resuming after 20:00'
  assert_equal "$(kinds)" paused,continued,paused
  # Working again: the pause is forgotten.
  screen block:lane-1 'building...'
  wake_at $((T1400 + 3600 + 1620))
  run "$HOPPER" wake list --json
  assert_equal "$(jq -c '.[0].paused' <<<"$output")" null
}

@test "run: every banner form is read" {
  local text want
  while IFS='|' read -r want text; do
    rm -rf "$XDG_STATE_HOME"
    screen block:lane-1 "$text"
    register
    wake_at $((T1400 - 300))
    LC_ALL=C wake_at "$T1400"
    assert_output --partial "resuming after $want"
  done <<'EOF'
15:00|You have hit your usage limit · resets 3pm (America/New_York)
15:30|Claude usage limit reached. Your limit resets at 3:30pm.
15:00|5-hour limit reached ∙ resets 15:00
09:00|⏺ You've hit your session limit · resets 9am
20:00|  ⎿  You’ve hit your limit · resets 8pm (America/New_York)
14:40|You've hit your 5-hour limit · resets 1:40pm (America/Chicago)
15:00|You've hit your limit · resets 8pm (UTC)
2026-12-20 23:00|● You've hit your Fable limit · resets Dec 20 at 11pm (America/New_York)
EOF
}

@test "run: a time already past today is tomorrow's" {
  register
  screen block:lane-1 "You've hit your limit · resets 9am"
  wake_twice "$T1400"
  assert_equal "$(state .paused.reset)" $((T1400 + 19 * 3600))
}

@test "run: a hint and a finished-turn line may follow the banner" {
  register
  screen block:lane-1 "$REAL
     /upgrade to increase your usage limit.

✻ Worked for 3m 2s"
  wake_twice "$T1400"
  assert_output --partial 'resuming after 15:00'
}

@test "run: an unreadable reset time is tried 30 minutes after it was seen" {
  register block:lane-1 desk
  screen block:lane-1 'Usage limit reached. Try again later.'
  wake_twice $((T1400 + 300))
  assert_output 'block:lane-1 (desk): usage limit, resuming after 14:30'
  [[ "$(jq -r 'select(.kind == "paused") | .text' "$XDG_STATE_HOME/hopper/events.jsonl")" == *"reset time unreadable"* ]] || false
  wake_at $((T1400 + 1800 + 120))
  assert_output 'block:lane-1 (desk): sent continue'
}

@test "run: a banner first seen before its reset and confirmed after it resumes today" {
  register
  screen block:lane-1 "$REAL"
  wake_at $((T1400 + 3480)) # 14:58
  wake_at $((T1400 + 3780)) # 15:03
  assert_output --partial 'resuming after 15:00'
  wake_at $((T1400 + 4080))
  assert_output 'block:lane-1 (lane): sent continue'
}

@test "run: limit words that aren't a banner over an empty prompt are left alone" {
  local text
  register
  while IFS= read -r text; do
    screen block:lane-1 "$(printf '%b' "$text")"
    assert_left_alone "$text"
  done <<'EOF'
⏺ I registered this session with hopper wake, so it resumes by itself if it hits a usage limit.
limit: every reviewer is at its usage limit; round 2 runs on codex at 15:05
fallback: round 1 failed on codex (usage limit); round 2 runs on claude
⏺ The banner says "You've hit your 5-hour limit · resets 3pm (America/New_York)".
"You've hit your 5-hour limit · resets 3pm"
You've hit your 5-hour limit · resets 3pm, so I stopped there.
You've hit your 5-hour limit · resets 3pm\n⏺ Back to work.
You've hit your 5-hour limit · resets 3pm\n❯ continue
You've hit your 5-hour limit · resets 3pm\n✻ Cascading… (37s · thinking for 3s)
You've hit your 5-hour limit · resets 3pm\na\nb\nc\nd\ne
You've hit your 5-hour limit · resets 3pm\nContinuing automatically at 3pm
You're out of usage credits. Run /usage-credits to keep using Fable 5.2.
Context limit reached
EOF
}

@test "run: without a whole, empty input box nothing is sent" {
  register
  screen block:lane-1 "$REAL" 'my draft'
  assert_left_alone 'a draft'
  raw_screen block:lane-1 "$REAL
$RULE
❯$NBSP
  a second line of a draft
$RULE
  footer"
  assert_left_alone 'a multiline draft with an empty first line'
  raw_screen block:lane-1 "$REAL"
  assert_left_alone 'no prompt'
  raw_screen block:lane-1 "$REAL
❯$NBSP
$RULE"
  assert_left_alone 'no rule above'
  raw_screen block:lane-1 "$REAL
$RULE
❯$NBSP
  footer"
  assert_left_alone 'no rule below'
  raw_screen block:lane-1 "$REAL
$RULE
❯$NBSP
$RULE
❯ 1. Stop and wait for the limit to reset"
  assert_left_alone 'a menu under the box'
}

@test "run: a boxed prompt works too" {
  register
  raw_screen block:lane-1 "$REAL
╭──────────────╮
│ >            │
╰──────────────╯
  ? for shortcuts"
  wake_twice "$T1400"
  assert_output --partial 'resuming after 15:00'
}

# "continue" is typed for $REAL at 15:02.
send_continue() {
  register block:lane-1 conductor
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  wake_at $((T1400 + 3720))
  assert_equal "$(sends)" 1
  assert_equal "$(kinds)" paused,continued
}
last_event() { tail -n 1 "$XDG_STATE_HOME/hopper/events.jsonl" | jq -r '"\(.kind): \(.text)"'; }

@test "run: resumed is recorded once the session shows that it is working again, and once" {
  send_continue
  assert_equal "$(last_event)" 'continued: conductor block:lane-1: sent continue after its usage limit'
  # Rex says so.
  screen block:lane-1 'building...'
  echo working >"$HOME/status/block_lane-1"
  wake_at $((T1400 + 4020))
  assert_equal "$(last_event)" 'resumed: conductor block:lane-1 is working again after its usage limit'
  wake_at $((T1400 + 4320))
  assert_equal "$(kinds)" paused,continued,resumed
  # With no word from Rex the screen can say so, also with a draft in the box.
  rm -rf "$XDG_STATE_HOME" "$HOME/rex.log" "$HOME/status/block_lane-1"
  send_continue
  screen block:lane-1 'building...' 'a draft' 'esc to interrupt'
  wake_at $((T1400 + 4020))
  assert_equal "$(kinds)" paused,continued,resumed
}

@test "run: continue was sent, but nothing shows that the session works: no resumed" {
  local t
  send_continue
  for t in 4020 4320 4620; do wake_at $((T1400 + t)); done # still at the limit
  assert_equal "$(kinds)" paused,continued
  echo working >"$HOME/status/block_lane-1" # whatever Rex says
  wake_at $((T1400 + 4920))
  assert_equal "$(kinds)" paused,continued
  for t in idle waiting blocked; do
    rm -rf "$XDG_STATE_HOME" "$HOME/rex.log" "$HOME/status/block_lane-1"
    send_continue
    echo "$t" >"$HOME/status/block_lane-1"
    screen block:lane-1 'What do you want to do?'
    wake_at $((T1400 + 4020))
    assert_equal "$(kinds)" paused,continued
  done
  rm -rf "$XDG_STATE_HOME" "$HOME/rex.log" "$HOME/status/block_lane-1"
  send_continue
  screen block:lane-1 'Continuing automatically at 3pm'
  wake_at $((T1400 + 4020))
  assert_equal "$(kinds)" paused,continued
}

@test "run: no event for a state that couldn't be written" {
  [ "$(id -u)" -ne 0 ] || skip "root can write anywhere"
  local dir="$XDG_STATE_HOME/hopper/wake"
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  mv "$HOME/bin/rex" "$HOME/bin/rex-real"
  printf '%s\n' '#!/bin/bash' "[ \"\$1\" != send-key ] || chmod 500 '$dir'" 'exec rex-real "$@"' >"$HOME/bin/rex"
  chmod +x "$HOME/bin/rex"
  wake_at $((T1400 + 3720))
  chmod 700 "$dir"
  assert_equal "$(sends)" 1
  assert_output ''
  [[ "$stderr" == *"sent continue to block:lane-1, but couldn't write $dir/block_lane-1.json"*"it may be sent again"* ]] || false
  assert_equal "$(kinds)" paused
}

@test "run: a busy pane is left alone; a finished, failed or silent one isn't" {
  local s
  register
  screen block:lane-1 "$REAL" '' 'esc to interrupt'
  assert_left_alone 'a working footer'
  screen block:lane-1 "$REAL"
  for s in working blocked waiting; do
    echo "$s" >"$HOME/status/block_lane-1"
    assert_left_alone "$s"
  done
  for s in idle "done" error failed; do
    rm -rf "$XDG_STATE_HOME"
    register
    echo "$s" >"$HOME/status/block_lane-1"
    wake_twice "$T1400"
    assert_output --partial 'resuming after 15:00'
  done
}

@test "run: the screen must be the same on two runs a minute apart; the footer may change" {
  register
  screen block:lane-1 "$REAL"
  wake_at "$T1400"
  wake_at $((T1400 + 10))
  assert_equal "$(kinds)" ''
  screen block:lane-1 "more output
$REAL"
  wake_at $((T1400 + 300))
  assert_equal "$(kinds)" ''
  screen block:lane-1 "more output
$REAL" '' '14:10 · 13% context'
  wake_at $((T1400 + 600))
  assert_equal "$(kinds)" paused
  # Due, but the screen just changed: not sent until it has stood still.
  screen block:lane-1 "yet more
$REAL"
  wake_at $((T1400 + 3900))
  assert_equal "$(sends)" 0
  wake_at $((T1400 + 4200))
  assert_equal "$(sends)" 1
}

@test "run: limit words passed over are said once" {
  register
  screen block:lane-1 '⏺ It resumes by itself if it hits a usage limit.'
  wake_at "$T1400"
  assert_output 'block:lane-1 (lane): limit words on screen, but not a limit banner over an empty, idle prompt; left alone: ⏺ It resumes by itself if it hits a usage limit.'
  wake_at $((T1400 + 300))
  assert_output ''
  assert_equal "$stderr" ''
}

@test "run: a banner that changes before the send moves the resume" {
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  screen block:lane-1 "You've hit your 5-hour limit · resets 8pm"
  wake_twice $((T1400 + 3000))
  assert_output --partial 'resuming after 20:00'
  wake_at $((T1400 + 3600 + 600))
  wake_at $((T1400 + 6 * 3600 + 60)) # 20:01
  assert_equal "$(sends)" 0
  wake_at $((T1400 + 6 * 3600 + 120))
  assert_equal "$(sends)" 1
}

@test "run: an undated banner still there an hour after continue is a new limit" {
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  wake_at $((T1400 + 3720))
  assert_equal "$(sends)" 1
  wake_at $((T1400 + 4000))
  wake_at $((T1400 + 7400))
  assert_equal "$(kinds)" paused,continued,paused
  assert_equal "$(paused_at)" '2026-12-12 15:00'
}

@test "run: a dated banner gets one continue, however long it stays or if it comes back" {
  local t
  register
  screen block:lane-1 "You've hit your Fable limit · resets Dec 11 at 3pm (America/New_York)"
  wake_twice "$T1400"
  assert_equal "$(paused_at)" '2026-12-11 15:00'
  for t in 3720 4020 7500 7800 11400 90000 90300; do wake_at $((T1400 + t)); done
  assert_equal "$(sends)" 1
  cp "$HOME/screens/block_lane-1" "$HOME/banner"
  screen block:lane-1 'working'
  wake_at $((T1400 + 90600))
  assert_equal "$(state .paused)" null
  cp "$HOME/banner" "$HOME/screens/block_lane-1"
  for t in 90900 91200 91500 95400; do wake_at $((T1400 + t)); done
  assert_equal "$(sends)" 1
  assert_equal "$(kinds)" paused,continued
}

@test "run: a date is read in the year nearest the sighting" {
  register
  screen block:lane-1 "You've hit your weekly limit · resets Jan 2 at 11pm"
  wake_twice "$T1400"
  assert_output --partial 'resuming after 2027-01-02 23:00'
  screen block:lane-1 "You've hit your weekly limit · resets Nov 20, 11pm"
  wake_twice $((T1400 + 600))
  assert_equal "$(paused_at)" '2026-11-20 23:00'
  screen block:lane-1 "You've hit your weekly limit · resets Dec 30 at 9am"
  wake_twice $((T1400 + 25 * 86400)) # 5 January
  assert_equal "$(paused_at)" '2026-12-30 09:00'
}

@test "run: two dated banners taking turns get one continue each" {
  local a="You've hit your Fable limit · resets Dec 10 at 3pm" b="You've hit your weekly limit · resets Dec 11 at 9am" text t=0
  register
  for text in "$a" "$b" "$a" "$b"; do
    screen block:lane-1 "$text"
    wake_twice $((T1400 + t))
    wake_at $((T1400 + t + 300))
    t=$((t + 900))
  done
  assert_equal "$(sends)" 2
}

@test "run: the dated banners sent for are all remembered" {
  local f="$XDG_STATE_HOME/hopper/wake/block_lane-1.json" old="You've hit your Fable limit · resets Dec 10 at 3pm"
  register
  jq --arg l "$old" '.sent_dated = [$l] + [range(200) | "banner \(.)"]' "$f" >"$HOME/st" && mv "$HOME/st" "$f"
  screen block:lane-1 "You've hit your weekly limit · resets Dec 11 at 9am"
  wake_twice "$T1400"
  wake_at $((T1400 + 300))
  assert_equal "$(sends)" 1
  screen block:lane-1 "$old"
  wake_twice $((T1400 + 900))
  wake_at $((T1400 + 1200))
  assert_equal "$(sends)" 1
}

@test "run: after a continue, an unknown limit is said and the banner just handled isn't" {
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  wake_at $((T1400 + 3720))
  screen block:lane-1 "$REAL
❯ continue
⏺ On it."
  wake_at $((T1400 + 4020))
  assert_output ''
  screen block:lane-1 "$REAL"
  wake_twice $((T1400 + 4800))
  wake_at $((T1400 + 4800 + 86400))
  assert_equal "$(sends)" 2
  screen block:lane-1 "You've hit your Fable limit · resets in 4 hours"
  wake_at $((T1400 + 4800 + 86700))
  assert_output --partial "left alone: You've hit your Fable limit · resets in 4 hours"
}

# A pause as hopper wrote it before it kept the banner's text.
old_pause() { # RESET GUESSED SENT
  jq -n --argjson r "$1" --argjson g "$2" --argjson s "$3" --argjson t "$T1400" '
    {block: "block:lane-1", role: "lane", repo: null, dir: "/x", registered: "2026-12-11T18:00:00Z",
     paused: ({reset: $r, reset_local: "15:00", guessed: $g, seen: $t, sent: $s}
       + if $s then {sent_at: ($r + 120)} else {} end)}' >"$XDG_STATE_HOME/hopper/wake/block_lane-1.json"
}

@test "run: a pause from an older hopper is kept only when the banner resets at the same time" {
  mkdir -p "$XDG_STATE_HOME/hopper/wake"
  screen block:lane-1 "You've hit your 5-hour limit · resets 8pm"
  old_pause $((T1400 + 3600)) false false
  wake_at $((T1400 + 3600)) # 15:00
  wake_at $((T1400 + 3900))
  assert_output --partial 'resuming after 20:00'
  wake_at $((T1400 + 6 * 3600 + 60))
  assert_equal "$(sends)" 0
  old_pause $((T1400 + 1800)) true false # guessed
  wake_twice $((T1400 + 3600))
  assert_output --partial 'resuming after 20:00'
  assert_equal "$(sends)" 0
  screen block:lane-1 "$REAL"
  old_pause $((T1400 + 3600)) false true # sent
  wake_twice $((T1400 + 4200))
  assert_output ''
  assert_equal "$(sends)" 0
  old_pause $((T1400 + 3600)) false false
  wake_twice $((T1400 + 4200))
  assert_output 'block:lane-1 (lane): sent continue'
}

@test "run: a pane in another Rex session is read and resumed, not unregistered" {
  screen block:lane-1 "$REAL"
  touch "$HOME/elsewhere/block_lane-1"
  register
  wake_twice "$T1400"
  assert_output --partial 'resuming after 15:00'
  wake_at $((T1400 + 3720))
  assert_output 'block:lane-1 (lane): sent continue'
}

@test "run: a pane that's gone is unregistered; a pane with no limit is left alone" {
  register
  register block:ok
  screen block:ok 'all good, editing files'
  rm "$HOME/screens/block_lane-1"
  wake_at "$T1400"
  assert_success
  assert_output 'block:lane-1 is gone; unregistered it'
  run "$HOPPER" wake list
  assert_output 'block:ok  lane'
  [ ! -f "$HOME/rex.log" ] || false
}

@test "run: another rex failure keeps the pane registered and says so" {
  register
  touch "$HOME/fail/block_lane-1"
  wake_at "$T1400"
  assert_success
  assert_output ''
  assert_equal "$stderr" "hopper: couldn't read block:lane-1 with rex (Error: connection refused); it stays registered, trying again next run."
  run "$HOPPER" wake list
  assert_output 'block:lane-1  lane'
}

@test "run: a continue typed but not entered is reported" {
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  touch "$HOME/nokey"
  wake_at $((T1400 + 3720))
  assert_equal "$stderr" "hopper: typed continue in block:lane-1 but couldn't press Enter; press it there."
  assert_equal "$(kinds)" paused
}

@test "run: the pattern can be set in the config" {
  write_config owner=o project=1 'wake_pattern=rate cap hit'
  register
  screen block:lane-1 'usage limit reached, resets 3pm'
  wake_twice "$T1400"
  assert_equal "$(kinds)" ''
  screen block:lane-1 'the rate cap hit us; resets 3pm'
  wake_twice "$T1400"
  assert_equal "$(kinds)" ''
  screen block:lane-1 'rate cap hit; resets 3pm'
  wake_twice "$T1400"
  assert_output --partial 'resuming after 15:00'
  screen block:lane-1 'Rate cap hit.'
  wake_twice $((T1400 + 900))
  assert_output --partial 'resuming after 14:40'
}

@test "log: the last lines of the agent's log" {
  run "$HOPPER" wake log
  assert_failure 3
  mkdir -p "$XDG_STATE_HOME/hopper"
  seq 1 30 >"$XDG_STATE_HOME/hopper/wake.log"
  run "$HOPPER" wake log
  assert_success
  assert_output "$(seq 11 30)"
  run "$HOPPER" wake log -n 2
  assert_output "$(seq 29 30)"
  local bad
  for bad in 0 x -1 ''; do
    run "$HOPPER" wake log -n "$bad"
    assert_failure 2
  done
  run "$HOPPER" wake log -n
  assert_failure 2
  run "$HOPPER" wake log 5
  assert_failure 2
}

@test "install --dry-run: a plist running wake run every 5 minutes, with jq's and rex's folders on PATH" {
  [ "$(uname -s)" = Darwin ] || skip "launchd is macOS only"
  run "$HOPPER" wake install --dry-run
  assert_success
  assert_output --partial '<string>com.github.holtonma.hopper.wake</string>'
  assert_output --partial "<string>$(cd -P "$REPO_ROOT" && pwd -P)/bin/hopper</string><string>wake</string><string>run</string>"
  assert_output --partial '<key>StartInterval</key><integer>300</integer>'
  local path
  path="$(sed -n 's|.*<key>PATH</key><string>\(.*\)</string>.*|\1|p' <<<"$output")"
  [[ ":$path:" == *":$HOME/bin:"* ]] || false
  [[ ":$path:" == *":$(dirname "$(command -v jq)"):"* ]] || false
  [[ ":$path:" == *":/usr/bin:"* ]] && [[ ":$path:" == *":/bin:"* ]] || false
  PATH="$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" wake install --dry-run
  assert_failure 1
  assert_output --partial "rex isn't on PATH"
  run "$HOPPER" wake uninstall
  assert_failure 3
}

# ---- Linux: the systemd user timer. Everything below is faked, so it runs on macOS too and
# never reaches a real systemd or crontab.

# $HOME/manager: the folders systemd reads units from. $HOME/active: the timer runs.
# $HOME/no-systemd: no user session. $HOME/fail-<subcommand>: that call fails.
use_fake_systemd() {
  printf '%s\n' '#!/bin/sh' 'echo Linux' >"$HOME/bin/uname"
  cat >"$HOME/bin/systemctl" <<'EOF'
#!/bin/bash
[ "$1" = --user ] || exit 64
shift
printf '%s\n' "$*" >>"$HOME/systemctl.log"
[ ! -e "$HOME/no-systemd" ] || exit 1
if [ -e "$HOME/fail-$1" ]; then
  echo "Failed to $1 unit" >&2
  exit 1
fi
has_unit() {
  for d in $(cat "$HOME/manager"); do [ ! -f "$d/$1" ] || return 0; done
  echo "Unit $1 not found" >&2
  return 1
}
case "$1" in
  show)
    [ "$3" != UnitPath ] || exec cat "$HOME/manager"
    for d in $(cat "$HOME/manager"); do
      if [ -f "$d/$5" ]; then echo "$d/$5" && exit; fi
    done
    echo
    ;;
  enable | disable) has_unit "$2" ;;
  restart) has_unit "$2" && : >"$HOME/active" ;;
  stop) [ -e "$HOME/active" ] && rm "$HOME/active" ;;
  is-active) if [ -e "$HOME/active" ]; then echo active; else echo inactive; exit 4; fi ;;
esac
EOF
  # shellcheck disable=SC2016 # for the scripts to expand
  printf '%s\n' '#!/bin/sh' '[ -s "$HOME/linger" ] && cat "$HOME/linger"' >"$HOME/bin/loginctl"
  # shellcheck disable=SC2016
  printf '%s\n' '#!/bin/sh' '[ -s "$HOME/crontab" ] && cat "$HOME/crontab"' >"$HOME/bin/crontab"
  chmod +x "$HOME"/bin/*
  echo yes >"$HOME/linger"
  UNITS="$HOME/.config/systemd/user"
  echo "/run/systemd/user $UNITS /usr/lib/systemd/user" >"$HOME/manager"
}

@test "install on Linux: writes, enables and starts a timer that runs wake run every 5 minutes" {
  use_fake_systemd
  run "$HOPPER" wake install
  assert_success
  assert_output "installed $UNITS/hopper-wake.timer: hopper wake run every 5 minutes (log: $XDG_STATE_HOME/hopper/wake.log)"
  assert_equal "$(cat "$HOME/systemctl.log")" "show-environment
show -p UnitPath --value
show -p FragmentPath --value hopper-wake.timer
show -p FragmentPath --value hopper-wake.service
daemon-reload
enable hopper-wake.timer
restart hopper-wake.timer"
  [ -d "$XDG_STATE_HOME/hopper" ] || false # systemd doesn't make the log's folder
  run cat "$UNITS/hopper-wake.timer"
  assert_line 'OnActiveSec=0'
  assert_line 'OnCalendar=*:0/5'
  assert_line 'WantedBy=timers.target'
  run cat "$UNITS/hopper-wake.service"
  assert_line 'Type=oneshot'
  assert_line 'TimeoutStartSec=4min'
  assert_line "ExecStart=\"$REPO_ROOT/bin/hopper\" wake run"
  assert_line "StandardOutput=append:$XDG_STATE_HOME/hopper/wake.log"
  assert_line "StandardError=append:$XDG_STATE_HOME/hopper/wake.log"
  assert_line "Environment=\"XDG_STATE_HOME=$XDG_STATE_HOME\""
  assert_line 'Environment="TZ=America/New_York"'
  local path
  path="$(sed -n 's/^Environment="PATH=\(.*\)"$/\1/p' <<<"$output")"
  [[ ":$path:" == *":$HOME/bin:"* ]] || false
  [[ ":$path:" == *":$(dirname "$(command -v jq)"):"* ]] || false
  [[ ":$path:" == *":/usr/bin:"* ]] && [[ ":$path:" == *":/bin:"* ]] || false
}

@test "install on Linux: says when lingering is off, or can't be told" {
  use_fake_systemd
  echo no >"$HOME/linger"
  run "$HOPPER" wake install
  assert_success
  assert_line "Lingering is off, so the timer stops when you log out. To keep it running: loginctl enable-linger"
  rm "$HOME/linger"
  run "$HOPPER" wake install
  assert_success
  assert_line --partial "Couldn't tell whether lingering is on"
}

@test "install on Linux: says when the crontab still runs wake run" {
  use_fake_systemd
  echo '# */5 * * * * /x/bin/hopper wake run' >"$HOME/crontab"
  run "$HOPPER" wake install
  assert_success
  refute_output --partial crontab
  echo '*/5 * * * * PATH=/x /x/bin/hopper wake run >>/x/wake.log 2>&1' >>"$HOME/crontab"
  run "$HOPPER" wake install
  assert_success
  assert_line "Your crontab runs hopper wake run too; remove that line with crontab -e"
}

@test "install --dry-run on Linux: prints both units and changes nothing" {
  use_fake_systemd
  run "$HOPPER" wake install --dry-run
  assert_success
  assert_line "# $UNITS/hopper-wake.service"
  assert_line "# $UNITS/hopper-wake.timer"
  assert_line 'OnCalendar=*:0/5'
  [ ! -e "$UNITS" ] && [ ! -e "$XDG_STATE_HOME" ] || false
  assert_equal "$(cat "$HOME/systemctl.log")" "show-environment
show -p UnitPath --value
show -p FragmentPath --value hopper-wake.timer
show -p FragmentPath --value hopper-wake.service"
}

@test "install on Linux without a systemd user session: a cron line, and nothing written" {
  use_fake_systemd
  touch "$HOME/no-systemd"
  local opt
  for opt in '' --dry-run; do
    run "$HOPPER" wake install ${opt:+"$opt"}
    assert_success
    assert_line "no systemd user session here. Add this line with crontab -e:"
    assert_line --regexp "^\*/5 \* \* \* \* PATH=[^ ]* $REPO_ROOT/bin/hopper wake run >>$XDG_STATE_HOME/hopper/wake.log 2>&1\$"
    [ ! -e "$UNITS" ] || false
  done
}

@test "install on Linux: special characters in a path are escaped in the units" {
  use_fake_systemd
  local odd="$HOME/a b%c\"d\\e"
  mkdir -p "$odd"
  mv "$HOME/bin/rex" "$odd/rex"
  PATH="$odd:$PATH" XDG_STATE_HOME="$HOME/s %h" run "$HOPPER" wake install --dry-run
  assert_success
  assert_output --partial "$HOME/a b%%c\\\"d\\\\e:"
  assert_line "Environment=\"XDG_STATE_HOME=$HOME/s %%h\""
  assert_line "StandardOutput=append:$HOME/s %%h/hopper/wake.log"
}

@test "install on Linux: the units go where systemd looks, whatever XDG_CONFIG_HOME the shell has" {
  use_fake_systemd
  XDG_CONFIG_HOME="$HOME/cfg" run "$HOPPER" wake install
  assert_success
  [ -f "$UNITS/hopper-wake.timer" ] && [ ! -e "$HOME/cfg" ] || false
  run grep XDG_CONFIG_HOME "$UNITS/hopper-wake.service"
  assert_output "Environment=\"XDG_CONFIG_HOME=$HOME/cfg\""
  # systemd has it too: there.
  echo "$HOME/cfg/systemd/user $UNITS" >"$HOME/manager"
  XDG_CONFIG_HOME="$HOME/cfg" run "$HOPPER" wake install
  assert_success
  [ -f "$HOME/cfg/systemd/user/hopper-wake.timer" ] || false
  # uninstall clears both.
  XDG_CONFIG_HOME="$HOME/cfg" run "$HOPPER" wake uninstall
  assert_success
  [ ! -e "$HOME/cfg/systemd/user/hopper-wake.timer" ] && [ ! -e "$UNITS/hopper-wake.timer" ] || false
}

@test "uninstall and a new install on Linux find the units of a shell with another XDG_CONFIG_HOME" {
  use_fake_systemd
  local cfg="$HOME/cfg/systemd/user"
  echo "/run/systemd/user $cfg /usr/lib/systemd/user" >"$HOME/manager" # as with it set for the session
  XDG_CONFIG_HOME="$HOME/cfg" run "$HOPPER" wake install
  assert_success
  [ -f "$cfg/hopper-wake.timer" ] && [ -e "$HOME/active" ] || false
  unset XDG_CONFIG_HOME
  run "$HOPPER" wake install
  assert_success
  assert_line --partial "installed $cfg/hopper-wake.timer"
  [ ! -e "$UNITS" ] || false
  # With no systemd to ask, it doesn't claim that nothing is installed.
  touch "$HOME/no-systemd"
  run "$HOPPER" wake uninstall
  assert_failure 3
  assert_output --partial "if you installed it with another XDG_CONFIG_HOME, set that"
  rm "$HOME/no-systemd"
  run "$HOPPER" wake uninstall
  assert_success
  assert_output "removed $cfg/hopper-wake.timer"
  [ ! -e "$HOME/active" ] || false
  assert_equal "$(find "$cfg" -name 'hopper-wake*')" ""
}

@test "uninstall on Linux: stops a timer that runs with none of its files left" {
  use_fake_systemd
  "$HOPPER" wake install >/dev/null
  rm "$UNITS"/hopper-wake.*
  run "$HOPPER" wake uninstall
  assert_success
  assert_output "stopped hopper-wake.timer; its files were already gone"
  [ ! -e "$HOME/active" ] || false
}

@test "install: relative folders in PATH are absolute in what it writes" {
  use_fake_systemd
  mkdir "$HOME/jqbin"
  ln -s "$(command -v jq)" "$HOME/jqbin/jq"
  local how want
  want="PATH=$REPO_ROOT/bin:$HOME/jqbin:$HOME/bin:/usr/bin:/bin"
  for how in systemd cron launchd; do
    case "$how" in
      cron) touch "$HOME/no-systemd" ;;
      launchd) printf '%s\n' '#!/bin/sh' 'echo Darwin' >"$HOME/bin/uname" ;;
    esac
    PATH="jqbin:./bin:$PATH" CDPATH="$HOME" run "$HOPPER" wake install --dry-run
    assert_success
    case "$how" in
      systemd) assert_line "Environment=\"$want\"" ;;
      cron) assert_line --partial " $want " ;;
      launchd) assert_line --partial "<string>${want#PATH=}</string>" ;;
    esac
  done
}

@test "install and uninstall on Linux work with no XDG variables and no TZ" {
  use_fake_systemd
  unset XDG_CONFIG_HOME XDG_STATE_HOME TZ
  run "$HOPPER" wake install
  assert_success
  assert_output --partial "(log: $HOME/.local/state/hopper/wake.log)"
  run grep -c '^Environment=' "$UNITS/hopper-wake.service"
  assert_output 1
  run "$HOPPER" wake uninstall
  assert_success
}

@test "install on Linux: a step that systemd refuses is named" {
  use_fake_systemd
  local step
  for step in daemon-reload:reload enable:enable restart:start; do
    touch "$HOME/fail-${step%%:*}"
    run "$HOPPER" wake install
    assert_failure 1
    assert_output --partial "systemd couldn't ${step##*:} "
    assert_output --partial "Failed to ${step%%:*} unit"
    rm "$HOME/fail-${step%%:*}"
  done
}

@test "uninstall on Linux: stops the timer and removes its files" {
  use_fake_systemd
  run "$HOPPER" wake uninstall
  assert_failure 3
  "$HOPPER" wake install >/dev/null
  mkdir -p "$UNITS/timers.target.wants"
  ln -s "$UNITS/hopper-wake.timer" "$UNITS/timers.target.wants/hopper-wake.timer"
  : >"$HOME/systemctl.log"
  run "$HOPPER" wake uninstall
  assert_success
  assert_output "removed $UNITS/hopper-wake.timer"
  assert_equal "$(cat "$HOME/systemctl.log")" "show-environment
show -p FragmentPath --value hopper-wake.timer
show -p FragmentPath --value hopper-wake.service
stop hopper-wake.timer
disable hopper-wake.timer
is-active hopper-wake.timer
daemon-reload"
  assert_equal "$(find "$UNITS" -name 'hopper-wake*')" ""
  run "$HOPPER" wake uninstall
  assert_failure 3
}

@test "uninstall on Linux: a timer that won't stop keeps its files" {
  use_fake_systemd
  "$HOPPER" wake install >/dev/null
  touch "$HOME/fail-stop"
  run "$HOPPER" wake uninstall
  assert_failure 1
  assert_output --partial "systemd couldn't stop hopper-wake.timer"
  [ -f "$UNITS/hopper-wake.timer" ] && [ -f "$UNITS/hopper-wake.service" ] || false
  # No answer isn't "stopped".
  rm "$HOME/fail-stop"
  touch "$HOME/fail-is-active"
  run "$HOPPER" wake uninstall
  assert_failure 1
  [ -f "$UNITS/hopper-wake.timer" ] || false
}

@test "uninstall on Linux: clears a partial install, also when the timer still runs without its file" {
  use_fake_systemd
  mkdir -p "$UNITS"
  touch "$UNITS/hopper-wake.service"
  run "$HOPPER" wake uninstall
  assert_success
  [ ! -e "$UNITS/hopper-wake.service" ] || false
  "$HOPPER" wake install >/dev/null
  rm "$UNITS/hopper-wake.timer"
  run "$HOPPER" wake uninstall
  assert_success
  [ ! -e "$HOME/active" ] && [ ! -e "$UNITS/hopper-wake.service" ] || false
}

@test "uninstall on Linux without a systemd user session: removes the files and says what it couldn't do" {
  use_fake_systemd
  "$HOPPER" wake install >/dev/null
  touch "$HOME/no-systemd"
  run "$HOPPER" wake uninstall
  assert_success
  assert_line --partial "couldn't reach systemd"
  assert_equal "$(find "$UNITS" -name 'hopper-wake*')" ""
}

# ---- one pass at a time

@test "run: two passes at once send one continue" {
  register
  screen block:lane-1 "$REAL"
  wake_twice "$T1400"
  assert_equal "$(state .paused.sent)" false
  wake_at $((T1400 + 3600))
  assert_equal "$(sends)" 0
  # A send that takes a while: without a lock the second pass reads the state before it is noted.
  mv "$HOME/bin/rex" "$HOME/bin/rex-fast"
  # shellcheck disable=SC2016 # for the script to expand
  printf '%s\n' '#!/bin/bash' '[ "$1" != send ] || sleep 1' 'exec rex-fast "$@"' >"$HOME/bin/rex"
  chmod +x "$HOME/bin/rex"
  HOPPER_NOW=$((T1400 + 3900)) "$HOPPER" wake run >/dev/null 2>&1 &
  local first=$!
  wake_at $((T1400 + 3900))
  assert_success
  wait "$first"
  assert_equal "$(sends)" 1
  [ ! -e "$XDG_STATE_HOME/hopper/wake/.run" ] || false
}

@test "run: while another pass is going nothing is done; a dead one's lock is cleared" {
  register
  screen block:lane-1 "$REAL"
  wake_at "$T1400"
  local lock="$XDG_STATE_HOME/hopper/wake/.run" before
  before="$(state .)"
  mkdir "$lock"
  touch "$lock/pid.$$" # this test is alive
  wake_at $((T1400 + 300))
  assert_success
  assert_equal "$output" ""
  # shellcheck disable=SC2154 # set by run --separate-stderr
  assert_equal "$stderr" "hopper: another hopper wake run is still going; this one did nothing."
  assert_equal "$(state .)" "$before"
  [ -e "$lock/pid.$$" ] || false
  rm "$lock/pid.$$"
  bash -c 'touch "$1/pid.$$"' _ "$lock" # that one isn't
  wake_at $((T1400 + 300))
  assert_success
  assert_equal "$(kinds)" paused
  [ ! -e "$lock" ] || false
}

@test "wake and events need no gh" {
  PATH="$HOME/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" wake list
  assert_success
  PATH="$HOME/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" events --end
  assert_success
}

@test "run: a wake folder it can't write in is an error, not another pass" {
  [ "$(id -u)" -ne 0 ] || skip "root can write anywhere"
  register
  screen block:lane-1 "$REAL"
  local dir="$XDG_STATE_HOME/hopper/wake"
  chmod 500 "$dir"
  wake_at "$T1400"
  chmod 700 "$dir"
  assert_failure 1
  assert_equal "$stderr" "hopper: can't write in $dir; check its permissions."
}
