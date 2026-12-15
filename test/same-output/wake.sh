# shellcheck shell=bash
# hopper wake, for scripts/same-output. Rex, systemd, launchd and cron are always fakes here: a case must
# never reach the real ones.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="wake run"

NBSP="$(printf '\302\240')"
RULE='────────────────────────'
REAL="  ⎿  You've hit your 5-hour limit · resets 3pm (America/New_York)"
T1400=1797015600 # 2026-12-11 14:00 in New York

fake() { # NAME: a program, from stdin
  cat >"$HOME/bin/$1"
  chmod +x "$HOME/bin/$1"
}

fakes() { # [SYSTEM]
  mkdir -p bin screens status fail
  export PATH="$HOME/bin:$PATH" TZ=America/New_York
  fake rex <<'SH'
#!/bin/bash
cmd="$1"
# Not the question for the program status: after a send the new version asks it once more (#98).
[ "$cmd" = block ] || printf '%s\n' "$*" >>"$HOME/rex.log"
n="$(printf '%s' "$*" | sed -E 's/.* -b ([^ ]*).*/\1/' | tr -c 'A-Za-z0-9._\n-' '_')"
[ ! -f "$HOME/fail/$n" ] || { cat "$HOME/fail/$n" >&2; exit 1; }
[ ! -f "$HOME/fail/$cmd" ] || exit 1
case "$cmd" in
  capture) cat "$HOME/screens/$n" 2>/dev/null || { echo "Error: block target \"${5:-}\" not found" >&2; exit 3; } ;;
  block) cat "$HOME/status/$n" 2>/dev/null ;;
esac
SH
  printf '#!/bin/sh\necho %s\n' "${1:-Linux}" | fake uname
  fake systemctl <<'SH'
#!/bin/bash
[ "$1" = --user ] && shift || exit 64
printf '%s\n' "$*" >>"$HOME/systemctl.log"
[ ! -e "$HOME/no-systemd" ] || exit 1
if [ -e "$HOME/fail/$1" ]; then echo "Failed to $1" >&2; exit 1; fi
case "$1" in
  show) if [ "$3" = UnitPath ]; then cat "$HOME/manager"; else
    for d in $(cat "$HOME/manager"); do [ ! -f "$d/$5" ] || { echo "$d/$5"; exit; }; done; echo; fi ;;
  daemon-reload) echo "reloaded" ;;
  restart) : >"$HOME/active" ;;
  stop) rm -f "$HOME/active" ;;
  is-active) if [ -e "$HOME/active" ]; then echo active; else echo inactive; exit 4; fi ;;
esac
SH
  fake launchctl <<'SH'
#!/bin/sh
echo "$*" | sed 's|gui/[0-9]*|gui/ID|' >>"$HOME/launchctl.log"
[ ! -e "$HOME/fail/$1" ] || { echo "Load failed" >&2; exit 1; }
SH
  # shellcheck disable=SC2016 # for the scripts to expand
  printf '#!/bin/sh\ncat "$HOME/linger" 2>/dev/null\n' | fake loginctl
  # shellcheck disable=SC2016
  printf '#!/bin/sh\ncat "$HOME/crontab" 2>/dev/null\n' | fake crontab
  echo "/run/systemd/user $HOME/.config/systemd/user" >manager
  echo yes >linger
}

screen() { # TEXT [INPUT] [FOOTER]
  printf '⏺ Earlier output.\n\n%s\n\n%s\n❯%s%s\n%s\n  %s\n  ⏵⏵ accept edits on\n' \
    "$1" "$RULE" "$NBSP" "${2:-}" "$RULE" "${3:-~/git/app · 12% context}" >screens/block_a
}
raw() { printf '%b' "$1" >screens/block_a; }
register() {
  [ -e screens/block_a ] || screen 'all good'
  hopper_run wake register --role "${1:-lane}" --block block:a
}
# What the pane's state is after each step is compared too, as output of a command.
wake() { # SECONDS AFTER 14:00...
  local t
  for t in "$@"; do
    HOPPER_NOW=$((T1400 + t)) hopper_run wake run
    cp "$XDG_STATE_HOME/hopper/wake/block_a.json" "state.$((++STEP))" 2>/dev/null || true
    sent
  done
}
STEP=0
# The old version said "resumed" as soon as continue was typed; the new one says that it was sent (#98, #103).
# Only that very sentence is put in the new words, so any other difference in the log still shows.
sent() {
  local log="$XDG_STATE_HOME/hopper/events.jsonl"
  [ ! -f "$log" ] || {
    sed -E 's/"kind":"resumed"(.*"text":"[^"]*) resumed after its usage limit"/"kind":"continued"\1: sent continue after its usage limit"/' \
      "$log" >log.new && mv log.new "$log"
  }
}

case_usage() {
  fakes
  hopper_run wake
  hopper_run wake ''
  hopper_run wake --help
  hopper_run wake run --help
  hopper_run wake nope
  hopper_run wake help x
  hopper_run wake run x
  hopper_run wake register
  hopper_run wake register --role
  hopper_run wake register --role boss
  hopper_run wake register --role lane
  hopper_run wake register --role lane --block
  hopper_run wake register --role lane --block ''
  hopper_run wake register --nope
  hopper_run wake unregister
  hopper_run wake unregister --block
  hopper_run wake unregister --block none
  hopper_run wake unregister x
  hopper_run wake list x
  hopper_run wake list ''
  hopper_run wake list --json x
  hopper_run wake list
  hopper_run wake install x
  hopper_run wake uninstall x
  hopper_run wake uninstall
  hopper_run wake run
}

case_register() {
  fakes
  export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
  register
  register desk
  hopper_run wake register --role desk --block block:none
  echo 'Error: connection refused' >fail/block_bad
  hopper_run wake register --role desk --block block:bad
  printf 'two\nlines\tand a tab, %0300d\n' 0 >fail/block_bad
  hopper_run wake register --role desk --block block:bad
  : >fail/block_bad
  hopper_run wake register --role desk --block block:bad
  screen ok
  cp screens/block_a 'screens/odd__.._x_____z'
  hopper_run wake register --role lane --block 'odd:/../x"\<&z'
  git init -q app
  git -C app remote add origin https://github.com/O/App.git
  ln -s app link
  cd link || return
  REX_BLOCK=block:a hopper_run wake register --role conductor
  cd ..
  rm -rf app link
  hopper_run wake list
  hopper_run wake list --json
  REX_BLOCK=block:a hopper_run wake unregister
  REX_BLOCK=block:a hopper_run wake unregister
  hopper_run wake list --json
}

case_register_unwritable() {
  fakes
  screen ok
  mkdir -p state/hopper
  chmod 500 state/hopper
  hopper_run wake list
  chmod 700 state/hopper
  mkdir -p state/hopper/wake/block_a.json
  hopper_run wake run
  hopper_run wake unregister --block block:a
}

case_list_odd_files() {
  fakes
  mkdir -p state/hopper/wake
  cd state/hopper/wake || return
  echo '{"block":"b","role":"lane","repo":"o/b","paused":{"reset_local":"15:00","sent":true}}' >b.json
  echo '{"block":"c","role":"desk","repo":null,"paused":{"reset_local":"16:00","sent":false}}' >c.json
  echo 'not json' >d.json
  : >e.txt
  echo '{"role":"lane"}' >f.json
  cd "$HOME" || return
  hopper_run wake list
  hopper_run wake list --json
  wake 0
  hopper_run wake list --json
}

# The desk asks for the panes (#98).
case_desk_panes() {
  fakes
  local name
  for name in working idle "done" error failed blocked none auto draft broken; do
    [ "$name" = broken ] && echo "Error: connection refused" >fail/block_broken
    screen 'all good'
    mv screens/block_a "screens/block_$name"
    hopper_run wake register --role lane --block "block:$name"
    printf '{"records":[{"id":"x","state":"other"},{"state":"%s"}]}\n' "$name" >"status/block_$name"
  done
  rm status/block_none status/block_auto status/block_draft
  screen 'all good' '' '  esc to interrupt'
  mv screens/block_a screens/block_auto
  screen 'all good' ' a draft'
  mv screens/block_a screens/block_draft
  mkdir -p state/hopper/wake
  for name in gone broken; do
    printf '{"block":"block:%s","role":"lane","repo":null,"dir":"/x","registered":"2026-12-11T19:00:00Z","paused":null}\n' "$name" \
      >"state/hopper/wake/block_$name.json"
  done
  echo 'not json' >state/hopper/wake/odd.json
  hopper_run desk machine --json
  # Every pane is asked at once, so the order is chance.
  sort -o rex.log rex.log
}

case_log() {
  fakes
  hopper_run wake log
  mkdir -p state/hopper
  : >state/hopper/wake.log
  hopper_run wake log
  seq 1 30 >state/hopper/wake.log
  hopper_run wake log
  hopper_run wake log -n 2
  hopper_run wake log -n 999999
  printf 'no end' >>state/hopper/wake.log
  hopper_run wake log -n 2
  local n
  for n in 0 x -1 '' 1000000 01; do hopper_run wake log -n "$n"; done
  hopper_run wake log -n
  hopper_run wake log 5
  hopper_run wake log -n 5 6
}

# Every text at 14:00, twice, with the pause and the events it gives.
each() { # TEXTS on stdin
  local text
  while IFS= read -r text; do
    rm -rf state
    screen "$(printf '%b' "$text")"
    register
    wake -300 0
  done
}

case_banners() {
  fakes
  each <<'TEXT'
You have hit your usage limit · resets 3pm (America/New_York)
you HAVE hit your USAGE limit · RESETS 3PM (america/new_york)
Claude usage limit reached. Your limit resets at 3:30pm.
5-hour limit reached ∙ resets 15:00
5-hour limit reached
Weekly limit reached.
Session limit reached. Try again later
Usage limit reached. Try again later.
⏺ You've hit your session limit · resets 9am
  ⎿  You’ve hit your limit · resets 8pm (America/New_York)
You've hit your 5-hour limit · resets 1:40pm (America/Chicago)
You've hit your limit · resets 8pm (UTC)
You've hit your limit · resets 8pm (utc)
You've hit your limit · resets 8pm (Nowhere/City)
You've hit your limit · resets 12am
You've hit your limit · resets 12pm
You've hit your limit · resets 12:05 am
You've hit your limit · resets 13pm
You've hit your limit · resets 25:00
You've hit your limit · resets 24pm
You've hit your limit · resets 3:75pm
You've hit your limit · resets 0:00
You've hit your limit · resets 1:59pm
You've hit your limit · resets 2pm
● You've hit your Fable limit · resets Dec 20 at 11pm (America/New_York)
You've hit your weekly limit · resets Nov 20, 11pm
You've hit your weekly limit · resets at December 12 9:15am
You've hit your weekly limit · resets Feb 30 at 9am
You've hit your weekly limit · resets Feb 29 at 9am
You've hit your weekly limit · resets Dec 00 at 9am
You've hit your weekly limit · resets Jun 15 at 9am
You've hit your a-b c-d e-f limit · resets 3pm
You've hit your one two three four limit · resets 3pm
You've hit your limit resets 3pm..
You've hit your limit
You've hit your limit · resets in 4 hours
You've hit your limit · resets 3pm (EST)
You've hit your limit · resets 3pm\n  /upgrade to increase your usage limit.\n\n✻ Worked for 3m 2s
You've hit your limit · resets 3pm\n  ⎿ /usage\n✶ Sautéed for 12s · done
TEXT
}

case_left_alone() {
  fakes
  each <<'TEXT'
⏺ I registered this session with hopper wake, so it resumes by itself if it hits a usage limit.
limit: every reviewer is at its usage limit; round 2 runs on codex at 15:05
"You've hit your 5-hour limit · resets 3pm"
You've hit your 5-hour limit · resets 3pm, so I stopped there.
You've hit your 5-hour limit · resets 3pm\n⏺ Back to work.
You've hit your 5-hour limit · resets 3pm\n❯ continue
You've hit your 5-hour limit · resets 3pm\n✻ Cascading… (37s · thinking for 3s)
You've hit your 5-hour limit · resets 3pm\na\nb\nc\nd\ne
You've hit your 5-hour limit · resets 3pm\nContinuing automatically at 3pm
You've hit your 5-hour limit · resets 3pm\npress ESC to interrupt
Context limit reached
A long line about a usage limit: 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789 0123456789
broken \0303( and a usage limit \0377
\ttabs and a usage limit\r
TEXT
}

# The box and what is around it.
case_boxes() {
  fakes
  local text
  while IFS= read -r text; do
    rm -rf state
    text="${text//REAL/$REAL}"
    text="${text//RULE/$RULE}"
    raw "${text//NBSP/$NBSP}"
    register
    wake -300 0
  done <<'TEXT'
REAL
REAL\nRULE\n❯NBSP\n  a second line\nRULE\n  footer
REAL\n❯NBSP\nRULE
REAL\nRULE\n❯NBSP\n  footer
REAL\nRULE\n❯NBSP\nRULE\n❯ 1. Stop and wait
REAL\nRULE\n❯NBSP\nRULE
REAL\nRULE\n>\nRULE\n\n\n\n
REAL\n╭──────────────╮\n│ >            │\n╰──────────────╯\n  ? for shortcuts
REAL\n━━━━\n┃ ❯ ┃\n━━━━
REAL\n──\n❯\n──
RULE\nREAL\nRULE\nRULE\n❯\nRULE
REAL\nRULE\n❯\nRULE\n1\n2\n3\n4\n5\n6\n7\n8
REAL\nRULE\n❯\nRULE\n1\n2\n3\n4\n5\n6\n7\n8\n9
REAL\nRULE\n❯\nRULE\n  esc to interrupt
REAL\nRULE\n❯ draft\nRULE
RULE\n❯\nRULE

\n\n\n
TEXT
  # More than 60 lines, and more than 40 above the box.
  rm -rf state
  { seq 1 100 && echo "$REAL" && printf '%s\n❯\n%s\n' "$RULE" "$RULE"; } >screens/block_a
  register
  wake -300 0
  sed -i.bak 's/^62$/changed/' screens/block_a && rm screens/block_a.bak
  wake 60
}

case_status() {
  fakes
  local s
  while IFS= read -r s; do
    rm -rf state
    printf '%s' "$s" >status/block_a
    screen "$REAL"
    register
    wake -300 0
  done <<'JSON'
{"records":[{"id":"rex-pair","state":"working"},{"state":"idle"}]}
{"records":[{"id":"rex-pair","state":"idle"},{"state":"working"}]}
{"records":[{"state":"blocked"}]}
{"records":[{"state":"waiting"},{"state":"idle"}]}
{"records":[{"state":"done"}]}
{"records":[{"state":"error"}]}
{"records":[{"state":"failed"}]}
{"records":[{"state":null}]}
{"records":[{"state":7}]}
{"records":[{}]}
{"records":[]}
{"records":["x",{"state":"working"}]}
{}
[]
nothing
JSON
}

# From the limit to continue, with everything that is kept in between.
case_a_whole_pause() {
  fakes
  register conductor
  screen "$REAL"
  wake 0 30 300 1800 3660 3720 4020 4320
  hopper_run wake list
  screen "You've hit your weekly limit · resets 8pm"
  wake 4920 5220 5280
  screen "more
You've hit your weekly limit · resets 8pm"
  wake 21700 21730 22000
  screen 'building...'
  wake 22300 22600
  hopper_run wake list
}

case_the_same_banner_later() {
  fakes
  register
  screen "$REAL"
  wake -300 0 3720 4000 7319 7320 7400 90000 90200
}

case_dated() {
  fakes
  register
  screen "You've hit your Fable limit · resets Dec 11 at 3pm (America/New_York)"
  wake -300 0 3720 4020 7500 90000
  screen 'working'
  wake 90600
  screen "You've hit your Fable limit · resets Dec 11 at 3pm (America/New_York)"
  wake 90900 91200 91500
  screen "You've hit your weekly limit · resets Dec 11 at 9am"
  wake 91800 92100 92400
  screen "You've hit your weekly limit · resets Jan 2 at 11pm"
  wake 92700 93000
}

case_limit_words_after_continue() {
  fakes
  register
  screen "$REAL"
  wake -300 0 3720
  screen "$REAL
❯ continue
⏺ On it."
  wake 4020 4320
  screen "You've hit your Fable limit · resets in 4 hours"
  wake 4620 4920
}

case_an_older_hoppers_pause() {
  fakes
  mkdir -p state/hopper/wake
  local reset guessed sent
  while read -r reset guessed sent; do
    jq -n --argjson r "$((T1400 + reset))" --argjson g "$guessed" --argjson s "$sent" --argjson t "$T1400" '
      {block: "block:a", role: "lane", repo: "o/app", dir: "/x", registered: "2026-12-11T18:00:00Z",
       paused: ({reset: $r, reset_local: "15:00", guessed: $g, seen: $t, sent: $s}
         + if $s then {sent_at: ($r + 120)} else {} end)}' >state/hopper/wake/block_a.json
    screen "$REAL"
    wake 3900 4200 4500
    screen "You've hit your 5-hour limit · resets 8pm"
    wake 4800 5100
  done <<'TEXT'
3600 false false
3600 false true
3600 true false
1800 false false
TEXT
}

case_rex_fails() {
  fakes
  register
  screen "$REAL"
  echo 'Error: connection refused' >fail/block_a
  wake 0
  rm fail/block_a
  wake 300 600
  touch fail/send
  wake 3900
  rm fail/send
  touch fail/send-key
  wake 4200
  rm fail/send-key screens/block_a
  wake 4500
  hopper_run wake list
  hopper_run wake run
}

case_pattern() {
  fakes
  local pattern text
  while IFS= read -r pattern; do
    write_config owner=o project=1 "wake_pattern=$pattern"
    while IFS= read -r text; do
      rm -rf state
      screen "$text"
      register
      wake -300 0
    done <<'TEXT'
usage limit reached, resets 3pm
the rate cap hit us; resets 3pm
rate cap hit; resets 3pm
Rate cap hit.
quota 12 gone
TEXT
  done <<'PATTERNS'
rate cap hit
rate (cap|lid) hit|quota [[:digit:]]+ gone

PATTERNS
}

case_clock_changes() {
  fakes
  local at text
  while IFS='|' read -r at text; do
    rm -rf state
    screen "$text"
    register
    HOPPER_NOW=$((at - 300)) hopper_run wake run
    HOPPER_NOW="$at" hopper_run wake run
  done <<'TEXT'
1793505600|You've hit your limit · resets 1:30am
1793512800|You've hit your limit · resets 1:30am
1793505600|You've hit your limit · resets 9am
1772950000|You've hit your limit · resets 2:30am
1772950000|You've hit your limit · resets Mar 8 at 2:30am
1772950000|You've hit your limit · resets 3am
1798779600|You've hit your limit · resets 12:30am
1798779600|You've hit your weekly limit · resets Jan 1 at 9am
1798779600|You've hit your weekly limit · resets Dec 31 at 9am
TEXT
}

case_zones() {
  fakes
  local tz
  for tz in UTC Asia/Kolkata :Europe/Berlin EST5EDT Nowhere/City /usr/share/zoneinfo/Asia/Tokyo; do
    export TZ="$tz"
    rm -rf state
    screen "You've hit your limit · resets 3pm"
    register
    wake -300 0
  done
  unset TZ
  rm -rf state
  register
  wake -300 0
}

case_one_at_a_time() {
  fakes
  register
  screen "$REAL"
  mkdir state/hopper/wake/.run
  touch state/hopper/wake/.run/pid.999999999
  wake 0
  mkdir state/hopper/wake/.run
  touch "state/hopper/wake/.run/pid.$$"
  wake 300
  rm -r state/hopper/wake/.run
  chmod 500 state/hopper/wake
  wake 300
  chmod 700 state/hopper/wake
}

case_systemd() {
  fakes
  hopper_run wake install --dry-run
  hopper_run wake install --dry-run x
  hopper_run wake install ''
  echo no >linger
  printf '# x hopper wake run\n  # hopper wake run\n' >"$HOME/crontab"
  hopper_run wake install
  rm linger
  echo '*/5 * * * * /x/hopper wake run' >>"$HOME/crontab"
  hopper_run wake install
  find .config state | sort >kept
  hopper_run wake uninstall
  hopper_run wake uninstall
  local step
  for step in daemon-reload enable restart; do
    touch "fail/$step"
    hopper_run wake install
    rm "fail/$step"
  done
  hopper_run wake install
  touch fail/stop fail/daemon-reload
  hopper_run wake uninstall
  rm fail/stop
  touch active fail/is-active
  hopper_run wake uninstall
  rm fail/is-active
  hopper_run wake uninstall
  rm fail/daemon-reload
  touch active
  hopper_run wake uninstall
}

case_systemd_folders() {
  fakes
  export XDG_CONFIG_HOME="$HOME/cfg" XDG_STATE_HOME="$HOME/s %h"
  hopper_run wake install --dry-run
  hopper_run wake install
  echo "$HOME/cfg/systemd/user $HOME/.config/systemd/user" >manager
  hopper_run wake install
  unset XDG_CONFIG_HOME XDG_STATE_HOME TZ
  hopper_run wake install --dry-run
  touch no-systemd
  hopper_run wake uninstall
  hopper_run wake uninstall
  hopper_run wake install
  hopper_run wake install --dry-run
  rm no-systemd
  hopper_run wake uninstall
  local odd="$HOME/a b%c\"d\\e"
  mkdir "$odd"
  mv bin/rex "$odd/rex"
  PATH="$odd:$PATH" hopper_run wake install --dry-run
  hopper_run wake install
  rm -r "$odd"
}

case_launchd() {
  fakes Darwin
  hopper_run wake uninstall
  hopper_run wake install --dry-run
  hopper_run wake install
  hopper_run wake install
  hopper_run wake uninstall
  touch fail/bootstrap fail/bootout
  hopper_run wake install
  hopper_run wake uninstall
  mkdir 'a&b<c>'
  mv bin/rex 'a&b<c>/rex'
  PATH="a&b<c>:$PATH" hopper_run wake install --dry-run
}
