#!/usr/bin/env bats
# hopper wake: resume panes stopped at a usage limit. A fake rex serves each block's screen
# from a file and logs what is sent; HOPPER_NOW sets the clock.

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  export TZ=America/New_York
  mkdir -p "$HOME/bin" "$HOME/screens"
  cat >"$HOME/bin/rex" <<'EOF'
#!/bin/bash
cmd="$1"
shift
block=""
while [ $# -gt 0 ]; do
  case "$1" in
    -b) block="$2"; shift 2 ;;
    --trim) shift ;;
    *) args="${args:-}${args:+ }$1"; shift ;;
  esac
done
f="$HOME/screens/$(printf '%s' "$block" | tr -c 'A-Za-z0-9._-' '_')"
case "$cmd" in
  capture) [ -f "$f" ] || exit 1; cat "$f" ;;
  send | send-key) printf '%s %s %s\n' "$cmd" "$block" "${args:-}" >>"$HOME/rex.log" ;;
esac
EOF
  chmod +x "$HOME/bin/rex"
  export PATH="$HOME/bin:$PATH"
  export REX_BLOCK="block:lane-1"
  cd "$HOME" || return 1 # not inside a repo, unless a test says so
  # 2026-12-11 14:00 in New York.
  T1400=1797015600
}

screen() { # BLOCK TEXT
  printf '%s\n' "$2" >"$HOME/screens/$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '_')"
}
wake_at() { HOPPER_NOW="$1" run --separate-stderr "$HOPPER" wake run; }
kinds() { jq -r .kind "$XDG_STATE_HOME/hopper/events.jsonl" 2>/dev/null | paste -sd, -; }

@test "register: needs rex and a block; records the role and repo" {
  run "$HOPPER" wake register
  assert_failure 2
  PATH="/usr/bin:/bin" REX_BLOCK="" run "$HOPPER" wake register --role lane
  assert_failure 3
  assert_output --partial "resume after limits needs rex"
  git init -q "$HOME/app"
  git -C "$HOME/app" remote add origin git@github.com:O/App.git
  cd "$HOME/app"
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

@test "run: a limit with 'resets 3pm' is noted once, and continue is sent once, 2 minutes after" {
  "$HOPPER" wake register --role conductor >/dev/null
  screen block:lane-1 "$(printf 'working...\n\nYou have hit your usage limit · resets 3pm (America/New_York)\n> ')"
  wake_at "$T1400"
  assert_success
  assert_output 'block:lane-1 (conductor): usage limit, resuming after 15:00'
  assert_equal "$(kinds)" paused
  wake_at $((T1400 + 1800))
  assert_output ''
  wake_at $((T1400 + 3600 + 60)) # 15:01: not yet
  assert_output ''
  [ ! -f "$HOME/rex.log" ] || false
  wake_at $((T1400 + 3600 + 120))
  assert_output 'block:lane-1 (conductor): sent continue'
  assert_equal "$(cat "$HOME/rex.log")" 'send block:lane-1 continue
send-key block:lane-1 enter'
  wake_at $((T1400 + 3600 + 420)) # still showing the old text: no second send, no new pause
  assert_equal "$(wc -l <"$HOME/rex.log" | tr -d ' ')" 2
  assert_equal "$(kinds)" paused,resumed
  # A new limit with another reset time is noted again.
  screen block:lane-1 'usage limit · resets 8pm'
  wake_at $((T1400 + 3600 + 600))
  assert_output 'block:lane-1 (conductor): usage limit, resuming after 20:00'
  assert_equal "$(kinds)" paused,resumed,paused
  # Working again: the pause is forgotten.
  screen block:lane-1 'building...'
  wake_at $((T1400 + 3600 + 720))
  run "$HOPPER" wake list --json
  assert_equal "$(jq -c '.[0].paused' <<<"$output")" null
}

@test "run: 3:30pm, 15:00 and a time already past today (tomorrow) are read" {
  "$HOPPER" wake register --role lane >/dev/null
  screen block:lane-1 'Claude usage limit reached. Your limit resets at 3:30pm.'
  wake_at "$T1400"
  assert_output --partial 'resuming after 15:30'
  "$HOPPER" wake register --role lane --block block:b >/dev/null
  screen block:b '5-hour limit reached ∙ resets 15:00'
  "$HOPPER" wake register --role lane --block block:c >/dev/null
  screen block:c 'usage limit · resets 9am'
  wake_at "$T1400"
  assert_line 'block:b (lane): usage limit, resuming after 15:00'
  assert_line 'block:c (lane): usage limit, resuming after 09:00'
  run "$HOPPER" wake list --json
  assert_equal "$(jq -r '.[] | select(.block == "block:c") | .paused.reset' <<<"$output")" $((T1400 + 19 * 3600))
}

@test "run: an unreadable reset time is tried 30 minutes after it was seen" {
  "$HOPPER" wake register --role desk >/dev/null
  screen block:lane-1 'Usage limit reached. Try again later.'
  wake_at "$T1400"
  assert_output 'block:lane-1 (desk): usage limit, resuming after 14:30'
  [[ "$(jq -r 'select(.kind == "paused") | .text' "$XDG_STATE_HOME/hopper/events.jsonl")" == *"reset time unreadable"* ]] || false
  wake_at $((T1400 + 1800 + 120))
  assert_output 'block:lane-1 (desk): sent continue'
}

@test "run: a pane that's gone is unregistered; a pane with no limit is left alone" {
  "$HOPPER" wake register --role lane >/dev/null
  "$HOPPER" wake register --role lane --block block:ok >/dev/null
  screen block:ok 'all good, editing files'
  wake_at "$T1400"
  assert_success
  assert_output 'block:lane-1 is gone; unregistered it'
  run "$HOPPER" wake list
  assert_output 'block:ok  lane'
  [ ! -f "$HOME/rex.log" ] || false
}

@test "run: the pattern can be set in the config" {
  write_config owner=o project=1 'wake_pattern=rate cap hit'
  "$HOPPER" wake register --role lane >/dev/null
  screen block:lane-1 'usage limit reached, resets 3pm'
  wake_at "$T1400"
  assert_output ''
  screen block:lane-1 'rate cap hit; resets 3pm'
  wake_at "$T1400"
  assert_output --partial 'resuming after 15:00'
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
