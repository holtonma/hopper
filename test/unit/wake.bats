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
  assert_equal "$(kinds)" paused,resumed
  # A new limit with another reset time is noted again.
  screen block:lane-1 "You've hit your weekly limit · resets 8pm"
  wake_twice $((T1400 + 3600 + 1320))
  assert_output 'block:lane-1 (conductor): usage limit, resuming after 20:00'
  assert_equal "$(kinds)" paused,resumed,paused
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
  assert_equal "$(kinds)" paused,resumed,paused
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
  assert_equal "$(kinds)" paused,resumed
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

@test "wake and events need no gh" {
  PATH="$HOME/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" wake list
  assert_success
  PATH="$HOME/bin:$(dirname "$(command -v jq)"):/usr/bin:/bin" run "$HOPPER" events --end
  assert_success
}
