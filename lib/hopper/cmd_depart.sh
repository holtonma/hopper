# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Release trains, departures (holtonma/hopper#17):
#   assemble  build the next train: a release branch of ready cars, tested, as a PR
#   depart    gate, review, CI, merge, deploy, verify (or roll back and revert), ship
#   next      what the /conductor session should do now
#   status, report, abandon, budget, bump
# depart is the only command that merges or deploys. The guard lets it run only as exactly
# `hopper train depart [flags]`, so everything it does happens inside this one process.
# Train state lives in the trains folder: <owner>/<repo>/runs/<id>/state.json.

POLL_SECONDS="${HOPPER_POLL_SECONDS:-30}"        # tests set it to 0
CI_LOOK_SECONDS="${HOPPER_CI_LOOK_SECONDS:-120}" # the most one look at a commit's CI may take; tests lower it

# ---- state -------------------------------------------------------------------------------

runs_dir() { printf '%s/runs' "$(repo_dir "$1")"; }                 # owner/repo
state_file() { printf '%s/%s/state.json' "$(runs_dir "$1")" "$2"; } # owner/repo ID

state_read() { # owner/repo ID
  cat "$(state_file "$1" "$2")" 2>/dev/null
}

# Apply a jq edit to a train's state, with jq args after it. From the read to the write it has the
# state's lock: another depart of the train can't write back what it read before this edit.
state_edit() { state_edit_if true "$@"; } # owner/repo ID JQ [jq args...]

# state_edit, unless TEST fails once it has the lock, which may take a while: then nothing is written.
# Don't give it a process substitution: bash 3.2 closes that before the jq runs. Use stdin.
state_edit_if() { # TEST owner/repo ID JQ [jq args...]
  # shellcheck disable=SC2034 # lock_take sets it to this shell's pid; lock_drop reads it
  local f ok="$1" prog="$4" new locked=0 LOCK_PID
  f="$(state_file "$2" "$3")"
  shift 4
  lock_take "$f.lock" 150 || locked=$?
  case "$locked" in
    1) die "another hopper command has held $f.lock for 30 seconds; wait until it is done, then try again." ;;
    2) die "couldn't write $f." ;;
  esac
  if ! "$ok"; then
    lock_drop "$f.lock"
    return 1
  fi
  if ! new="$(jq -c "$@" "$prog" "$f")"; then
    lock_drop "$f.lock"
    die "couldn't update the train's state in $f."
  fi
  if ! printf '%s\n' "$new" | publish "$f"; then
    lock_drop "$f.lock"
    die "couldn't write $f."
  fi
  lock_drop "$f.lock"
}

# Move a train to a stop. The first time there, `stops` keeps when, and a quiet event says so;
# a second gate, a resume or a step back to ci changes neither. `phase_at` is when it last came
# to the stop it is at.
state_phase() { # owner/repo ID PHASE
  local pr
  pr="$(state_read "$1" "$2" | jq -r --arg p "$3" 'select(.stops[$p] == null) | .release.pr')" || pr=""
  state_edit "$1" "$2" '(if .phase != $p then .phase_at = $t else . end)
    | .phase = $p | .updated = $t | .stops[$p] //= $t' --arg p "$3" \
    --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  # After the state: a crash in between loses the event, and never repeats it.
  [ -z "$pr" ] || events_append stop "$1" "$1#$pr" "train $2 at $3" "$2" false
}

# ---- who is working ----------------------------------------------------------------------
# hopper map moves only what a process is working on now. So assemble and depart keep a record,
# <repo dir>/busy.<pid>.json, and write a quiet busy or idle event whenever it changes. One record
# per process: a second command in the repo can't touch the record of the one at work. None of
# this ever fails a train.
BUSY_FILE=""
BUSY_SINCE=""
BUSY_REPO=""
BUSY_ID=""

# When a process started, to tell it from a later one with the same pid.
process_started() { LC_ALL=C TZ=UTC ps -o lstart= -p "$1" 2>/dev/null | tr -s ' '; } # PID

# The process of a busy record still runs.
busy_alive() { # FILE
  local pid started
  pid="$(jq -r '.pid | numbers' "$1" 2>/dev/null)" && [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null || return 1
  started="$(jq -r '.started | strings' "$1" 2>/dev/null)" && [ -n "$started" ] &&
    [ "$started" = "$(process_started "$pid")" ]
}

# Say what this process does for a train, from now until it ends. TESTING is the numbers of the
# PRs whose tests run now.
train_busy() { # owner/repo ID assemble|depart TEXT [TESTING-JSON]
  local f
  if [ -z "$BUSY_FILE" ]; then
    for f in "$(repo_dir "$1")"/busy.*.json; do
      [ ! -f "$f" ] || busy_alive "$f" || rm -f "$f"
    done
    BUSY_FILE="$(repo_dir "$1")/busy.$$.json"
    BUSY_SINCE="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    BUSY_REPO="$1"
    trap train_exit EXIT
  fi
  BUSY_ID="$2" # assemble may have to give its train another number
  train_lock_note "$2"
  jq -cn --arg id "$2" --arg doing "$3" --arg since "$BUSY_SINCE" --argjson testing "${5:-[]}" \
    --argjson pid "$$" --arg started "$(process_started "$$")" '
    {train: $id, doing: $doing, since: $since, testing: $testing, pid: $pid, started: $started}' |
    publish "$BUSY_FILE" 2>/dev/null || true
  events_append busy "$1" "" "$4" "$2" false
}

# For train_exit, in a process that called train_busy.
busy_end() {
  rm -f "$BUSY_FILE" 2>/dev/null
  events_append idle "$BUSY_REPO" "" "train $BUSY_ID: hopper stopped working on it" "$BUSY_ID" false
}

# The records of the processes that work on REPO's trains now, oldest first. One that is damaged,
# or left by a process that was killed, doesn't count.
train_busy_json() { # owner/repo
  local f
  for f in "$(repo_dir "$1")"/busy.*.json; do
    [ ! -f "$f" ] || ! busy_alive "$f" || jq -c '
      select((.train | type) == "string" and (.train | test("^[0-9]{8}-[0-9]+$")))
      | select(.doing == "assemble" or .doing == "depart")
      | select((.since | type) == "string" and (.since | fromdateiso8601? // null) != null)
      | select((.testing | type) == "array" and all(.testing[]; type == "number"))
      | {train, doing, since, testing}' "$f" 2>/dev/null
  done | jq -cs 'sort_by(.since)'
}

# ---- the train lock ----------------------------------------------------------------------
# One process at a time makes, departs or abandons a train of a repo, or bumps a car of one: assemble,
# depart, abandon and bump hold <repo dir>/train.lock (lock_take, in common.sh) from before they read any train's
# state until they end. Two departs of one train would deploy twice, and a bump beside a departure could
# put back a state from before its merge. The holder's mark in it has a note that says
# who it is, {pid, proc, doing, train, command}, for whoever comes second. Per machine, as the train records are.
# A command from the train's settings (a deploy, say) has a mark of its own while it runs: it goes on
# when hopper is killed, and the lock is held until it ends.
TRAIN_LOCK_DIR=""
TRAIN_LOCK_DOING=""
TRAIN_LOCK_ID=""

# Which process has this pid now: another one that gets the pid later gives another answer. Not ps on
# Linux, where the start time it prints can shift when the clock is corrected. The first word says which
# kind of answer it is, as only two of one kind can be compared. Fails when it can't tell.
proc_id() { # PID
  local os boot stat ticks started
  os="$(uname -s)" && [ -n "$os" ] || return 1
  if [ "$os" != Linux ]; then
    started="$(process_started "$1")" && [ -n "$started" ] || return 1
    printf 'ps %s' "$started"
    return 0
  fi
  boot="$(cat /proc/sys/kernel/random/boot_id 2>/dev/null)" && [ -n "$boot" ] || return 1
  stat="$(cat "/proc/$1/stat" 2>/dev/null)" || return 1
  # After the program's name, which can hold spaces and brackets.
  ticks="$(cut -d' ' -f20 <<<"${stat##*) }")"
  [[ "$ticks" =~ ^[0-9]+$ ]] || return 1
  printf 'linux %s %s' "$boot" "$ticks"
}

# Sets TRAIN_HOLDER to the note of the live process that has the train lock, or to nothing: nobody has
# it, or it can't be told who. This lock is held for hours, so after a crash another program can have
# the holder's pid. Such a mark is cleared here; lock_take only sees that its pid lives. It is cleared
# only when two whole answers of one kind differ: whatever can't be read or compared is held.
TRAIN_HOLDER=""
train_holder() {
  local f pid note proc now
  TRAIN_HOLDER=""
  for f in "$TRAIN_LOCK_DIR"/pid.*; do
    pid="${f##*/pid.}"
    if [ ! -f "$f" ] || [ "$pid" = "$$" ] || ! kill -0 "$pid" 2>/dev/null; then continue; fi
    note="$(jq -c 'select(type == "object" and (.proc | type) == "string")' "$f" 2>/dev/null)" && [ -n "$note" ] || continue
    proc="$(jq -r .proc <<<"$note" 2>/dev/null)" && [ -n "$proc" ] || continue
    now="$(proc_id "$pid")" && [ -n "$now" ] || continue
    if [ "$proc" = "$now" ]; then
      # Hopper itself, rather than the command it runs: that one is named only when it is alone.
      [ -n "$TRAIN_HOLDER" ] && jq -e .command >/dev/null 2>&1 <<<"$note" || TRAIN_HOLDER="$note"
    elif [ "${proc%% *}" = "${now%% *}" ]; then
      rm -f "$f" 2>/dev/null
      rmdir "$TRAIN_LOCK_DIR" 2>/dev/null || true
    fi
  done
}

# Write the holder's note. Moved onto the mark from outside the lock's folder, where any other name
# counts as a mark. It never fails a train.
train_lock_note() { # [ID [PID]]
  local tmp pid="${2:-$$}"
  TRAIN_LOCK_ID="${1:-}"
  [ -n "$TRAIN_LOCK_DIR" ] && [ -e "$TRAIN_LOCK_DIR/pid.$pid" ] || return 0
  tmp="${TRAIN_LOCK_DIR%/*}/train-lock.$pid.tmp"
  { jq -cn --argjson pid "$pid" --arg proc "$(proc_id "$pid")" --arg doing "$TRAIN_LOCK_DOING" --arg id "$TRAIN_LOCK_ID" \
    --argjson hopper "$$" '{pid: $pid, proc: $proc, doing: $doing, train: (if $id == "" then null else $id end),
      command: ($pid != $hopper)}' >"$tmp" &&
    mv -f "$tmp" "$TRAIN_LOCK_DIR/pid.$pid"; } 2>/dev/null || rm -f "$tmp" 2>/dev/null || true
}

# In a subshell that is about to run a command from the train's settings: put this process's own mark
# in the lock. Fails when hopper has died, as another process may have the lock by now. The mark comes
# first, so whoever takes the lock after that look sees it. A mark that can't be written fails no train.
train_lock_child() {
  local pid
  [ -n "$TRAIN_LOCK_DIR" ] || return 0
  pid="$(shell_pid)" # $$ is hopper's here
  { : >"$TRAIN_LOCK_DIR/pid.$pid"; } 2>/dev/null || true
  if ! kill -0 "$$" 2>/dev/null; then
    rm -f "$TRAIN_LOCK_DIR/pid.$pid" 2>/dev/null
    rmdir "$TRAIN_LOCK_DIR" 2>/dev/null
    return 1
  fi
  train_lock_note "$TRAIN_LOCK_ID" "$pid"
}

# Why the train lock can't be had, from TRAIN_HOLDER.
train_held() { # owner/repo
  if [ -z "$TRAIN_HOLDER" ]; then
    printf 'another hopper command is working on a train of %s; try again in a minute.' "$1"
    return 0
  fi
  jq -r --arg r "$1" '
    (if .train then "train \(.train) of \($r)" else "a train of \($r)" end) + " is "
    + ({assemble: "being assembled by", depart: "departing in", abandon: "being abandoned by",
        bump: "having a car bumped by"}[.doing] // "held by")
    + " process \(.pid); wait until it ends."' <<<"$TRAIN_HOLDER"
}

# Take the train lock for the rest of this process, or die saying who has it. A repo without a folder
# was never enabled and has no train: there is nothing to lock, and nothing is written.
train_lock() { # owner/repo assemble|depart|abandon|bump
  [ -d "$(repo_dir "$1")" ] || return 0
  TRAIN_LOCK_DIR="$(repo_dir "$1")/train.lock"
  TRAIN_LOCK_DOING="$2"
  trap train_exit EXIT
  train_holder
  [ -z "$TRAIN_HOLDER" ] || die "$(train_held "$1")"
  # 7 s: two that start together both back off, and a folder that a crash left empty is cleared after 5.
  lock_take "$TRAIN_LOCK_DIR" 35
  case $? in
    0) ;;
    2) die "can't write in $TRAIN_LOCK_DIR; check its permissions." ;;
    *)
      train_holder
      die "$(train_held "$1")"
      ;;
  esac
  train_lock_note
}

# The exit trap of assemble, depart, abandon and bump. It keeps the exit status. The lock goes last, so that
# the next holder's busy event comes after our idle one.
train_exit() {
  [ -z "$BUSY_FILE" ] || busy_end
  [ -z "$TRAIN_LOCK_DIR" ] || lock_drop "$TRAIN_LOCK_DIR"
}

# Train IDs of REPO, oldest first.
train_ids() { # owner/repo
  local d
  d="$(runs_dir "$1")"
  [ -d "$d" ] || return 0
  find "$d" -mindepth 1 -maxdepth 1 -type d -exec basename {} \; | sort -t- -k1,1 -k2,2n
}

# The ID of REPO's open train (status "open"), or nothing.
open_train() { # owner/repo
  local id
  for id in $(train_ids "$1"); do
    [ "$(state_read "$1" "$id" | jq -r '.status // empty' 2>/dev/null)" = open ] && {
      printf '%s' "$id"
      return 0
    }
  done
  return 0
}

# The latest train that left (merged), as its state JSON, or nothing.
last_departed() { # owner/repo
  local id s out=""
  for id in $(train_ids "$1"); do
    s="$(state_read "$1" "$id")" || continue
    [ "$(jq -r '.merged_at // empty' <<<"$s")" = "" ] || out="$s"
  done
  printf '%s' "$out"
}

now() { date +%s; }

# ---- waiting -----------------------------------------------------------------------------

# Every wait counts awake time: wait_start, then wait_tick between polls, and WAITED holds the
# seconds so far. The time the poll itself took counts too, since reads that are tried again can
# take minutes, but at most POLL_MAX of it: more means the machine slept. A pause that took much
# longer than it should means the same (or the clock was set), and then only the pause counts.
# `wait_tick unread` is for a poll that got no answer: the pause doubles, up to 4 times
# POLL_SECONDS, until a poll is answered again.
POLL_MAX=300
WAITED=0
WAIT_AT=0
WAIT_DELAY=0
wait_start() {
  WAITED=0
  WAIT_AT="$(now)"
  WAIT_DELAY="$POLL_SECONDS"
}

wait_tick() { # [unread]
  local t poll pause
  [ "${1:-}" = unread ] || WAIT_DELAY="$POLL_SECONDS"
  t="$(now)"
  poll=$((t - WAIT_AT))
  sleep "$WAIT_DELAY"
  WAIT_AT="$(now)"
  pause=$((WAIT_AT - t))
  if [ "$poll" -gt "$POLL_MAX" ]; then
    wait_slept "a check" "$poll" "$POLL_MAX"
    poll="$POLL_MAX"
  fi
  if [ "$pause" -gt $((WAIT_DELAY + 60)) ]; then
    wait_slept "the pause between two checks" "$pause" "$WAIT_DELAY"
    pause="$WAIT_DELAY"
  fi
  [ "$poll" -ge 0 ] || poll=0
  [ "$pause" -ge "$WAIT_DELAY" ] || pause="$WAIT_DELAY"
  WAITED=$((WAITED + poll + pause))
  if [ "${1:-}" = unread ] && [ "$WAIT_DELAY" -lt $((POLL_SECONDS * 4)) ]; then
    WAIT_DELAY=$((WAIT_DELAY * 2))
  fi
}

# Count the time since the last count for work that was cut off at MAX seconds (gh_within): all of
# it, however slow, and at most MAX, since only a machine that slept can make it longer (or a gh call
# that hangs where perl is missing, which then counts as MAX too).
wait_count() { # MAX
  local t gap
  t="$(now)"
  gap=$((t - WAIT_AT))
  WAIT_AT="$t"
  [ "$gap" -le "$1" ] || gap="$1"
  [ "$gap" -ge 0 ] || gap=0
  WAITED=$((WAITED + gap))
}

# ANSWERED: the seconds waited up to now, so with what this poll has taken so far, which WAITED
# gets only at the next tick. For a limit that runs from what a poll found out, such as a grace.
ANSWERED=0
wait_answered() {
  local poll
  poll=$(($(now) - WAIT_AT))
  [ "$poll" -le "$POLL_MAX" ] || poll="$POLL_MAX"
  [ "$poll" -ge 0 ] || poll=0
  ANSWERED=$((WAITED + poll))
}

wait_slept() { # WHAT SECONDS COUNTED
  printf 'hopper: %s took %s seconds; this machine probably slept, so only %s of them count\n' "$1" "$2" "$3" >>"${DLOG:-/dev/null}"
}

# Run a command that needs the network up to 4 times, with growing pauses.
retry() { # CMD...
  local i
  for i in 1 2 3 4; do
    "$@" && return 0
    [ "$i" -eq 4 ] || sleep $((POLL_SECONDS * i))
  done
  return 1
}

# ---- keeping the Mac awake ---------------------------------------------------------------

# Why this Mac could sleep during a departure whatever hopper does, or nothing. caffeinate -s
# works only on AC power, and nothing keeps a closed lid awake unless a display is connected.
# An answer that can't be read doesn't count.
awake_problem() {
  local lid
  [ "$(uname -s)" = Darwin ] || return 0
  case "$(pmset -g batt 2>/dev/null)" in
    *"'Battery Power'"* | *"'UPS Power'"*)
      printf 'this Mac is on battery power and could sleep while the train is out; plug it in'
      return 0
      ;;
  esac
  lid="$(ioreg -r -k AppleClamshellState -d 1 2>/dev/null)" || return 0
  if [[ "$lid" == *'"AppleClamshellState" = Yes'* && "$lid" == *'"AppleClamshellCausesSleep" = Yes'* ]]; then
    printf "this Mac's lid is closed and it could sleep while the train is out; open it"
  fi
}

# Keep this Mac awake until this process ends.
keep_awake() {
  [ "$(uname -s)" = Darwin ] && command -v caffeinate >/dev/null 2>&1 || return 0
  caffeinate -i -s -w $$ </dev/null >/dev/null 2>&1 &
}

# YYYY-MM-DD for EPOCH in TZ.
local_day() { date_at "$1" "$2" '%Y-%m-%d'; } # EPOCH TZ

# Epoch for a local time "YYYY-MM-DD HH:MM" in TZ (GNU date -d, else BSD -j -f).
# BSD date fills fields the format leaves out from the clock, so seconds are given as :00.
epoch_at() { # "YYYY-MM-DD HH:MM" TZ
  LC_ALL=C TZ="$2" date -d "$1:00" +%s 2>/dev/null ||
    LC_ALL=C TZ="$2" date -j -f '%Y-%m-%d %H:%M:%S' "$1:00" +%s 2>/dev/null
}

# Trains that merged today (local day in the settings' zone).
trains_today() { # owner/repo SETTINGS
  local tz today id n=0
  tz="$(jq -r .windows.timezone <<<"$2")"
  today="$(local_day "$(now)" "$tz")"
  for id in $(train_ids "$1"); do
    [ "$(state_read "$1" "$id" | jq -r '.merged_day // empty')" = "$today" ] && n=$((n + 1))
  done
  printf '%s' "$n"
}

# Today's budget: per_day, or the lower override set today with train budget.
budget_today() { # owner/repo SETTINGS
  local per tz today f n day
  per="$(jq -r .trains.per_day <<<"$2")"
  tz="$(jq -r .windows.timezone <<<"$2")"
  today="$(local_day "$(now)" "$tz")"
  f="$(repo_dir "$1")/budget"
  if [ -f "$f" ]; then
    read -r n day <"$f" || true
    if [ "${day:-}" = "$today" ] && [[ "${n:-}" =~ ^[0-9]+$ ]] && [ "$n" -lt "$per" ]; then per="$n"; fi
  fi
  printf '%s' "$per"
}

# The first time the deploy window is open at or after EPOCH, within 8 days; nothing if none.
# Only the window's boundaries are tried (each open window's start on each day, and each
# blackout's end), so this is a few dozen checks, never a minute-by-minute walk.
next_opening() { # SETTINGS EPOCH
  local s="$1" at="$2" tz day d from cands="" c
  tz="$(jq -r .windows.timezone <<<"$s")"
  [ "$(window_state "$s" "$at")" = open ] && {
    printf '%s' "$at"
    return 0
  }
  for d in 0 1 2 3 4 5 6 7 8; do
    day="$(local_day "$((at + d * 86400))" "$tz")"
    while IFS= read -r from; do
      [ -n "$from" ] || continue
      c="$(epoch_at "$day $from" "$tz")" || continue
      cands="$cands$c"$'\n'
    done < <(jq -r '.windows.open[].from' <<<"$s" | sort -u)
  done
  while IFS= read -r from; do
    [ -n "$from" ] || continue
    c="$(epoch_at "${from/T/ }" "$tz")" || continue
    cands="$cands$c"$'\n'
  done < <(jq -r '(.windows.blackouts // [])[].to' <<<"$s")
  while IFS= read -r c; do
    [ -n "$c" ] && [ "$c" -gt "$at" ] || continue
    if [ "$(window_state "$s" "$c")" = open ]; then
      printf '%s' "$c"
      return 0
    fi
  done < <(printf '%s' "$cands" | sort -n -u)
  return 0
}

# Local midnight after EPOCH, as epoch.
next_midnight() { # SETTINGS EPOCH
  local tz
  tz="$(jq -r .windows.timezone <<<"$1")"
  epoch_at "$(local_day "$(($2 + 86400))" "$tz") 00:00" "$tz"
}

# The review ID of a train: train-<slug>-<id>, with only the slug shortened to fit 64.
train_review_id() { # owner/repo ID
  local slug max
  slug="$(slug_part "${1%%/*}-${1##*/}")"
  max=$((64 - 7 - ${#2}))
  slug="${slug:0:max}"
  slug="${slug%-}"
  [ -n "$slug" ] || slug=repo
  printf 'train-%s-%s' "$slug" "$2"
}

# ---- a train's environment ------------------------------------------------------------------
# The settings' `env`: what the repo's commands and git hooks need. Only the commands that run in
# the release folder get it, never hopper's own process. With no settings read, it is only
# HOPPER_SLOT, which says who runs them: a repo can give its train and each lane their own test
# database or port.

TRAIN_PATH=""
TRAIN_SET=()
TRAIN_GIT=git
# Only run_tests sets these, while the repo's tests run.
FAILED_TESTS=""
RETRY_TESTS=""

use_train_env() { # SETTINGS
  local line
  TRAIN_PATH=""
  TRAIN_SET=()
  # Found now: a folder on path_prepend mustn't change which git hopper runs.
  TRAIN_GIT="$(type -P git)" && [ -n "$TRAIN_GIT" ] || TRAIN_GIT=git
  while IFS= read -r line; do
    [ -z "$line" ] || TRAIN_PATH="$TRAIN_PATH$(expand_tilde "$line"):"
  done < <(jq -r '(.env.path_prepend // [])[]' <<<"$1")
  while IFS= read -r line; do
    [ -z "$line" ] || TRAIN_SET+=("${line%%=*}=$(expand_tilde "${line#*=}")")
  done < <(jq -r '(.env.set // {}) | to_entries[] | "\(.key)=\(.value)"' <<<"$1")
}

# For a subshell: it changes this process's environment.
export_train_env() {
  # Kept where no setting can change them: one may be called FAILED_TESTS too.
  set -- "$FAILED_TESTS" "$RETRY_TESTS"
  # PATH first: a setting may be called TRAIN_PATH too.
  [ -z "$TRAIN_PATH" ] || export PATH="$TRAIN_PATH$PATH"
  [ "${#TRAIN_SET[@]}" -eq 0 ] || export "${TRAIN_SET[@]}"
  unset HOPPER_FAILED_TESTS HOPPER_RETRY_TESTS # another run's, when hopper itself is being tested
  [ -z "$1" ] || export HOPPER_FAILED_TESTS="$1"
  [ -z "$2" ] || export HOPPER_RETRY_TESTS="$2"
  export HOPPER_SLOT=train # last: also over a lane's, when assemble runs in its pane
}

in_train_env() ( # CMD...
  export_train_env
  "$@"
)

# git in DIR with the train's environment, for whatever can run a hook or a filter.
train_git() { # DIR GIT-ARGS...
  local dir="$1"
  shift
  in_train_env "$TRAIN_GIT" -C "$dir" "$@"
}

# A mark of this session's environment: the same for each command of one session.
session_mark() {
  env | LC_ALL=C sort | grep -vE '^(PWD|OLDPWD|SHLVL|_)=' | cksum | cut -d' ' -f1
}

# ---- argument helpers ----------------------------------------------------------------------

# Sets REPO_ARG from the first non-option argument or the current repo.
repo_or_current() { # WHAT [REPO]
  if [ -n "${2:-}" ]; then
    valid_repo "$2" || usage_error "train $1 takes owner/repo: $2"
    REPO_ARG="$(lower "$2")"
  else
    resolve_current_repo || usage_error "not in a GitHub checkout; use hopper train $1 owner/repo"
    REPO_ARG="$(lower "$CURRENT_REPO")"
  fi
}

# Run COMMAND words with {sha} replaced and a leading ~ expanded, in DIR, with the train's
# environment, and with a mark of its own in the train lock.
run_argv() { # DIR SHA WORD...
  local dir="$1" sha="$2" w rc=0 words=()
  shift 2
  for w in "$@"; do
    w="${w//\{sha\}/$sha}"
    words+=("$(expand_tilde "$w")")
  done
  (
    cd "$dir" && train_lock_child || exit 1
    export_train_env
    # exec, so that the process with the mark is the command itself. A shell builtin can't have it.
    ! type -P -- "${words[0]}" >/dev/null || exec "${words[@]}"
    "${words[@]}"
  ) || rc=$?
  # Its mark is a dead process's now.
  [ -z "$TRAIN_LOCK_DIR" ] || lock_others "$TRAIN_LOCK_DIR" || true
  return "$rc"
}

# Run each command of a JSON list of argv lists in DIR, appending output to LOG.
run_commands() { # DIR LOG COMMANDS-JSON [SHA]
  local dir="$1" log="$2" cmds="$3" sha="${4:-}" n i
  n="$(jq length <<<"$cmds")"
  for ((i = 0; i < n; i++)); do
    local words=()
    while IFS= read -r w; do words+=("$w"); done < <(jq -r ".[$i][]" <<<"$cmds")
    printf '$ %s\n' "${words[*]}" >>"$log"
    run_argv "$dir" "$sha" "${words[@]}" >>"$log" 2>&1 || return 1
  done
}

# The settings' `tests`, in DIR with the cars SET. A test can fail because the machine is slow, so when
# a command fails and its runner listed at most RETRY_MAX failed tests in HOPPER_FAILED_TESTS, it runs
# once more with that list in HOPPER_RETRY_TESTS, to run only those. The whole command, because
# what comes after the tests in it hasn't run yet. What passes then is added to FLAKY.
RETRY_MAX=20
FLAKY="[]"
run_tests() { # DIR LOG COMMANDS-JSON SET RUN-FOLDER
  local dir="$1" log="$2" set="$4" list="$5/failed-tests" n i cmd count ok flaky
  n="$(jq length <<<"$3")"
  for ((i = 0; i < n; i++)); do
    cmd="$(jq -c ".[$i]" <<<"$3")"
    : >"$list" || die "can't write $list; check the disk and its permissions, then run hopper train assemble again."
    ok=true
    FAILED_TESTS="$list"
    run_commands "$dir" "$log" "[$cmd]" || ok=false
    FAILED_TESTS=""
    [ "$ok" = false ] || continue
    count="$(jq -Rs '[split("\n")[] | select(test("[^[:space:]]"))] | length' "$list")" || return 1
    [ "$count" -ge 1 ] && [ "$count" -le "$RETRY_MAX" ] || return 1
    # For the report, and now, because the runner may change the list. On stdin, since a line of it
    # can be too long for an argument.
    flaky="$(jq -Rsc '[split("\n")[] | select(test("[^[:space:]]"))
        | .[:1000] | gsub("\t"; ": ") | gsub("[[:cntrl:]]"; "") | .[:300]]' "$list")" &&
      flaky="$(printf '%s\n' "$FLAKY" "$cmd" "$flaky" | jq -nc --arg w "$set" '
        input as $all | input as $c | input as $t | $all + [{command: ($c | join(" ")), with: $w, tests: $t}]')" ||
      flaky=""
    printf -- '--- %s failed test(s) once more\n' "$count" >>"$log"
    ok=true
    RETRY_TESTS="$list"
    run_commands "$dir" "$log" "[$cmd]" || ok=false
    RETRY_TESTS=""
    [ "$ok" = true ] || return 1
    # The tests passed, whatever happened to the note of them.
    if [ -n "$flaky" ]; then
      FLAKY="$flaky"
    else
      printf "hopper: couldn't note the flaky tests for the train's report; see %s.\n" "$log" >&2
    fi
  done
  rm -f "$list"
}

# ---- items: bump and revert -----------------------------------------------------------------

# For the exit code of a command run in a subshell that takes a lock. The lock's trap turns Ctrl-C into
# an exit code, so bash wouldn't stop this process by itself.
stop_if_interrupted() { # EXIT-CODE
  case "$1" in 130 | 143) exit "$1" ;; esac
}

# The train's own ways into the Go program's commands (cli/internal/queue). They are functions of
# their own so that tests can replace them. Each takes the locks it needs: never call one while this
# process holds the lane lock or the board lock.

# hopper status, without its answer: it prints "true" once the Status is written, also when the command
# fails after that. OPTIONS go first. With --keep-taken, an item that somebody has (In progress or
# Needs you) stays as it is and only gets the comment, which counts as written; and "reopened " comes
# before the Status is written, when the issue had to be reopened: a workflow of the project can make it
# In progress for that. With --reopened, for the next try, In progress with no lane's record may be that
# or somebody's own doing: it stays, and the comment says so. --reason CODE is why hopper itself parks an
# item, for its event.
train_status() { # [OPTIONS] REF STATUS --comment TEXT
  local CLI
  cli_ready && "$CLI" status-car "$@" </dev/null
}

# hopper queue add --front, without its answer and its events: the train has its own.
train_queue_front() { # REF...
  local CLI
  cli_ready && "$CLI" queue-add-quiet --front "$@" </dev/null
}

# hopper shipped. The loaded board goes with it, for when GitHub can't give a new one.
train_shipped() { # REF [OPTIONS]
  local CLI board rc=0
  cli_ready || return 1
  if [ -z "$PROJECT" ]; then
    "$CLI" shipped-car "$@" </dev/null
    return
  fi
  board="$(mktemp "${TMPDIR:-/tmp}/hopper-board.XXXXXX")" || board=""
  if [ -z "$board" ] || ! printf '%s\n' "$PROJECT" >"$board"; then
    printf "hopper: can't write a temporary file in %s; check its space and permissions.\n" "${TMPDIR:-/tmp}" >&2
    [ -z "$board" ] || rm -f "$board"
    return 1
  fi
  "$CLI" shipped-car --board "$board" "$@" </dev/null || rc=$?
  rm -f "$board"
  return "$rc"
}

# A car back to its lane: comment, Todo, front of the queue, event. Never fails the caller.
# CODE is why, and CONFLICT what conflict_json says, both for the event.
bump_car() { # owner/repo TRAIN CAR-JSON REASON NOTIFY CODE [CONFLICT]
  local repo="$1" train="$2" car="$3" reason="$4" item pr rc=0 more
  item="$(jq -r .item <<<"$car")"
  pr="$(jq -r .pr <<<"$car")"
  (train_status "$item" todo --comment "Train bump: $train
$reason") >/dev/null || rc=$?
  stop_if_interrupted "$rc"
  [ "$rc" -eq 0 ] || printf "hopper: couldn't send %s back to Todo; do it by hand.\n" "$item" >&2
  rc=0
  (train_queue_front "$item") >/dev/null || rc=$?
  stop_if_interrupted "$rc"
  [ "$rc" -eq 0 ] || printf "hopper: couldn't put %s first in the queue.\n" "$item" >&2
  more="$(jq -cn --arg r "$6" --arg pr "$pr" --argjson c "${7:-null}" \
    '{reason: $r, pr: $pr} + (if $c == null then {} else {conflict: $c} end)')" || more="$(event_reason "$6")"
  events_append bumped "$repo" "$item" "$pr bumped from train $train: $reason" "$train" "$5" "$more"
}

# ---- what a conflict bump records (#256) ----

# Try to merge HEAD into BASE, two commits, in DIR's objects alone. Prints {real, paths}: real is true
# when git finds a conflict, false when it merges cleanly, and null when it can't say (a commit that
# isn't here, or a git before 2.38).
conflict_try() { # DIR BASE HEAD
  local out rc=0
  out="$(
    rule_git "$1" merge-tree --write-tree --name-only --no-messages -z "$2" "$3" 2>/dev/null </dev/null |
      jq -Rsc 'split("\u0000") | select(.[0] // "" | test("^[0-9a-f]{40,64}$")) | .[1:] | map(select(. != "")) | unique'
    exit "${PIPESTATUS[0]}"
  )" || rc=$?
  # Without the tree it made there was no merge: git exits with 1 for a missing commit too.
  case "$rc ${out:+merged}" in
    '0 merged') printf '{"real":false,"paths":[]}' ;;
    '1 merged') printf '{"real":true,"paths":%s}' "$out" ;;
    *) printf '{"real":null,"paths":[]}' ;;
  esac
}

# The merged PRs that changed one of PATHS (a JSON list, on stdin) in what BASE has and HEAD doesn't, as
# [{pr, train}], the newest first. A commit inside a branch often names an issue, so a number counts
# only where it is a PR: a merge or squash on the default branch's own chain, with GitHub's own title,
# and the merge of a car, which car_message names. A release PR isn't one: its cars are.
JQ_CAUSES='
  ($repo | ascii_downcase) as $r
  | input as $paths
  | ($paths | map({key: ., value: true}) | from_entries) as $hit
  | [inputs | split("\u001e")[] | select(. != "") | split("\u0000")
     | {chain: (.[0] == "chain"), merge: (.[1] | contains(" ")), subject: .[2],
        files: (.[3:] | map(ltrimstr("\n")))}
     | select(any(.files[]; $hit[.] != null))
     | . as $c
     | if .merge and (.chain | not) then
         (.subject | capture("^Train (?<train>[0-9]{8}-[0-9]+): (?<pr>[^ #]+#[0-9]+)( |$)")
          | .pr |= ascii_downcase | select(.pr | startswith("\($r)#")) | {pr, train})
       elif .chain then
         (.subject | capture(if $c.merge then "^Merge pull request #(?<n>[0-9]+) from (?!\\S+?/release/[0-9-]+$)"
                             else "\\(#(?<n>[0-9]+)\\)$" end)
          | {pr: "\($r)#\(.n)", train: null})
       else empty end]
  | reduce .[] as $c ([]; if any(.[]; .pr == $c.pr) then . else . + [$c] end)'
conflict_causes() { # owner/repo DIR BASE HEAD
  local show=(log --diff-merges=first-parent --name-only -z -n 1000) paths
  paths="$(cat)"
  {
    printf '%s\n' "$paths"
    {
      rule_git "$2" "${show[@]}" --first-parent --format='%x1echain%x00%P%x00%s' "$4..$3"
      rule_git "$2" "${show[@]}" --merges --format='%x1eall%x00%P%x00%s' "$4..$3"
    } 2>/dev/null </dev/null | jq -Rs .
  } | jq -cn --arg repo "$1" "$JQ_CAUSES"
}

# The conflict of an event: {real, paths, path_count, with, base}. It goes to other programs as one
# argument, which Linux keeps under 128 KB, so it has at most 50 paths, none of them very long, and 20
# causes. BASE is empty when it isn't known. It never fails: what can't be found out is null or empty.
conflict_json() { # owner/repo DIR BASE HEAD TRY-JSON
  local with="[]"
  if [ -n "$3" ] && [ "$(jq '.paths | length' <<<"$5")" != 0 ]; then
    with="$(jq -c .paths <<<"$5" | conflict_causes "$1" "$2" "$3" "$4")" && [ -n "$with" ] || with="[]"
  fi
  printf '%s\n' "$5" "$with" | jq -cn --arg base "$3" '
    input as $t | input as $w
    | {real: $t.real, paths: ([$t.paths[] | select(tojson | utf8bytelength <= 1000)][:50]),
       path_count: ($t.paths | length), with: $w[:20], base: (if $base == "" then null else $base end)}' ||
    printf '{"real":null,"paths":[],"path_count":0,"with":[],"base":null}'
}

# The default branch's commit on origin now, or nothing. The gate's fetch goes on with what is there
# when it fails, and with an old commit a real conflict could look like none.
fresh_base() { # DIR DEFAULT
  git_origin "$1" fetch -q origin "$2" >/dev/null 2>&1 </dev/null &&
    git -C "$1" rev-parse -q --verify "refs/remotes/origin/$2^{commit}" 2>/dev/null
}

# Cars In review (and not drafts) that no train can take until their lane works on them: their
# CI failed, or GitHub says they conflict with the default branch (a settled answer; while it
# is still checking, the reason is another one). From GATE_CARS; prints a JSON list.
JQ_SEND_BACK='[.[] | select(.item != null and (.ready | not))
  | select(all(.reasons[]; (startswith("hopper item is ") or . == "draft") | not))
  | . + {ci_failures: [.reasons[] | select(startswith("CI: ")
      and test("(failure|error|cancelled|timed_out|action_required|startup_failure)$"))
      | sub(" is "; " ")] | unique,
      conflict: (.reasons | index("conflicts with the default branch") != null)}
  | select((.ci_failures | length > 0) or .conflict)]'

# Bump each of those cars once; prints {ci_failed: [PR], conflicts: [PR]}.
bump_send_back() { # owner/repo SETTINGS
  local back car day notify label code head try conflict base=""
  back="$(jq -c "$JQ_SEND_BACK" <<<"$GATE_CARS")"
  day="$(local_day "$(now)" "$(jq -r .windows.timezone <<<"$2")")"
  notify="$(jq -r '.notify.push != false' <<<"$2")"
  ! jq -e 'any(.[]; .conflict)' >/dev/null <<<"$back" || base="$(fresh_base "$GATE_CO" "$GATE_DEF")" || base=""
  while IFS= read -r car; do
    [ -n "$car" ] || continue
    code=ci
    conflict=""
    if [ "$(jq -r .conflict <<<"$car")" = true ]; then
      [ "$(jq '.ci_failures | length' <<<"$car")" != 0 ] || code=conflict
      head="$(jq -r .head <<<"$car")"
      try='{"real":null,"paths":[]}'
      [ -z "$base" ] || try="$(conflict_try "$GATE_CO" "$base" "$head")"
      conflict="$(conflict_json "$1" "$GATE_CO" "$base" "$head" "$try")"
    fi
    label="$(jq -r 'if .ci_failures | length > 0 then "ci" else "conflict" end' <<<"$car")"
    bump_car "$1" "$label-${day//-/}" "$car" "$(jq -r '
      (.ci_failures | map(sub("^CI: "; "")) | join(", ")) as $f
      | "\(.pr) can'"'"'t go in a train: "
      + (if $f == "" then "it conflicts with the default branch. Merge the default branch into its branch (never rebase or force-push), resolve the conflict"
         else "its required checks failed (\($f))"
           + (if .conflict then ", and it conflicts with the default branch. Merge the default branch into its branch (never rebase or force-push), resolve the conflict, fix the checks"
              else ". Fix them on its branch (merge the default branch in if needed; never rebase or force-push)" end) end)
      + ", audit again at the new head, and mark it In review."' <<<"$car")" "$notify" "$code" "$conflict"
  done < <(jq -c '.[]' <<<"$back")
  jq -c '{ci_failed: map(select(.ci_failures | length > 0) | .pr), conflicts: map(select(.conflict) | .pr)}' <<<"$back"
}

# Items In review whose PRs only the owner can merge: every PR has an exclusion, and nothing left
# for a lane to do. Being from a fork or having over 100 files never changes, so those don't hold
# a park up. From GATE_CARS; prints [{item, prs: [PR], cars: [{pr, why: [REASON]}]}].
JQ_EXCLUDED='[[.[] | select(.item != null)] | group_by(.item)[]
  | select(all(.[]; .exclusions != []
      and (.reasons - .exclusions - ["from a fork", "too many files to check (over 100)"]) == []))
  | {item: .[0].item, prs: map(.pr), cars: map({pr, why: .reasons})}]'

# Park each of those items once for the owner: Needs you, a comment, and the event the desk
# pushes. Prints the PRs parked as a JSON list. When an item's status can't be set, train next
# waits PARK_RETRY seconds before it asks for another try.
PARK_RETRY=1800
park_excluded() { # owner/repo
  local group text set parked="[]" failed=false f rc
  f="$(repo_dir "$1")/park-failed"
  while IFS= read -r group; do
    [ -n "$group" ] || continue
    # Reasons hold file names: in backticks, with none inside, an @name in one notifies nobody.
    text="$(jq -r '(.prs | length > 1) as $many
      | "Train exclusion: \(.prs | join(", ")) \(if $many then "need" else "needs" end) the owner'"'"'s merge\n\n"
      + "This repo'"'"'s exclusions keep \(if $many then "them" else "it" end) off every train:\n"
      + ([.cars[] | .pr as $pr | .why[] | "- \(if $many then "\($pr): " else "" end)`\(gsub("`"; "?"))`"] | join("\n"))
      + "\n\nReview and merge \(if $many then "them yourself, or close them" else "it yourself, or close it" end)."' <<<"$group")"
    # It can fail after it has set the status, and says whether it has.
    rc=0
    set="$(train_status --reason exclusion "$(jq -r .item <<<"$group")" needs-you --comment "$text")" || rc=$?
    stop_if_interrupted "$rc"
    if [ "$set" = true ]; then
      parked="$(jq -c --argjson g "$group" '. + $g.prs' <<<"$parked")"
    else
      failed=true
      printf "hopper: couldn't park %s; set it to Needs you by hand.\n" "$(jq -r .item <<<"$group")" >&2
    fi
  done < <(jq -c "$JQ_EXCLUDED | .[]" <<<"$GATE_CARS")
  if [ "$failed" = true ]; then
    now | publish "$f" || true
  else
    rm -f "$f"
  fi
  printf '%s\n' "$parked"
}

# Did a park of REPO fail less than PARK_RETRY seconds ago?
park_failed_lately() { # owner/repo
  local t
  t="$(cat "$(repo_dir "$1")/park-failed" 2>/dev/null)" || return 1
  [[ "$t" =~ ^[0-9]+$ ]] && [ $(($(now) - t)) -lt "$PARK_RETRY" ]
}

# After a revert: issue cars go back to Todo for a new PR; PR cars (their PR is merged and
# reverted) are Done, and Dependabot or the owner makes a new one.
# WHAT-HAPPENED is for a merge-only train: one or more sentences that start after "Train ID".
# 1: the car didn't go back, for example as another command held the lane lock for too long. What fails
# after the Status is written doesn't count: to do it again could take the item from a lane.
# CAR_REOPENED is true when a try has reopened the issue and got no further: set it from what is known,
# and read it after a failure. See train_status.
CAR_REOPENED=false
revert_car() { # owner/repo TRAIN CAR-JSON NOTIFY [WHAT-HAPPENED]
  local train="$2" car="$3" item kind text set rc=0 to="done" name=Done args=()
  item="$(jq -r .item <<<"$car")"
  kind="$(jq -r .kind <<<"$car")"
  text="Train revert: $train
Train $train failed its post-deploy checks and was rolled back and reverted. The failure may
not be this car's fault. $(jq -r .pr <<<"$car") is merged and reverted, so it can't be reused"
  [ -z "${5:-}" ] || text="Train revert: $train
Train $train $5 $(jq -r .pr <<<"$car") is merged, so it can't be reused"
  if [ "$kind" = issue ]; then
    text="$text: bring the change back on a new branch from the default branch and open a new PR."
    # A lane can have it again already, after a try that was cut off, or when someone did this by hand.
    args=(--keep-taken) to=todo name=Todo
    [ "$CAR_REOPENED" != true ] || args+=(--reopened)
  else
    text="$text. Dependabot or the owner makes a new PR."
  fi
  set="$(train_status ${args[@]+"${args[@]}"} "$item" "$to" --comment "$text")" || rc=$?
  stop_if_interrupted "$rc"
  case "$set" in
    *true) return 0 ;;
    reopened*) CAR_REOPENED=true ;;
  esac
  printf "hopper: couldn't set %s to %s; hopper train depart %s tries again.\n" "$item" "$name" "$1" >&2
  return 1
}

# Note in TRAIN's state that car NUMBER is back in its lane.
mark_returned() { # owner/repo TRAIN NUMBER
  state_edit "$1" "$2" '.returned = ((.returned // []) + [$n] | unique)
    | .unreturned = [(.unreturned // [])[] | select(.number != $n)]' --argjson n "$3"
}

# Is LINE one of the lines of LIST?
in_lines() { # LIST LINE
  case $'\n'"$1"$'\n' in *$'\n'"$2"$'\n'*) return 0 ;; esac
  return 1
}

# revert_car, and a note of it in the train's state: .returned has the numbers of the cars that went
# back, .unreturned the ones still owed, as {number, told, reopened}: told is WHAT-HAPPENED, and
# reopened is CAR_REOPENED.
# A car's item also counts as reopened when it is in LEFT_REOPENED, which return_left_cars sets.
return_car() { # owner/repo TRAIN CAR-JSON NOTIFY [WHAT-HAPPENED]
  local n
  n="$(jq .number <<<"$3")"
  CAR_REOPENED="$(state_read "$1" "$2" | jq --argjson n "$n" 'any((.unreturned // [])[]; .number == $n and .reopened == true)')"
  ! in_lines "$LEFT_REOPENED" "$(lower "$(jq -r .item <<<"$3")")" || CAR_REOPENED=true
  if revert_car "$@"; then
    mark_returned "$1" "$2" "$n"
  else
    state_edit "$1" "$2" '.unreturned = [(.unreturned // [])[] | select(.number != $n)] + [{number: $n, told: $t, reopened: $r}]' \
      --argjson n "$n" --arg t "${5:-}" --argjson r "$CAR_REOPENED"
  fi
}

# After a revert or a finish that left cars owed: .return_tries is {n, at}, the tries of
# return_left_cars that failed, and when the last try of any kind did.
RETURN_TRIES=3
RETURN_RETRY=120
note_left_cars() { # owner/repo TRAIN
  state_edit "$1" "$2" 'if (.unreturned // []) == [] then . else .return_tries = {n: (.return_tries.n // 0), at: $now} end' \
    --argjson now "$(now)"
}

# A train that ships an item ends what older trains owe for it: a later try would reopen it. CARS-JSON is
# what TRAIN ships.
drop_shipped_left_cars() { # owner/repo TRAIN CARS-JSON
  local id rest
  while read -r id rest; do
    [ -n "$id" ] && [ "$id" != "$2" ] || continue
    state_edit "$1" "$id" '([$shipped[].item | ascii_downcase]) as $items
      | [.cars[] | select(.item | ascii_downcase | IN($items[])) | .number] as $n
      | .unreturned |= map(select(.number | IN($n[]) | not))
      | if .unreturned == [] then del(.return_tries) | (if .cars_returned == false then .cars_returned = true else . end)
        else . end' --argjson shipped "$3"
    refresh_report "$1" "$id"
  done < <(trains_with_left_cars "$1")
}

# The trains of REPO that still owe cars to their lanes, oldest first: "ID TRIES AT" lines.
trains_with_left_cars() { # owner/repo
  local id
  for id in $(train_ids "$1"); do
    state_read "$1" "$id" 2>/dev/null | jq -r --arg id "$id" 'select((.unreturned // []) != [])
      | "\($id) \(.return_tries.n // 0) \(.return_tries.at // 0)"' 2>/dev/null
  done
}

# Send back the cars that earlier tries couldn't. Only items change: nothing is deployed, rolled back or
# merged. Sets LEFT_DONE and LEFT_OWED to what went back and what didn't, as text; both are empty when
# nothing was owed.
# An item owed by more than one train goes back once (#224): when it went back for one train, the
# others mark it returned, and when its try failed, the others don't try it again in this run. Its
# reopened flag counts for every train: LEFT_REOPENED has the items, lowercased, that any owing train
# reopened.
LEFT_DONE=""
LEFT_OWED=""
LEFT_REOPENED=""
return_left_cars() { # owner/repo
  local repo="$1" id rest st notify car n told item back="" tried=""
  LEFT_DONE="" LEFT_OWED="" LEFT_REOPENED=""
  while read -r id rest; do
    [ -n "$id" ] || continue
    LEFT_REOPENED="$LEFT_REOPENED$(state_read "$repo" "$id" | jq -r '[.unreturned[] | select(.reopened == true) | .number] as $n
      | .cars[] | select(.number | IN($n[])) | .item | ascii_downcase' 2>/dev/null)
"
  done < <(trains_with_left_cars "$repo")
  while read -r id rest; do
    [ -n "$id" ] || continue
    st="$(state_read "$repo" "$id")" || continue
    notify="$(jq -r '.settings.notify.push != false' <<<"$st")"
    while IFS= read -r n; do
      car="$(jq -c --argjson n "$n" 'first(.cars[] | select(.number == $n))' <<<"$st")"
      told="$(jq -r --argjson n "$n" '.unreturned[] | select(.number == $n) | .told' <<<"$st")"
      item="$(lower "$(jq -r .item <<<"$car")")"
      if in_lines "$back" "$item"; then
        mark_returned "$repo" "$id" "$n"
      elif ! in_lines "$tried" "$item"; then
        return_car "$repo" "$id" "$car" "$notify" "$told"
      fi
      if state_read "$repo" "$id" | jq -e --argjson n "$n" 'any(.unreturned[]; .number == $n)' >/dev/null; then
        LEFT_OWED="${LEFT_OWED:+$LEFT_OWED, }$(jq -r .item <<<"$car") (train $id)"
        in_lines "$tried" "$item" || tried="$tried$item"$'\n'
      else
        LEFT_DONE="${LEFT_DONE:+$LEFT_DONE, }$(jq -r .item <<<"$car") (train $id)"
        in_lines "$back" "$item" || back="$back$item"$'\n'
      fi
    done < <(jq '.unreturned[].number' <<<"$st")
    state_edit "$repo" "$id" 'if .unreturned == [] then del(.return_tries) | (if .cars_returned == false then .cars_returned = true else . end)
      else .return_tries = {n: ((.return_tries.n // 0) + 1), at: $now} end' --argjson now "$(now)"
    refresh_report "$repo" "$id"
  done < <(trains_with_left_cars "$repo")
  LEFT_REOPENED=""
}

# ---- the release folder ---------------------------------------------------------------------
# <checkout>-train: a clone of the repo's main checkout, with its own .git folder. Trains are
# built there, and the conductor session runs there so rex-pair's audit of the train reads the
# release branch. Not a worktree: that keeps its git data in the main checkout, where a reviewer
# that may only read its own folder can't see it (#28).

# The real path of DIR's common git dir, or fails.
common_dir() { # DIR
  local c
  c="$(git -C "$1" rev-parse --git-common-dir 2>/dev/null)" && [ -n "$c" ] || return 1
  (cd "$1" && cd -P "$c" 2>/dev/null && pwd -P)
}

# Why REPO's trains can't be built beside CHECKOUT, or nothing: a repo has one release folder,
# the one its newest train was built in, for as long as that folder exists.
release_folder_problem() { # owner/repo CHECKOUT
  local id w last="" old=""
  for id in $(train_ids "$1"); do
    w="$(state_read "$1" "$id" | jq -r '.worktree // empty' 2>/dev/null)" || w=""
    [ -z "$w" ] || { last="$id" old="$w"; }
  done
  [ -n "$old" ] && [ -d "$old" ] || return 0
  old="$(cd -P "$old" && pwd -P)" || return 0
  [ ! "$old" -ef "$2-train" ] || return 0 # the same folder, even through a symlink
  printf "%s's last train, %s, was built in %s, but this would build in %s. Set checkout.%s=%s in %s, or rename the old folder to change it for good." \
    "$1" "$last" "$old" "$2-train" "$1" "${old%-train}" "$(config_file)"
}

# Clone CHECKOUT's origin into DEST (which must not exist), with its own copy of every object.
# The checkout's local git settings that a worktree would share come along. On failure
# CLONE_ERROR is git's first error line.
CLONE_ERROR=""
clone_release() { # CHECKOUT DEST [GIT-CLONE-OPTION...]
  local co="$1" dest="$2" url common f entry fetch_env=() conf=(-c hopper.releaseFolder=true)
  shift 2
  CLONE_ERROR="$co has no origin"
  url="$(git -C "$co" config --get remote.origin.url 2>/dev/null)" && [ -n "$url" ] || return 1
  # Each entry is "key<newline>value"; a key alone means true.
  while IFS= read -r -d '' entry; do
    case "$entry" in
      *$'\n'*) conf+=(-c "${entry%%$'\n'*}=${entry#*$'\n'}") ;;
      *) conf+=(-c "$entry=true") ;;
    esac
  done < <(git -C "$co" config --local --includes -z --get-regexp \
    '^(url\..*\.(insteadof|pushinsteadof)|remote\.origin\.pushurl|core\.(sshcommand|excludesfile|attributesfile|autocrlf|eol)|user\.(name|email|signingkey)|commit\.gpgsign|gpg\.format)$' 2>/dev/null)
  no_prompt_env "$co"
  conf+=(--origin origin) # whatever clone.defaultRemoteName says
  # Borrowing the checkout's objects only saves time. When it lacks some (a partial clone), that
  # fails, and a plain clone works.
  if ! (export "${fetch_env[@]}" && in_train_env "$TRAIN_GIT" clone -q --reference-if-able "$co" --dissociate \
    "${conf[@]}" "$@" -- "$url" "$dest") >/dev/null 2>&1 &&
    ! { rm -rf "$dest" && CLONE_ERROR="$(export "${fetch_env[@]}" && in_train_env "$TRAIN_GIT" clone -q \
      "${conf[@]}" "$@" -- "$url" "$dest" 2>&1 >/dev/null)"; }; then
    CLONE_ERROR="$(grep -E '^(fatal|error):' <<<"$CLONE_ERROR" | head -n 1)"
    return 1
  fi
  CLONE_ERROR="couldn't copy $co's ignore rules"
  common="$(common_dir "$co")" || return 1
  for f in exclude attributes; do
    [ -f "$common/info/$f" ] || continue
    mkdir -p "$dest/.git/info" && cp "$common/info/$f" "$dest/.git/info/$f" || return 1
  done
}

# Make the release folder WT from CHECKOUT. It is built in a temp folder first, so a failure
# leaves nothing half made.
new_release_folder() { # CHECKOUT WT
  local tmp def
  tmp="$(mktemp -d "$2.XXXXXX")" || die "can't make a temp folder beside $2."
  if ! clone_release "$1" "$tmp/clone"; then
    rm -rf "$tmp"
    die "git couldn't clone the release folder $2: ${CLONE_ERROR:-no reason given}"
  fi
  if ! def="$(default_branch "$tmp/clone")" ||
    ! train_git "$tmp/clone" switch -q --detach "origin/$def" >/dev/null 2>&1 ||
    [ -e "$2" ] || ! mv "$tmp/clone" "$2"; then
    rm -rf "$tmp"
    die "couldn't put the new release folder at $2; try again."
  fi
  rmdir "$tmp" 2>/dev/null || true
}

# Turn the clean worktree WT of CHECKOUT (from before #28) into a clone, in place: sessions are
# open in the folder, and its ignored files (local config, installed packages) must stay. Only
# .git is replaced, and only once the clone is known to see the folder as clean.
migrate_release_folder() { # CHECKOUT WT
  local co="$1" wt="$2" tmp def="" h="" dirty
  local git_dir
  git_dir="$(git -C "$wt" rev-parse --absolute-git-dir 2>/dev/null)" || die "git can't read $wt; move it away."
  [ ! -e "$git_dir/modules" ] ||
    die "the release folder $wt is a worktree with submodules, which hopper can't turn into a clone; remove it with git worktree remove."
  tmp="$(mktemp -d "$wt.XXXXXX")" || die "can't make a temp folder beside $wt."
  if ! clone_release "$co" "$tmp/clone" --no-checkout; then
    rm -rf "$tmp"
    die "git couldn't clone the release folder $wt: ${CLONE_ERROR:-no reason given}"
  fi
  # The folder's files become exactly commit H, then the clone's index does.
  if ! def="$(default_branch "$tmp/clone")" ||
    ! h="$(git -C "$tmp/clone" rev-parse -q --verify "refs/remotes/origin/$def^{commit}")" ||
    ! git_origin "$co" fetch -q origin "$def" >/dev/null 2>&1; then
    rm -rf "$tmp"
    die "couldn't fetch $def to turn the worktree $wt into a clone; it is still a worktree. Try again."
  fi
  # Never over an ignored file: git would replace it without a word when H has that path.
  if ! train_git "$wt" switch -q --no-overwrite-ignore --detach "$h" >/dev/null 2>&1; then
    rm -rf "$tmp"
    die "couldn't move the release folder $wt to origin/$def; nothing in it changed. If git switch --no-overwrite-ignore --detach ${h:0:12} there names an ignored file, move that file away, then try again."
  fi
  if ! train_git "$tmp/clone" update-ref --no-deref HEAD "$h" >/dev/null 2>&1 ||
    ! train_git "$tmp/clone" read-tree "$h" >/dev/null 2>&1 ||
    ! dirty="$(in_train_env "$TRAIN_GIT" --git-dir="$tmp/clone/.git" --work-tree="$wt" status --porcelain 2>/dev/null)"; then
    rm -rf "$tmp"
    die "couldn't turn the worktree $wt into a clone; it is still a worktree. Try again."
  fi
  if [ -n "$dirty" ]; then
    rm -rf "$tmp"
    die "the release folder $wt would have uncommitted changes as a clone ($(head -n 3 <<<"$dirty" | cut -c4- | paste -sd, - | sed 's/,/, /g')); clean it first."
  fi
  # The old .git file goes into an empty stand-in, for git to remove with its registration.
  if ! mkdir "$tmp/old" || ! mv "$wt/.git" "$tmp/old/.git"; then
    rm -rf "$tmp"
    die "couldn't move $wt/.git; it is still a worktree."
  fi
  if ! mv "$tmp/clone/.git" "$wt/.git"; then
    mv "$tmp/old/.git" "$wt/.git" || die "couldn't put $wt/.git back; it is in $tmp/old."
    rm -rf "$tmp"
    die "couldn't move the clone into $wt; it is still a worktree."
  fi
  printf 'gitdir: %s\n' "$git_dir" >"$tmp/old/.git" # absolute: a relative one is wrong here
  git -C "$co" worktree repair "$tmp/old" >/dev/null 2>&1 || true
  git -C "$co" worktree remove --force "$tmp/old" >/dev/null 2>&1 ||
    printf 'hopper: %s is a clone now, but git could not remove its old worktree entry; delete the folder %s by hand.\n' "$wt" "$git_dir" >&2
  rm -rf "$tmp"
  printf 'hopper: the release folder %s is a clone now, not a worktree.\n' "$wt" >&2
}

# 0 when WT is a whole repo of its own: nothing borrowed, nothing missing.
release_folder_ok() { # WT
  [ "$(common_dir "$1")" = "$(cd -P "$1" && pwd -P)/.git" ] &&
    [ ! -e "$1/.git/objects/info/alternates" ] &&
    train_git "$1" status --porcelain >/dev/null 2>&1 &&
    train_git "$1" fsck --connectivity-only --no-dangling >/dev/null 2>&1
}

release_folder_clean() { # WT
  local out
  out="$(train_git "$1" status --porcelain 2>/dev/null)" || die "git can't read the release folder $1; move it away."
  [ -z "$out" ] || die "the release folder $1 has uncommitted changes; clean it first."
}

# REPO's release folder beside CHECKOUT: made if needed, else reused when clean. Prints its path.
release_folder() { # owner/repo CHECKOUT
  local co="$2" wt="$2-train" why open aside
  why="$(release_folder_problem "$1" "$co")"
  [ -z "$why" ] || die "$why"
  open="$(open_train "$1")"
  if [ ! -e "$wt" ]; then
    new_release_folder "$co" "$wt"
  elif [ -f "$wt/.git" ]; then
    why="$(common_dir "$wt")" && [ "$why" = "$(common_dir "$co")" ] ||
      die "$wt exists and isn't a worktree of $co; move it away."
    release_folder_clean "$wt"
    # An open train's release branch and review are in there: the next one gets the clone.
    [ -n "$open" ] || migrate_release_folder "$co" "$wt"
  elif [ -d "$wt/.git" ]; then
    [ "$(git config --file "$wt/.git/config" --get hopper.releaseFolder 2>/dev/null)" = true ] ||
      die "$wt exists and isn't a release folder that hopper made; move it away."
    if release_folder_ok "$wt"; then
      release_folder_clean "$wt"
    else
      [ -z "$open" ] ||
        die "the release folder $wt is broken, and train $open is open in it; abandon it first (hopper train abandon $1 $open)."
      # Kept, not deleted: a broken repo can't show that it had nothing to lose.
      aside="$wt.broken-$(date +%Y%m%d%H%M%S)"
      if [ -e "$aside" ] || ! mv "$wt" "$aside"; then
        die "couldn't move the broken release folder $wt away; do it by hand."
      fi
      printf 'hopper: the release folder %s was broken; it is now %s. Reopen any session that was in it.\n' "$wt" "$aside" >&2
      new_release_folder "$co" "$wt"
    fi
  else
    die "$wt exists and isn't a git checkout; move it away."
  fi
  printf '%s\n' "$wt"
}

cmd_train_worktree() {
  local repo=""
  while [ $# -gt 0 ]; do
    case "$1" in
      -*) usage_error "unknown option for train worktree: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train worktree takes one owner/repo."
        repo="$1"
        shift
        ;;
    esac
  done
  repo_or_current worktree "$repo"
  look_for_checkout "$REPO_ARG"
  case $? in
    0) ;;
    1) die "no local checkout of $REPO_ARG; clone it first." ;;
    *) exit 1 ;; # it said why
  esac
  release_folder "$REPO_ARG" "$CHECKOUT" || exit
}

# ---- CI -----------------------------------------------------------------------------------

# "green", "pending" or "failed: <why>" for a PR state (gh_pull_state) and required checks.
ci_state() { # PULL-STATE-JSON REQUIRED-JSON
  jq -r --argjson req "$2" '
    def bad: ["FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"];
    [.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[]?
      | if .__typename == "CheckRun"
        then {name, r: (if (.status // "COMPLETED") != "COMPLETED" then "PENDING" else (.conclusion // "PENDING") end)}
        else {name: .context, r: (.state // "PENDING")} end] as $cx
    | ([$cx[] | select(.r as $x | bad | index($x)) | "\(.name) \(.r | ascii_downcase)"]) as $failed
    | if ($failed | length) > 0 then "failed: \($failed | join(", "))"
      elif all($req[]; . as $n | [$cx[] | select(.name == $n)] | length > 0 and all(.[]; .r == "SUCCESS")) then "green"
      elif any($req[]; . as $n | [$cx[] | select(.name == $n)] | length > 0 and any(.[]; .r == "SKIPPED" or .r == "NEUTRAL" or .r == "STALE"))
      then "failed: a required check was skipped"
      else "pending" end' <<<"$1"
}

# Wait until PR's required checks are green: 0 green, 1 failed or timed out (WHY_FAILED).
wait_ci() { # owner/repo PR REQUIRED-JSON TIMEOUT-MINUTES HEAD
  local st s
  WHY_FAILED=""
  wait_start
  while :; do
    s="$(gh_pull_state "$1" "$2")" || s=""
    if [ -n "$s" ]; then
      if [ -n "$5" ] && [ "$(jq -r .headRefOid <<<"$s")" != "$5" ]; then
        WHY_FAILED="the PR's head moved"
        return 1
      fi
      st="$(ci_state "$s" "$3")"
      case "$st" in
        green) return 0 ;;
        failed:*)
          WHY_FAILED="CI ${st#failed: }"
          return 1
          ;;
      esac
    fi
    if [ "$WAITED" -ge $(($4 * 60)) ]; then
      WHY_FAILED="CI didn't finish within $4 minutes"
      return 1
    fi
    if [ -n "$s" ]; then wait_tick; else wait_tick unread; fi
  done
}

# ---- deploy and verify ------------------------------------------------------------------

# The status code a URL answers with, or 000 when there was no whole answer. curl prints 000
# itself then, and also fails.
http_code() { # URL
  local code
  code="$(curl -sS -o /dev/null -w '%{http_code}' --max-time 20 "$1" 2>/dev/null)" || code=000
  printf '%s' "${code:-000}"
}

# http_code, trying again for MINUTES while there is no answer at all.
http_code_wait() { # URL MINUTES
  local code
  wait_start
  while :; do
    code="$(http_code "$1")"
    [ "$code" = 000 ] && [ "$WAITED" -lt $(($2 * 60)) ] || break
    wait_tick unread
  done
  printf '%s' "$code"
}

# Read the version URL once: 0 when it shows SHA (whole, or its first 7 characters).
# VERSION_BODY is the answer, empty when there was none.
VERSION_BODY=""
probe_version() { # URL SHA
  VERSION_BODY="$(curl -fsS --max-time 20 "$1" 2>/dev/null)" || VERSION_BODY=""
  case "$VERSION_BODY" in *"$2"* | *"${2:0:7}"*) return 0 ;; esac
  return 1
}

# The pause after a version URL poll: longer each time when there was no answer.
version_tick() { if [ -n "$VERSION_BODY" ]; then wait_tick; else wait_tick unread; fi; }

# Poll the version URL until it shows SHA.
wait_version() { # URL SHA TIMEOUT-MINUTES
  wait_start
  while :; do
    ! probe_version "$1" "$2" || return 0
    [ "$WAITED" -lt $(($3 * 60)) ] || return 1
    version_tick
  done
}

# Like probe_version, but a newer commit of the default branch that contains SHA counts too:
# someone may have merged by hand since. Sets LIVE_SHA to the commit that is live. Not for a
# rollback: the train being rolled back contains the commit before it. LIVE_SEEN is the last
# answer already looked at.
LIVE_SHA=""
LIVE_SEEN=""
probe_live() { # URL SHA DEFAULT DIR
  local word c
  LIVE_SHA=""
  if probe_version "$1" "$2"; then
    LIVE_SHA="$2"
    return 0
  fi
  [ -n "$VERSION_BODY" ] && [ "$VERSION_BODY" != "$LIVE_SEEN" ] || return 1
  ! fetch_origin "$4" "$DLOG" || LIVE_SEEN="$VERSION_BODY"
  while IFS= read -r word; do
    c="$(git -C "$4" rev-parse -q --verify "$word^{commit}" 2>/dev/null)" || continue
    if git -C "$4" merge-base --is-ancestor "$2" "$c" 2>/dev/null &&
      git -C "$4" merge-base --is-ancestor "$c" "refs/remotes/origin/$3" 2>/dev/null; then
      LIVE_SHA="$c"
      return 0
    fi
  done < <(printf '%s\n' "$VERSION_BODY" | grep -oE '[0-9a-f]{7,40}' | head -n 50)
  return 1
}

# Is production off SHA? 0 when it answers and shows neither SHA nor a newer commit that contains
# it; 1 when it shows one; 2 when that can't be known after TRIES (4): no answer, or no fetch to
# look the answer up in.
off_commit() { # URL SHA DEFAULT DIR [TRIES]
  local i tries="${5:-4}"
  for ((i = 1; i <= tries; i++)); do
    LIVE_SEEN=""
    ! probe_live "$1" "$2" "$3" "$4" || return 1
    [ -z "$VERSION_BODY" ] || [ "$LIVE_SEEN" != "$VERSION_BODY" ] || return 0
    [ "$i" -eq "$tries" ] || sleep $((POLL_SECONDS * i))
  done
  return 2
}

wait_live() { # URL SHA TIMEOUT-MINUTES DEFAULT DIR
  LIVE_SEEN=""
  wait_start
  while :; do
    ! probe_live "$1" "$2" "$4" "$5" || return 0
    [ "$WAITED" -lt $(($3 * 60)) ] || return 1
    version_tick
  done
}

# What a failed deploy leaves behind for deploy_retry: DEPLOY_OVER is true when it certainly failed
# (other workflows may still be running), FAILED_RUN is the on-merge run that failed, and SETTLE_LAST is the
# newest workflow run settle_deploy saw.
DEPLOY_OVER=false
FAILED_RUN=""
SETTLE_LAST=0

# jq: the red checks of run $run, by name.
JQ_RED_OF_RUN='[branch_checks[] | select(.state == "red" and .run == $run) | .name] | unique'

# What became of the re-runs that the train's state has for SHA and no result yet. More than one
# attempt means the failed jobs were re-run, also when the answer to that got lost (pending). A
# refused one isn't looked at: someone else may have re-run it. When the names of the checks that failed
# again can't be read, the result waits for the next look, except in MODE look, which is the last.
settle_reruns() { # owner/repo ID SHA rerun|look
  local run r cx again
  while IFS= read -r run; do
    r="$(gh_run "$1" "$run" 2>>"$DLOG")" || continue
    [ "$(jq -r '.run_attempt // 1' <<<"$r")" -gt 1 ] || continue
    again='[]'
    if [ "$(jq -r '.status == "completed" and .conclusion != "success"' <<<"$r")" = true ]; then
      if ! cx="$(gh_commit_checks "$1" "$3" 2>>"$DLOG")" ||
        ! again="$(jq -c --argjson run "$run" "$JQ_BRANCH_CHECKS$JQ_RED_OF_RUN" <<<"$cx" 2>>"$DLOG")" || [ -z "$again" ]; then
        [ "$4" = look ] || continue
        again='[]'
      fi
    fi
    state_edit "$1" "$2" '.ci_reruns |= map(if .sha == $sha and .run == $r.id and (.started or .pending) then .started = true | .pending = false
        | (if $r.status == "completed" then .result = $r.conclusion | .failed_again = $again else . end) else . end)' \
      --arg sha "$3" --argjson r "$r" --argjson again "$again"
  done < <(state_read "$1" "$2" | jq -r --arg sha "$3" '(.ci_reruns // [])[] | select(.sha == $sha and (.started or .pending) and .result == null) | .run')
}

# YAML's double-quoted text may go on after a backslash at the end of a line.
join_escaped_lines() {
  awk '{ sub(/\r$/, "") } on { sub(/^[ \t]+/, "") } { on = sub(/\\$/, ""); printf "%s%s", $0, (on ? "" : "\n") }'
}

# Could CI that finishes start the on-merge deploy (workflow_run)? A re-run could then deploy the train
# again after its rollback. GitHub goes by the workflow's file on the default branch, and a revert
# puts the file from before the train back, so both must be free of the word, even in a comment.
# 0 as well when a file can't be read or may spell the word with an escape. A word that an escaped
# line break splits is put together first, as YAML does.
ci_starts_deploy() { # owner/repo ID
  local st wf ref text
  st="$(state_read "$1" "$2")" || return 0
  wf="$(jq -r '.settings.deploy.on_merge // empty' <<<"$st")"
  for ref in "" "$(jq -r '.base // "unknown"' <<<"$st")"; do
    if ! text="$(gh_workflow_file "$1" "$wf" "$ref" 2>>"$DLOG")" || [ -z "$text" ] || grep -q '\\[xuU]' <<<"$text"; then
      printf "hopper: couldn't tell from %s (%s) whether workflow_run starts it, so no CI is re-run now\n" "$wf" "${ref:-default branch}" >>"$DLOG"
      return 0
    fi
    if join_escaped_lines <<<"$text" | grep -c workflow_run >/dev/null; then
      printf 'hopper: %s (%s) mentions workflow_run, so no CI is re-run\n' "$wf" "${ref:-default branch}" >>"$DLOG"
      return 0
    fi
  done
  return 1
}

# May CI be asked to re-run for this workflow and commit? One request, whichever run it was for. One
# whose answer is still unknown (pending) counts; only those that GitHub refused, up to 3 in all, may
# be followed by another.
may_rerun() { # owner/repo ID SHA WORKFLOW
  state_read "$1" "$2" | jq -e --arg sha "$3" --arg wf "$4" '[(.ci_reruns // [])[] | select(.sha == $sha and .workflow == $wf)]
    | all(.[]; (.started or .pending) | not) and (map(.refused) | add // 0) < 3' >/dev/null
}

# Is there time for a request to re-run CI? One that is cut off stays pending for good.
time_to_ask() { [ "$(gh_left)" -ge 15 ]; }

# Does the train's state have a request for this workflow and commit that GitHub didn't refuse?
rerun_noted() { # owner/repo ID SHA WORKFLOW
  state_read "$1" "$2" | jq -e --arg sha "$3" --arg wf "$4" 'any((.ci_reruns // [])[];
    .sha == $sha and .workflow == $wf and (.started or .pending))' >/dev/null
}

# While a deploy waits for SHA's CI: re-run the failed jobs of a required run that failed, once for
# each workflow and commit, and keep it in the train's state for the report. Never a run of a
# workflow that deploys. MODE look only notes what became of earlier re-runs. Call it in a subshell
# (gh_within): a state that can't be written ends it, before anything is re-run.
rerun_failed_ci() { # owner/repo ID SHA rerun|look
  local repo="$1" id="$2" sha="$3" st cx run r wf checks answer claim
  # jq: edit the entry of this run, and no other run of the same workflow.
  local this='.ci_reruns |= map(if .sha == $sha and .workflow == $wf and .run == $run then '
  settle_reruns "$repo" "$id" "$sha" "$4"
  [ "$4" = rerun ] || return 0
  cx="$(gh_commit_checks "$repo" "$sha" 2>>"$DLOG")" || return 0
  st="$(state_read "$repo" "$id")"
  while IFS= read -r run; do
    r="$(gh_run "$repo" "$run" 2>>"$DLOG")" || continue
    # GitHub re-runs only a finished run; one with more attempts was re-run already.
    [ "$(jq -r '"\(.status) \(.run_attempt // 1)"' <<<"$r")" = "completed 1" ] || continue
    wf="$(jq -r '(.path // "") | split("@")[0] | split("/") | last // empty' <<<"$r")"
    [ -n "$wf" ] || continue
    ! jq -e --arg wf "$wf" '.settings.deploy | [.on_merge, (.command // [])[], (.rollback // [])[]]
      | any(.[]; . != null and (split("/") | last) == $wf)' <<<"$st" >/dev/null || continue
    may_rerun "$repo" "$id" "$sha" "$wf" || continue
    checks="$(jq -c --argjson run "$run" "$JQ_BRANCH_CHECKS$JQ_RED_OF_RUN" <<<"$cx")" || continue
    ! ci_starts_deploy "$repo" "$id" || return 0
    time_to_ask || return 0
    # The train lock keeps out another depart, but not what a killed one left running, which may have
    # come this far too: only the one that makes this file asks. It stays, unless GitHub refused.
    claim="$(runs_dir "$repo")/$id/rerun.$sha.$wf"
    if ! (set -C && : >"$claim") 2>>"$DLOG"; then
      [ ! -e "$claim" ] || rerun_noted "$repo" "$id" "$sha" "$wf" ||
        printf "hopper: CI of %s (%s) isn't re-run: another depart is asking for it now, or was cut off before it noted that, so it isn't known whether it asked (%s)\n" \
          "$sha" "$wf" "$claim" >>"$DLOG"
      continue
    fi
    if ! may_rerun "$repo" "$id" "$sha" "$wf"; then # the other one was refused meanwhile
      rm -f "$claim"
      continue
    fi
    # Noted first: without a record, no re-run. Nor when the wait for the state's lock took the time.
    (state_edit_if time_to_ask "$repo" "$id" '(.ci_reruns // []) as $all
      | ([$all[] | select(.sha == $e.sha and .workflow == $e.workflow and .run == $e.run) | .refused] | add // 0) as $refused
      | .ci_reruns = [$all[] | select((.sha == $e.sha and .workflow == $e.workflow and .run == $e.run) | not)]
          + [$e + {refused: $refused}]' \
      --argjson e "$(jq -c --arg sha "$sha" --arg wf "$wf" --argjson c "$checks" --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
        '{sha: $sha, workflow: $wf, run: .id, url: .html_url, checks: $c, at: $t, started: false, pending: true}' <<<"$r")") || {
        rm -f "$claim"
        return 1
      }
    answer="$(gh_ask_rerun "$repo" "$run" 2>>"$DLOG")"
    printf 'hopper: asked to re-run the failed jobs of run %s (%s) on %s: %s\n' "$run" "$wf" "$sha" "$answer" >>"$DLOG"
    case "$answer" in
      accepted)
        state_edit "$repo" "$id" "$this"'.started = true | .pending = false else . end)' \
          --arg sha "$sha" --arg wf "$wf" --argjson run "$run"
        say "CI failed on ${sha:0:7} ($(jq -r 'join(", ")' <<<"$checks")) while its deploy waits; re-running the failed jobs of $wf once"
        ;;
      refused)
        state_edit "$repo" "$id" "$this"'.refused += 1 | .pending = false else . end)' \
          --arg sha "$sha" --arg wf "$wf" --argjson run "$run"
        rm -f "$claim"
        ;;
    esac
  done < <(jq -r --argjson req "$(train_ci "$st" | jq -c .required)" "$JQ_BRANCH_CHECKS"'
    [branch_checks[] | select(.state == "red" and .actions and .run > 0 and (.name as $n | $req | index($n) != null)) | .run]
    | unique[]' <<<"$cx" 2>>"$DLOG")
}

# Wait for the on-merge deploy workflow's run of SHA to succeed. With a train ID, failed CI on SHA is
# re-run once meanwhile (deploy.rerun_failed_ci).
wait_workflow() { # owner/repo WORKFLOW SHA TIMEOUT-MINUTES [ID]
  local rc=0
  watch_workflow "$@" || rc=$?
  [ -z "${5:-}" ] || gh_within 60 rerun_failed_ci "$1" "$5" "$3" look || true
  return "$rc"
}

# How long depart waits for a cancelled deploy run to stop. GitHub ends a job that ignores the cancel
# after 5 minutes.
CANCEL_WAIT_SECONDS=360

# jq: from the list of a workflow's runs of one commit, whether the cancelled runs $ids (all runs, when
# there is none) are over: "running", "yes" (all cancelled) or "finished CONCLUSION". An empty list or a
# missing run proves nothing, so that is "running" too.
# shellcheck disable=SC2016 # jq's variables, not the shell's
JQ_CANCELLED_RUNS='def cancelled_runs($ids):
  if length == 0 or any(.[]; .status != "completed") or ($ids - map(.databaseId)) != [] then "running"
  else [.[] | select($ids == [] or (.databaseId as $i | $ids | index($i) != null)) | .conclusion | select(. != "cancelled")]
    | if . == [] then "yes" else "finished \(.[0])" end end;'

# What depart asks GitHub to cancel, as {known, before, runs, left, accepted, ci}: whether the deploy
# runs are known, those that an earlier depart asked for before it was killed, those to wait for, those of
# them still to ask for, whether GitHub accepted a request for one, and the CI re-runs still to ask for.
CANCEL_ASKED=""

# The IDs of the deploy runs that were cancelled, by this depart or an earlier one, as JSON.
cancel_run_ids() {
  jq -c '.before + .runs | unique' <<<"$CANCEL_ASKED"
}

# Ask GitHub to cancel the deploy runs still to ask for, and then the CI re-runs. When the deploy runs
# aren't known yet, they are the unfinished ones in RUNS-JSON, the list of the runs of WORKFLOW for SHA;
# without that argument it is read here. An empty or unreadable list says nothing. Prints ASKED-JSON as
# it is then: without what GitHub accepted, and without what is over, which GitHub refuses to cancel.
ask_deploy_cancel() { # owner/repo SHA WORKFLOW ASKED-JSON [RUNS-JSON]
  local asked runs id
  if [ $# -ge 5 ]; then runs="$5"; else runs="$(gh_workflow_runs "$1" "$3" "$2" 2>>"$DLOG")" || runs=""; fi
  asked="$(jq -c --argjson all "${runs:-[]}" '
    ($all | map(select(.status == "completed") | .databaseId)) as $over
    | if $all == [] then .
      elif .known then .left -= $over
      else .known = true | .runs = ($all | map(.databaseId) - $over) | .left = .runs end' <<<"$4" 2>>"$DLOG")" &&
    [ -n "$asked" ] || asked="$4"
  while IFS= read -r id; do
    ! gh_run_cancel "$1" "$id" >>"$DLOG" 2>&1 ||
      asked="$(jq -c --argjson id "$id" '.left -= [$id] | .accepted = true' <<<"$asked")"
  done < <(jq -r '.left[]' <<<"$asked")
  while IFS= read -r id; do
    gh_run_cancel "$1" "$id" >>"$DLOG" 2>&1 ||
      [ "$(gh_run "$1" "$id" 2>>"$DLOG" | jq -r .status)" = completed ] || continue
    asked="$(jq -c --argjson id "$id" '.ci -= [$id]' <<<"$asked")"
  done < <(jq -r '.ci[]' <<<"$asked")
  printf '%s\n' "$asked"
}

# One round of requests, within SECONDS. Sets CANCEL_ASKED, and CANCEL_OK to unconfirmed when nothing of
# the deploy is left to ask for and GitHub accepted a request (or no run was unfinished), else to failed.
# A round that is cut off changes nothing.
CANCEL_OK=""
cancel_round() { # SECONDS owner/repo SHA WORKFLOW [RUNS-JSON]
  local limit="$1" asked
  shift
  asked="$(gh_within "$limit" ask_deploy_cancel "$1" "$2" "$3" "$CANCEL_ASKED" ${4+"$4"})" && [ -n "$asked" ] &&
    CANCEL_ASKED="$asked"
  CANCEL_OK=failed
  ! jq -e '.known and .left == [] and (.accepted or .runs == [])' <<<"$CANCEL_ASKED" >/dev/null ||
    CANCEL_OK=unconfirmed
}

# Wait until the cancelled runs are over, and set CANCEL_OVER to how, as cancelled_runs does. 1 when
# depart didn't see that within CANCEL_WAIT_SECONDS. GitHub may have been down for the first requests, so
# what it hasn't accepted is asked for again after each look, also when only the list can't be read.
# That counts towards the same limit.
CANCEL_OVER=""
wait_cancelled_runs() { # owner/repo ID SHA WORKFLOW
  local runs st left was ids
  wait_start
  while :; do
    runs="$(gh_within 60 gh_workflow_runs "$1" "$4" "$3" 2>>"$DLOG")" || runs=""
    wait_count 60
    st="$(jq -r --argjson ids "$(cancel_run_ids)" "$JQ_CANCELLED_RUNS"' cancelled_runs($ids)' \
      <<<"$runs" 2>>"$DLOG")" && [ -n "$st" ] || st=unread
    case "$st" in yes | finished*)
      CANCEL_OVER="$st"
      return 0
      ;;
    esac
    left=$((CANCEL_WAIT_SECONDS - WAITED))
    [ "$left" -gt 0 ] || return 1
    if jq -e '(.known | not) or .left != [] or .ci != []' <<<"$CANCEL_ASKED" >/dev/null; then
      [ "$left" -le 60 ] || left=60
      was="$CANCEL_OK $(cancel_run_ids)"
      cancel_round "$left" "$1" "$3" "$4" "$runs"
      wait_count "$left"
      ids="$(cancel_run_ids)"
      [ "$CANCEL_OK $ids" = "$was" ] || (note_deploy_cancel "$1" "$2" "$3" "$CANCEL_OK" "$ids") || true
    fi
    if [ "$st" = unread ]; then wait_tick unread; else wait_tick; fi
  done
}

# Keep in the train's state what became of the deploy run of SHA that depart cancelled and, when they are
# given, the IDs of the runs it asked to cancel.
note_deploy_cancel() { # owner/repo ID SHA yes|finished|unconfirmed|failed [IDS-JSON]
  state_edit "$1" "$2" '.ci_reruns |= map(if .sha == $sha and (.started or .pending) then .deploy_cancel = $ok
      | if $ids == null then . else .deploy_cancel_runs = $ids end else . end)' \
    --arg sha "$3" --arg ok "$4" --argjson ids "${5:-null}"
}

# jq: from the train's state, the IDs of the deploy runs of $sha that depart asked to cancel.
# shellcheck disable=SC2016 # jq's variables, not the shell's
JQ_CANCEL_IDS='def cancel_ids: [(.ci_reruns // [])[] | select(.sha == $sha) | (.deploy_cancel_runs // [])[]] | unique;'

# Depart gives up on the on-merge run of SHA while it still waits, after it asked to re-run CI of SHA.
# A re-run that passes later would let that run deploy the train after its rollback. So the run is
# cancelled before that rollback, and so are the re-runs that haven't finished. A cancel is only a
# request: a running step can take minutes to stop, and may still deploy. So depart waits for the run to
# be over, also when a request failed: its answer may only have got lost, and it is made again meanwhile.
# The train's state keeps what depart saw (deploy_cancel), for the report: yes (cancelled), finished (over,
# but not cancelled), unconfirmed (not seen to stop) or failed (nor was the cancel accepted). It also keeps
# which runs were cancelled (deploy_cancel_runs), added to those of an earlier depart that was killed, so
# that the next depart doesn't judge by another run of the commit. Both are noted before the wait as well,
# for a depart that is killed meanwhile; a write that fails there must not skip the wait or the message, so
# each write has a subshell. The wait has none: it would outlive a depart that is killed, and hold up a
# signal. It starts WAITED again, so the caller's own wait must be over.
cancel_waiting_deploy() { # owner/repo ID SHA WORKFLOW
  local st ok
  st="$(state_read "$1" "$2")" || return 0
  jq -e --arg sha "$3" 'any((.ci_reruns // [])[]; .sha == $sha and (.started or .pending))' <<<"$st" >/dev/null ||
    return 0
  say "gave up on the $4 run of ${3:0:7} while it waited for re-run CI; cancelling it and waiting for it to stop"
  CANCEL_ASKED="$(jq -c --arg sha "$3" "$JQ_CANCEL_IDS"'{known: false, before: cancel_ids, runs: [], left: [], accepted: false,
    ci: ([(.ci_reruns // [])[] | select(.sha == $sha and (.started or .pending) and .result == null) | .run] | unique)}' <<<"$st")"
  cancel_round 60 "$1" "$3" "$4"
  (note_deploy_cancel "$1" "$2" "$3" "$CANCEL_OK" "$(cancel_run_ids)") || true
  if wait_cancelled_runs "$1" "$2" "$3" "$4"; then ok="${CANCEL_OVER%% *}"; else ok="$CANCEL_OK"; fi
  case "$ok" in
    yes) say "cancelled the $4 run of ${3:0:7}, so it can't deploy after the rollback" ;;
    finished) say "the $4 run of ${3:0:7} ended as ${CANCEL_OVER#* }, so it's over before the rollback" ;;
    unconfirmed) say "asked GitHub to cancel the $4 run of ${3:0:7}, but didn't see it stop within $((CANCEL_WAIT_SECONDS / 60)) minutes; check that it doesn't deploy the train after the rollback" ;;
    *) say "couldn't cancel the $4 run of ${3:0:7}; check that it doesn't deploy the train after the rollback" ;;
  esac
  (note_deploy_cancel "$1" "$2" "$3" "$ok" "$(cancel_run_ids)") || true
}

# A depart that was killed while it waited for a cancelled run left unconfirmed or failed in the state.
# The next one finds the run over, before any rollback: note how it ended, judged by the runs that were
# cancelled. Without their IDs (they weren't known, or an older hopper didn't keep them), all runs count.
# Call it in a subshell.
settle_deploy_cancel() { # owner/repo ID SHA RUNS-JSON
  local st ids over
  st="$(state_read "$1" "$2")" || return 0
  jq -e --arg sha "$3" 'any((.ci_reruns // [])[];
    .sha == $sha and (.deploy_cancel == "unconfirmed" or .deploy_cancel == "failed"))' <<<"$st" >/dev/null || return 0
  ids="$(jq -c --arg sha "$3" "$JQ_CANCEL_IDS"' cancel_ids' <<<"$st")" || return 0
  over="$(jq -r --argjson ids "$ids" "$JQ_CANCELLED_RUNS"' cancelled_runs($ids)' <<<"$4")" || return 0
  case "$over" in yes | finished*) note_deploy_cancel "$1" "$2" "$3" "${over%% *}" ;; esac
}

watch_workflow() { # as wait_workflow
  local none_since="" runs st left
  WHY_FAILED=""
  wait_start
  while :; do
    if [ -n "${5:-}" ]; then
      runs="$(gh_within 60 gh_workflow_runs "$1" "$2" "$3" 2>/dev/null)" || runs=""
      wait_count 60
    else
      runs="$(gh_workflow_runs "$1" "$2" "$3" 2>/dev/null)" || runs=""
    fi
    wait_answered
    st="$(jq -r 'if length == 0 then "none"
      elif any(.[]; .status != "completed") then "running"
      elif any(.[]; .conclusion == "success") then "success"
      else "failed: \(.[0].conclusion)" end' <<<"$runs" 2>/dev/null)" && [ -n "$st" ] || st=unread
    case "$st" in success | failed:*) [ -z "${5:-}" ] || (settle_deploy_cancel "$1" "$5" "$3" "$runs") || true ;; esac
    case "$st" in
      success) return 0 ;;
      failed:*)
        WHY_FAILED="the $2 run ${st#failed: }"
        case "${st#failed: }" in failure | timed_out)
          DEPLOY_OVER=true
          FAILED_RUN="$(jq -r '.[0].databaseId // empty' <<<"$runs")"
          ;;
        esac
        return 1
        ;;
      none) # 5 minutes for it to appear, from the first answer that had none
        [ -n "$none_since" ] || none_since="$ANSWERED"
        if [ $((ANSWERED - none_since)) -ge 300 ]; then
          WHY_FAILED="no $2 run started for ${3:0:7}"
          return 1
        fi
        ;;
      running)
        # Not when CI that finishes can start the deploy (workflow_run): a re-run could then deploy
        # the train again after its rollback. Nor on the last look, right before that rollback.
        left=$(($4 * 60 - WAITED))
        if [ -n "${5:-}" ] && [ "$left" -gt 0 ] && jq -e 'all(.[]; .event != "workflow_run")' <<<"$runs" >/dev/null; then
          [ "$left" -le "$CI_LOOK_SECONDS" ] || left="$CI_LOOK_SECONDS"
          gh_within "$left" rerun_failed_ci "$1" "$5" "$3" rerun || true
          wait_count "$left"
          # That took the time that was left: the deploy may have finished meanwhile.
          [ "$WAITED" -lt $(($4 * 60)) ] || continue
        fi
        ;;
    esac
    if [ "$WAITED" -ge $(($4 * 60)) ]; then
      WHY_FAILED="the $2 run didn't finish within $4 minutes"
      [ -z "${5:-}" ] || cancel_waiting_deploy "$1" "$5" "$3" "$2"
      return 1
    fi
    if [ "$st" = unread ]; then wait_tick unread; else wait_tick; fi
  done
}

# Is the command gh workflow run? It only starts a deploy, so its success proves nothing.
command_dispatches() { # COMMAND-JSON
  jq -e '((.[0] // "") | split("/") | last) == "gh" and .[1:3] == ["workflow", "run"]' <<<"$1" >/dev/null
}

# The workflow file a command starts (gh workflow run FILE.yml, in this repo and on the default
# branch), or nothing when its runs can't be told from others: a script's workflow isn't known,
# runs carry the file and not the workflow's name or ID, and those on another branch aren't listed.
command_workflow() { # owner/repo COMMAND-JSON DEFAULT
  command_dispatches "$2" || return 0
  jq -r --arg repo "$1" --arg def "$3" '
    . as $w
    | ([range(0; length) | select(($w[.] == "-R" or $w[.] == "--repo")) | $w[. + 1]]
       + [$w[] | select(startswith("--repo=")) | ltrimstr("--repo=")]
       + [$w[] | select(startswith("-R") and . != "-R") | ltrimstr("-R")]) as $r
    | ([range(0; length) | select(($w[.] == "-r" or $w[.] == "--ref")) | $w[. + 1]]
       + [$w[] | select(startswith("--ref=")) | ltrimstr("--ref=")]
       + [$w[] | select(startswith("-r") and . != "-r") | ltrimstr("-r")]) as $refs
    | if (($w[3] // "-") | (startswith("-") | not) and test("\\.ya?ml$"))
        and all($r[]; (. // "" | ascii_downcase) == ($repo | ascii_downcase))
        and all($refs[]; . == $def)
      then $w[3] else empty end' <<<"$2"
}

# jq: the runs that could be a deploy, so not scheduled ones or those of a PR.
JQ_DEPLOY_RUNS='map(select(.event as $e | ["schedule", "pull_request", "pull_request_target"] | index($e) | not))'

# What really happened to a deploy whose command failed: the command may only have lost sight
# of it (the Mac slept, the network dropped). 0 when production shows SHA once every run that
# could be deploying has finished; 1 when it didn't, or (MODE deploy) when the run the command
# started failed. Runs count when they are of COMMIT, or on the default branch since SINCE.
# Other workflows' results prove nothing, so they only say how long to wait.
# For a redeploy, production may already have shown SHA from the first time (SETTLE_STALE), which
# proves nothing either. SETTLE_NEED then says what would: a run of the command's own workflow
# newer than run SETTLE_AFTER that succeeded (own), or nothing (none). Production that changed to
# SHA since proves it as well; for a command whose run can't be matched, only that does (change).
# SETTLE_IDLE is true after a 1 that found no sign of a deploy: nothing is running, and no run of the
# command's workflow succeeded or failed (a script's runs can't be told from others).
SETTLE_NEED=""
SETTLE_AFTER=0
SETTLE_STALE=false
SETTLE_IDLE=false
settle_deploy() { # owner/repo SETTINGS SHA COMMIT SINCE DEFAULT MODE COMMAND-JSON DIR
  local s="$2" sha="$3" mode="$7" why="$WHY_FAILED" url tmo grace wf runs st quiet_since=""
  local need="" after=0 proven=true none_since=""
  url="$(jq -r .deploy.verify.version_url <<<"$s")"
  tmo="$(jq -r '.deploy.timeout_minutes // 30' <<<"$s")"
  grace="$(jq -r '.deploy.verify.grace_minutes // 3' <<<"$s")"
  wf=""
  if [ "$mode" = deploy ]; then
    wf="$(command_workflow "$1" "$8" "$6")"
    need="$SETTLE_NEED"
    after="$SETTLE_AFTER"
  fi
  [ -z "$need" ] || proven=false
  SETTLE_IDLE=false
  printf 'hopper: checking on GitHub and %s what really happened\n' "$url" >>"$DLOG"
  settled() {
    if [ "$mode" = deploy ]; then probe_live "$url" "$sha" "$6" "$9"; else probe_version "$url" "$sha"; fi
  }
  LIVE_SEEN=""
  wait_start
  while :; do
    st=unread
    if runs="$(gh_runs_since "$1" "$6" $(($5 - 60)) "$4" 2>>"$DLOG")"; then
      st="$(jq -r --arg wf "$wf" --arg need "$need" --argjson after "$after" --argjson since $(($5 - 60)) "$JQ_DEPLOY_RUNS"'
        | . as $all
        | ([.[] | select($wf != "" and ((.path // "") | split("@")[0] | split("/") | last) == $wf
              and .id > $after and (.created_at | fromdateiso8601) >= $since)] | max_by(.id)) as $own
        | ($need == "" or ($need == "own" and $own != null and $own.conclusion == "success")) as $proven
        | if $own != null and $own.status == "completed" and $own.conclusion != "success"
          then "failed: \($own.conclusion)"
          elif any($all[]; .status != "completed") then "running \($proven)"
          elif $proven then "quiet true"
          else "missing false" end' <<<"$runs" 2>>"$DLOG")" && [ -n "$st" ] || st=unread
      SETTLE_LAST="$(jq -r --argjson last "$SETTLE_LAST" '[$last, .[].id] | max' <<<"$runs" 2>>"$DLOG")" &&
        [ -n "$SETTLE_LAST" ] || SETTLE_LAST=0
      case "$st" in running* | quiet* | missing*)
        proven="${st#* }"
        st="${st%% *}"
        ;;
      esac
    fi
    wait_answered
    case "$st" in
      failed:*)
        WHY_FAILED="the $wf run ended as ${st#failed: }"
        case "${st#failed: }" in failure | timed_out) DEPLOY_OVER=true ;; esac
        return 1
        ;;
      quiet) # the grace runs from the first answer that had every run finished
        [ -n "$quiet_since" ] || quiet_since="$ANSWERED"
        ! settled "$@" || return 0
        if [ $((ANSWERED - quiet_since)) -ge $((grace * 60)) ]; then
          WHY_FAILED="${why:-$url did not show ${sha:0:7} within $grace minutes of the deploy finishing}"
          DEPLOY_OVER=true
          [ -n "$wf" ] || SETTLE_IDLE=true
          return 1
        fi
        ;;
      missing) # 5 minutes for the run to appear, from the first answer without it
        [ "$SETTLE_STALE" = true ] || ! settled "$@" || return 0
        quiet_since=""
        [ -n "$none_since" ] || none_since="$ANSWERED"
        # A run that can't be matched may be going on unseen, so only the timeout ends that wait.
        if [ "$need" != change ] && [ $((ANSWERED - none_since)) -ge 300 ]; then
          if [ "$need" = none ]; then
            WHY_FAILED="${why:+$why; }production may already have shown ${sha:0:7} before the command, so nothing proves it was deployed again"
          else
            WHY_FAILED="${why:+$why; }no new $wf run of ${sha:0:7} succeeded"
          fi
          SETTLE_IDLE=true
          return 1
        fi
        ;;
      *)
        quiet_since=""
        [ "$st" = unread ] || none_since=""
        ;;
    esac
    if [ "$WAITED" -ge $((tmo * 60)) ]; then
      if [ "$proven" = true ] || [ "$SETTLE_STALE" != true ]; then
        ! settled "$@" || return 0
      fi
      WHY_FAILED="${why:+$why; }$url didn't show ${sha:0:7} within $tmo minutes"
      return 1
    fi
    if [ "$st" = unread ]; then wait_tick unread; else wait_tick; fi
  done
}

# git in DIR against origin, never asking for a password.
git_origin() { # DIR GIT-ARGS...
  local dir="$1" fetch_env=()
  shift
  no_prompt_env "$dir"
  (
    export "${fetch_env[@]}"
    train_git "$dir" "$@"
  )
}

fetch_origin() { # DIR LOG
  git_origin "$1" fetch -q origin >>"$2" 2>&1
}

# Put DIR on exactly SHA (detached), fetched from origin, so a command run there sees that
# commit's files.
checkout_sha() { # DIR SHA LOG
  retry fetch_origin "$1" "$3" &&
    train_git "$1" switch -q --discard-changes --detach "$2" >>"$3" 2>&1
}

# Deploy SHA: wait for the on-merge workflow, or run deploy.command from a checkout of SHA.
# REDEPLOY (train depart --redeploy) always runs the command: the on-merge run of SHA is an old
# one.
REDEPLOY=false
deploy_sha() { # owner/repo ID SETTINGS SHA DIR LOG
  local s="$3" wf tmo watch=""
  wf="$(jq -r '.deploy.on_merge // empty' <<<"$s")"
  tmo="$(jq -r '.deploy.timeout_minutes // 30' <<<"$s")"
  if [ -n "$wf" ] && [ "$REDEPLOY" != true ]; then
    [ "$(jq -r '.deploy.rerun_failed_ci // false' <<<"$s")" != true ] || watch="$2"
    wait_workflow "$1" "$wf" "$4" "$tmo" "$watch"
  else
    WHY_FAILED="couldn't check out ${4:0:7} to deploy it (see the train log)"
    checkout_sha "$5" "$4" "$6" || return 1
    WHY_FAILED="the deploy command failed (see the train log)"
    run_commands "$5" "$6" "$(jq -c '[.deploy.command]' <<<"$s")" "$4"
  fi
}

# The default branch's head, when it has moved past SHA and still contains it; else fails. A
# head that can't be read (after 3 tries) counts as not moved.
newer_head() { # owner/repo DEFAULT SHA DIR
  local h i
  for i in 1 2 3; do
    if h="$(gh_branch_head "$1" "$2" 2>/dev/null)" && [ -n "$h" ]; then
      [ "$h" != "$3" ] || return 1
      if fetch_origin "$4" "$DLOG"; then
        git -C "$4" merge-base --is-ancestor "$3" "$h" 2>/dev/null || return 1
        printf '%s' "$h"
        return 0
      fi
    fi
    [ "$i" -eq 3 ] || sleep "$POLL_SECONDS"
  done
  return 1
}

# Before a redeploy's command runs: wait until no run of the train's is unfinished (an
# interrupted redeploy may have left one), note the newest run, and whether production may show
# SHA already. Nothing is deployed when that can't be known.
before_redeploy() { # owner/repo ID SETTINGS SHA DIR DEFAULT
  local st since m runs="" left url tmo
  st="$(state_read "$1" "$2")"
  m="$(jq -r .merge <<<"$st")"
  since="$(jq -r '.merged_at | fromdateiso8601' <<<"$st")"
  url="$(jq -r .deploy.verify.version_url <<<"$3")"
  tmo="$(jq -r '.deploy.timeout_minutes // 30' <<<"$3")"
  wait_start
  while :; do
    left=unread
    if runs="$(gh_runs_since "$1" "$6" "$since" "$m" 2>>"$DLOG")"; then
      left="$(jq -r "$JQ_DEPLOY_RUNS"' | map(select(.status != "completed")) | length' <<<"$runs" 2>>"$DLOG")" && [ -n "$left" ] || left=unread
    fi
    [ "$left" != 0 ] || break
    [ "$WAITED" -lt $((tmo * 60)) ] ||
      die "a workflow run of $1 hasn't finished, or its runs can't be read, so train $2 wasn't deployed again. It stays open: run hopper train depart $1 when that has passed."
    if [ "$left" = unread ]; then wait_tick unread; else wait_tick; fi
  done
  SETTLE_AFTER="$(jq -r 'map(.id) | max // 0' <<<"$runs")"
  SETTLE_STALE=true
  ! off_commit "$url" "$4" "$6" "$5" || SETTLE_STALE=false
}

# Wait for the re-run of a failed workflow run. The list of runs can still show the old failure for
# a while, so only a second attempt counts. A refused re-run and one whose answer got lost look
# alike at first: either has 5 minutes to start. 1 when it failed, 2 when no second attempt
# showed up, 3 when no answer said whether one did.
wait_rerun() { # owner/repo RUN WORKFLOW TIMEOUT-MINUTES
  local none_since="" last="" r st
  wait_start
  while :; do
    r="$(gh_run "$1" "$2" 2>>"$DLOG")" || r=""
    st="$(jq -r 'if (.run_attempt // 1) < 2 then "none"
      elif .status != "completed" then "running"
      else "ended: \(.conclusion)" end' <<<"$r" 2>/dev/null)" && [ -n "$st" ] || st=unread
    case "$st" in
      "ended: success") return 0 ;;
      ended:*)
        WHY_FAILED="the $3 run ${st#ended: }"
        return 1
        ;;
      none)
        [ -n "$none_since" ] || none_since="$WAITED"
        if [ $((WAITED - none_since)) -ge 300 ]; then
          WHY_FAILED="the $3 run failed and couldn't be re-run"
          return 2
        fi
        ;;
    esac
    [ "$st" = unread ] || last="$st"
    if [ "$WAITED" -ge $(($4 * 60)) ]; then
      if [ "$last" = none ]; then
        WHY_FAILED="the $3 run failed and couldn't be re-run"
        return 2
      elif [ -z "$last" ]; then
        WHY_FAILED="the $3 run failed, and GitHub didn't say within $4 minutes whether its re-run started"
        return 3
      fi
      WHY_FAILED="the re-run of the $3 run didn't finish within $4 minutes"
      return 1
    fi
    if [ "$st" = unread ]; then wait_tick unread; else wait_tick; fi
  done
}

# Note how the train's deploy retry ended, for the report and for a depart that goes on after a cut.
retry_ended() { # owner/repo ID success|failure|not-started|unknown
  [ "$3" != failure ] || WHY_FAILED="$WHY_FAILED, after one more try"
  state_edit "$1" "$2" '.deploy_retry += {result: $r, failure: (if $r == "success" then null else $why end)}' \
    --arg r "$3" --arg why "${WHY_FAILED:-}"
}

# Wait for the re-run that the train's state has, and note how it ended.
finish_rerun() { # owner/repo ID SETTINGS
  local rc=0
  wait_rerun "$1" "$(state_read "$1" "$2" | jq -r .deploy_retry.run)" \
    "$(jq -r .deploy.on_merge <<<"$3")" "$(jq -r '.deploy.timeout_minutes // 30' <<<"$3")" || rc=$?
  case "$rc" in
    0) retry_ended "$1" "$2" success ;;
    2) retry_ended "$1" "$2" not-started ;;
    3) retry_ended "$1" "$2" unknown ;;
    *) retry_ended "$1" "$2" failure ;;
  esac
  # CI that was re-run during the first try may have finished only now.
  [ "$(jq -r '.deploy.rerun_failed_ci // false' <<<"$3")" != true ] ||
    gh_within 60 rerun_failed_ci "$1" "$2" "$(state_read "$1" "$2" | jq -r .deploy_retry.sha)" look || true
  [ "$rc" -eq 0 ]
}

# Wait until no workflow run that could be deploying is unfinished, by the same runs as settle_deploy.
# 1 when that isn't so within the timeout. Keeps SETTLE_LAST up to date.
wait_runs_over() { # owner/repo DEFAULT SINCE COMMIT TIMEOUT-MINUTES
  local runs st
  wait_start
  while :; do
    st=unread
    if runs="$(gh_runs_since "$1" "$2" $(($3 - 60)) "$4" 2>>"$DLOG")"; then
      st="$(jq -r --argjson last "$SETTLE_LAST" '([$last, .[].id] | max) as $max | '"$JQ_DEPLOY_RUNS"'
        | "\(if any(.[]; .status != "completed") then "running" else "over" end) \($max)"' <<<"$runs" 2>>"$DLOG")" &&
        [ -n "$st" ] || st=unread
    fi
    [ "$st" = unread ] || SETTLE_LAST="${st#* }"
    case "$st" in over*) return 0 ;; esac
    [ "$WAITED" -lt $(($5 * 60)) ] || return 1
    if [ "$st" = unread ]; then wait_tick unread; else wait_tick; fi
  done
}

# Does production still show BEFORE, the commit from before the train, and not SHA? Asked only once.
shows_before() { # SETTINGS SHA DIR DEFAULT BEFORE
  off_commit "$(jq -r .deploy.verify.version_url <<<"$1")" "$2" "$4" "$3" 1 || return 1
  case "$VERSION_BODY" in *"$5"* | *"${5:0:7}"*) ;; *) return 1 ;; esac
}

# A deploy of SHA, begun at SINCE, failed. Try it once more when that is safe: it is over, the train had
# no retry yet, and production still shows the commit from before the train. 0 only when the second try
# worked. Not for a redeploy, nor when the train is being reverted.
deploy_retry() { # owner/repo ID SETTINGS SHA DIR DEFAULT SINCE
  local st before run="$FAILED_RUN" r=null jobs=null since what
  [ "$DEPLOY_OVER" = true ] && [ "$REDEPLOY" != true ] || return 1
  st="$(state_read "$1" "$2")"
  [ "$(jq -r '.reverting == true or has("deploy_retry")' <<<"$st")" = false ] || return 1
  before="$(jq -r '.before // empty' <<<"$st")"
  [ -n "$before" ] || return 1
  what="running the deploy command"
  if [ "$(jq -r '.deploy | has("on_merge")' <<<"$3")" = true ]; then
    [ -n "$run" ] && r="$(gh_run "$1" "$run" 2>>"$DLOG")" || return 1
    # One that was re-run already, by hand or by hopper, isn't re-run again.
    [ "$(jq -r '"\(.status) \(.run_attempt // 1)"' <<<"$r")" = "completed 1" ] || return 1
    jobs="$(gh_run_failed_jobs "$1" "$run" 2>>"$DLOG")" && [ -n "$jobs" ] || jobs=null
    what="re-running the failed jobs$(jq -r 'if . == null or . == [] then "" else " (\(join(", ")))" end' <<<"$jobs")"
  fi
  shows_before "$3" "$4" "$5" "$6" "$before" || return 1
  if [ "$r" = null ]; then
    # Another workflow may still be deploying: two at once could go live in any order. The site is
    # looked at again after the wait, right before the retry. If the branch moved on meanwhile, the
    # caller deploys the newer head instead.
    wait_runs_over "$1" "$6" "$7" "$4" "$(jq -r '.deploy.timeout_minutes // 30' <<<"$3")" &&
      ! newer_head "$1" "$6" "$4" "$5" >/dev/null &&
      shows_before "$3" "$4" "$5" "$6" "$before" || return 1
  fi
  # Noted first, so that an interrupted depart starts no other retry: the next one waits for the
  # re-run, or looks what came of the command (resume_command).
  state_edit "$1" "$2" '.deploy_retry = {sha: $sha, why: $why, at: $t, run: $r.id, url: $r.html_url, jobs: $jobs, after: $after, result: null}' \
    --argjson after "$SETTLE_LAST" \
    --arg sha "$4" --arg why "$WHY_FAILED" --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --argjson r "$r" --argjson jobs "$jobs"
  say "deploying ${4:0:7} failed ($WHY_FAILED), and production still shows ${before:0:7}; $what once more"
  printf 'hopper: deploying %s failed (%s); %s once more\n' "$4" "$WHY_FAILED" "$what" >>"$DLOG"
  if [ "$r" != null ]; then
    gh_run_rerun "$1" "$run" >>"$DLOG" 2>&1 ||
      printf "hopper: GitHub didn't confirm the re-run of run %s; looking whether it started\n" "$run" >>"$DLOG"
    finish_rerun "$1" "$2" "$3"
    return
  fi
  SETTLE_AFTER="$SETTLE_LAST" # the first try's run proves nothing about this one
  since="$(now)"
  if deploy_sha "$1" "$2" "$3" "$4" "$5" "$DLOG" ||
    settle_deploy "$1" "$3" "$4" "$4" "$since" "$6" deploy "$(jq -c .deploy.command <<<"$3")" "$5"; then
    retry_ended "$1" "$2" success
  else
    retry_ended "$1" "$2" failure
    return 1
  fi
}

# How the second try of SHA ended, if an interrupted depart got as far as noting it: {result, failure}.
retry_noted() { # owner/repo ID SHA
  [ "$REDEPLOY" = true ] || state_read "$1" "$2" | jq -c --arg sha "$3" 'select(.reverting != true)
    | .deploy_retry // empty | select(.sha == $sha and .result != null) | {result, failure}'
}

# Did an interrupted depart start a second try of SHA whose end isn't known yet?
retry_pending() { # owner/repo ID SHA
  [ "$REDEPLOY" != true ] && state_read "$1" "$2" | jq -e --arg sha "$3" '.reverting != true
    and (.deploy_retry // {} | .sha == $sha and .result == null)' >/dev/null
}

# Is that second try a re-run of SHA's on-merge run?
rerun_pending() { # owner/repo ID SHA
  retry_pending "$@" && state_read "$1" "$2" | jq -e '.deploy_retry.run != null' >/dev/null
}

# An interrupted depart ran the deploy command a second time. Find out what came of it before running
# it again, since its deploy may still be going. 0 when SHA is live, 1 when the second try failed or
# running it again isn't safe, 2 when nothing was started and the command can run again.
resume_command() { # owner/repo ID SETTINGS SHA DIR DEFAULT
  local retry cmd before
  retry="$(state_read "$1" "$2" | jq -c '.deploy_retry + {before: (.before // "")}')"
  cmd="$(jq -c .deploy.command <<<"$3")"
  before="$(jq -r .before <<<"$retry")"
  SETTLE_AFTER="$(jq -r '.after // 0' <<<"$retry")" # the first try's run proves nothing about the second
  [ -z "$(command_workflow "$1" "$cmd" "$6")" ] || SETTLE_NEED=own
  WHY_FAILED=""
  say "an interrupted depart ran the deploy command a second time; checking what came of it"
  ! settle_deploy "$1" "$3" "$4" "$4" "$(jq -r '.at | fromdateiso8601' <<<"$retry")" "$6" deploy "$cmd" "$5" || return 0
  SETTLE_NEED=""
  [ "$SETTLE_IDLE" = true ] || return 1
  ! newer_head "$1" "$6" "$4" "$5" >/dev/null || return 1
  [ -n "$before" ] && shows_before "$3" "$4" "$5" "$6" "$before" || return 1
  return 2
}

# Deploy SHA. When that fails but the default branch has moved on and still contains SHA, the
# deploy was most likely superseded by the newer push's: deploy (or wait for) the newer head
# instead. Tries again only while the branch keeps moving. A failed deploy.command is believed
# only after settle_deploy has looked. A deploy that failed with the branch unmoved may get one more
# try (deploy_retry). Sets DEPLOYED_SHA.
DEPLOYED_SHA=""
deploy_current() { # owner/repo ID SETTINGS SHA DIR DEFAULT
  local s="$3" target="$4" head since cmd commit ok resumed noted
  cmd="$(jq -c .deploy.command <<<"$s")"
  while :; do
    state_edit "$1" "$2" '.deploying = $h' --arg h "$target"
    SETTLE_NEED="" SETTLE_AFTER=0 SETTLE_STALE=false
    DEPLOY_OVER=false FAILED_RUN="" SETTLE_LAST=0
    if [ "$REDEPLOY" = true ]; then
      before_redeploy "$1" "$2" "$s" "$target" "$5" "$6"
      if [ -n "$(command_workflow "$1" "$cmd" "$6")" ]; then
        SETTLE_NEED=own
      elif command_dispatches "$cmd"; then
        SETTLE_NEED=change
        # depart_recover saw production off the train, so whatever shows it now is a change, even
        # when an interrupted redeploy made it.
        [ "$(state_read "$1" "$2" | jq -r '.redeploy_off // false')" != true ] || SETTLE_STALE=false
      fi
    fi
    ok=false
    resumed=2
    noted="$(retry_noted "$1" "$2" "$target")"
    if [ -n "$noted" ]; then # never a third try: go on to the check, or to the revert
      resumed=0
      if [ "$(jq -r .result <<<"$noted")" != success ]; then
        resumed=1
        WHY_FAILED="$(jq -r '.failure // "the second try failed too"' <<<"$noted")"
      fi
    elif retry_pending "$1" "$2" "$target" && ! rerun_pending "$1" "$2" "$target"; then
      resumed=0
      resume_command "$1" "$2" "$s" "$target" "$5" "$6" || resumed=$?
    fi
    since="$(now)"
    if rerun_pending "$1" "$2" "$target"; then
      ! finish_rerun "$1" "$2" "$s" || ok=true
    elif [ "$resumed" -ne 2 ]; then
      [ "$resumed" -ne 0 ] || ok=true
    elif deploy_sha "$1" "$2" "$s" "$target" "$5" "$DLOG"; then
      ok=true
      # A redeploy has no on-merge run to wait for, and its command may only start one.
      if [ "$REDEPLOY" = true ]; then
        WHY_FAILED=""
        settle_deploy "$1" "$s" "$target" "" "$since" "$6" deploy "$cmd" "$5" || ok=false
      fi
    elif ! head="$(newer_head "$1" "$6" "$target" "$5")" &&
      { [ "$REDEPLOY" = true ] || [ -z "$(jq -r '.deploy.on_merge // empty' <<<"$s")" ]; }; then
      commit="$target"
      if [ "$REDEPLOY" = true ]; then
        commit="" # its earlier runs are old news
        [ -n "$SETTLE_NEED" ] || [ "$SETTLE_STALE" != true ] || SETTLE_NEED=none
      fi
      ! settle_deploy "$1" "$s" "$target" "$commit" "$since" "$6" deploy "$cmd" "$5" || ok=true
    fi
    if [ "$ok" = true ]; then
      DEPLOYED_SHA="$target"
      return 0
    fi
    # An interrupted second try of the command has failed.
    ! retry_pending "$1" "$2" "$target" || retry_ended "$1" "$2" failure
    if ! head="$(newer_head "$1" "$6" "$target" "$5")"; then
      if deploy_retry "$1" "$2" "$s" "$target" "$5" "$6" "$since"; then
        DEPLOYED_SHA="$target"
        return 0
      fi
      # The branch may have moved during the second try, or the wait for it.
      head="$(newer_head "$1" "$6" "$target" "$5")" || return 1
    fi
    say "deploying ${target:0:7} failed ($WHY_FAILED), but $6 has moved on to ${head:0:7}; deploying that"
    target="$head"
  done
}

# Check the deployed site shows SHA, or a newer commit that contains it, and answers. The
# deploy has finished, so the version gets only a short grace period (for caches and the CDN).
# Sets LIVE_SHA, and VERSION_MISSING to true when the version never showed.
VERSION_MISSING=false
verify_sha() { # SETTINGS SHA DEFAULT DIR
  local s="$1" v h code url grace
  VERSION_MISSING=false
  v="$(jq -r .deploy.verify.version_url <<<"$s")"
  h="$(jq -r .deploy.verify.health_url <<<"$s")"
  grace="$(jq -r '.deploy.verify.grace_minutes // 3' <<<"$s")"
  wait_live "$v" "$2" "$grace" "$3" "$4" || {
    VERSION_MISSING=true
    WHY_FAILED="$v didn't show ${2:0:7} within $grace minutes of the deploy finishing"
    return 1
  }
  code="$(http_code_wait "$h" "$grace")"
  case "$code" in 2??) ;; *)
    WHY_FAILED="$h answered $code"
    return 1
    ;;
  esac
  while IFS= read -r url; do
    [ -n "$url" ] || continue
    code="$(http_code_wait "$url" "$grace")"
    case "$code" in 2??) ;; *)
      WHY_FAILED="$url answered $code"
      return 1
      ;;
    esac
  done < <(jq -r '(.deploy.verify.pages // [])[]' <<<"$s")
}

# ---- merge-only trains: the checks on the default branch ------------------------------------

# The ci settings for a train's waits after the merge: those it was assembled with, or the ones
# refresh_ci took over.
train_ci() { jq -c '.ci_now // .settings.ci' <<<"$1"; } # STATE

# After checks that never ran, the fix may be in ci.required itself: from then on the train uses the
# committed ci settings, when they can be read and are valid.
refresh_ci() { # owner/repo ID DEFAULT
  fetch_settings "$1" "$3"
  [ "$SETTINGS_FETCH" = ok ] && [ -z "$SETTINGS_ERRORS" ] || return 0
  state_edit "$1" "$2" '.ci_now = $c' --argjson c "$(jq -c .ci <<<"$SETTINGS_TEXT")"
}

# The PR that brought COMMIT into the branch at END, by the commit messages, or nothing.
commit_pr() { # DIR COMMIT END
  local n m
  n="$(git -C "$1" log -1 --format=%s "$2" | sed -nE 's/.*\(#([0-9]+)\)$/\1/p')"
  if [ -z "$n" ]; then
    while IFS= read -r m; do
      git -C "$1" merge-base --is-ancestor "$2" "$m^1" 2>/dev/null && continue
      n="$(git -C "$1" log -1 --format=%s "$m" | sed -nE 's/^Merge pull request #([0-9]+) .*/\1/p')"
      [ -z "$n" ] || break
    done < <(git -C "$1" log --reverse --merges --ancestry-path --format=%H "$2..$3" 2>/dev/null)
  fi
  printf '%s' "$n"
}

# The commit in BASE..END that took COMMIT (which PR brought in) out again, or nothing. By what git
# and GitHub write: "This reverts commit <hash>" of COMMIT or of a merge that brought it in, or
# "Reverts owner/repo#PR". A revert that was itself taken out doesn't count.
undone_by() { # DIR BASE END COMMIT owner/repo PR
  local dir="$1" base="$2" end="$3" x="$4" repo="$5" pr="$6" r body h t hit
  while IFS= read -r r; do
    [ -n "$r" ] && [ "$r" != "$x" ] || continue
    body="$(git -C "$dir" log -1 --format=%B "$r")"
    hit=false
    while IFS= read -r h; do
      t="$(git -C "$dir" rev-parse -q --verify "$h^{commit}" 2>/dev/null)" || continue
      if [ "$t" = "$x" ]; then
        hit=true
      elif git -C "$dir" rev-parse -q --verify "$t^2" >/dev/null 2>&1 &&
        git -C "$dir" merge-base --is-ancestor "$x" "$t" 2>/dev/null &&
        ! git -C "$dir" merge-base --is-ancestor "$x" "$t^1" 2>/dev/null; then
        hit=true
      fi
    done < <(grep -oE 'This reverts commit [0-9a-f]{7,40}' <<<"$body" | awk '{print $4}')
    if [ -n "$pr" ] && grep -qiE "(^|[[:space:]])Reverts ${repo//./\\.}#$pr([^0-9]|\$)" <<<"$body"; then hit=true; fi
    [ "$hit" = true ] || continue
    [ -z "$(undone_by "$dir" "$r" "$end" "$r" "$repo" "$(commit_pr "$dir" "$r" "$end")")" ] || continue
    printf '%s' "$r"
    return 0
  done < <(git -C "$dir" log --format=%H -E -i --grep='This reverts commit [0-9a-f]{7,40}' --grep='Reverts [^ ]+#[0-9]+' "$base..$end" 2>/dev/null)
  return 0
}

# Did someone take the train out of the default branch again? A newer head that reverts the train
# contains its merge too. Sets REVERTED_BY to that commit, or "". A branch that was moved to before
# the train (a force-push) no longer holds it either: then it is the branch's head. Fails when origin
# can't be fetched, or it and GitHub's API don't agree yet, so that this is never taken for "no".
REVERTED_BY=""
reverted_by() { # owner/repo STATE
  local wt def head
  REVERTED_BY=""
  wt="$(jq -r .worktree <<<"$2")"
  def="$(jq -r .default_branch <<<"$2")"
  retry fetch_origin "$wt" "$DLOG" || return 1
  if ! git -C "$wt" merge-base --is-ancestor "$(jq -r .merge <<<"$2")" "refs/remotes/origin/$def" 2>/dev/null; then
    head="$(git -C "$wt" rev-parse -q --verify "refs/remotes/origin/$def")" &&
      [ "$(gh_branch_head "$1" "$def" 2>>"$DLOG")" = "$head" ] || return 1
    REVERTED_BY="$head"
    return 0
  fi
  REVERTED_BY="$(undone_by "$wt" "$(jq -r .merge <<<"$2")" "refs/remotes/origin/$def" \
    "$(jq -r .merge <<<"$2")" "$1" "$(jq -r .release.pr <<<"$2")")"
}

# Is SHA on the train's default branch, as it was last fetched?
on_default() { # STATE SHA
  git -C "$(jq -r .worktree <<<"$1")" merge-base --is-ancestor "$2" \
    "refs/remotes/origin/$(jq -r .default_branch <<<"$1")" 2>/dev/null
}

# Does a revert that was merged once, in COMMIT by PR, still hold? It can have been reverted itself,
# or force-pushed away.
revert_holds() { # owner/repo STATE COMMIT PR
  local wt
  wt="$(jq -r .worktree <<<"$2")"
  retry fetch_origin "$wt" "$DLOG" ||
    die "couldn't fetch $1 to see whether the revert of train $(jq -r .id <<<"$2") is still there; check your network and try again."
  on_default "$2" "$3" &&
    [ -z "$(undone_by "$wt" "$3" "refs/remotes/origin/$(jq -r .default_branch <<<"$2")" "$3" "$1" "$4")" ]
}

# Someone else's commit took the train out, so hopper's own revert PR isn't wanted, unless it is what
# merged.
drop_revert_pr() { # owner/repo ID PR
  [ "$(gh_pull_state "$1" "$3" 2>>"$DLOG" | jq -r '.state // empty' 2>/dev/null)" != MERGED ] || return 0
  gh_pr_close "$1" "$3" "Train $2 was already reverted in ${REVERTED_BY:0:7}." 2>>"$DLOG" ||
    printf "hopper: couldn't close the revert PR #%s; close it by hand.\n" "$3" >&2
  state_edit "$1" "$2" 'del(.revert_pr, .revert_head)'
}

# The cars that were taken out of the default branch on their own, as [{number, by}].
reverted_cars() { # owner/repo STATE
  local wt m car by out="[]"
  wt="$(jq -r .worktree <<<"$2")"
  m="$(jq -r .merge <<<"$2")"
  while IFS= read -r car; do
    by="$(undone_by "$wt" "$m" "refs/remotes/origin/$(jq -r .default_branch <<<"$2")" \
      "$(jq -r .head <<<"$car")" "$1" "$(jq -r .number <<<"$car")")"
    [ -z "$by" ] || out="$(jq -c --argjson c "$car" --arg by "$by" '. + [{number: $c.number, by: $by}]' <<<"$out")"
  done < <(jq -c '.cars[]' <<<"$2")
  printf '%s' "$out"
}

# How the required checks of a commit did, waiting for them. Sets CHECKS:
#   green;  red: one ran and failed;  never: one didn't run to an end, so nothing is proven.
# WHY_FAILED says which, and CHECKS_FIX what to do about never.
CHECKS=""
CHECKS_FIX=""
wait_checks() { # owner/repo SHA REQUIRED-JSON TIMEOUT-MINUTES
  local cx v last="" verdict
  wait_start
  while :; do
    v=""
    if cx="$(gh_commit_checks "$1" "$2" 2>>"$DLOG")"; then
      v="$(jq -c --argjson req "$3" "$JQ_BRANCH_CHECKS"'
        def words: "\(.name) \(if .state == "running" then .status else .result end | ascii_downcase | gsub("_"; " "))"
          + (if .state == "notrun" and .result == "FAILURE" then " without starting" else "" end);
        (branch_checks) as $all
        | [$req[] as $n | ([$all[] | select(.name == $n)] | if length == 0 then {name: $n, state: "missing"} else .[] end)] as $c
        | def those($s): [$c[] | select(.state == $s)];
          if those("red") != [] then {v: "red", why: (those("red") | map(words) | unique | join(", "))}
          elif those("running") != [] then {v: "wait", fix: "run",
            why: (those("running") | map(words) | unique | join(", "))}
          elif those("notrun") != [] then {v: "never", fix: "run", why: (those("notrun") | map(words) | unique | join(", "))}
          elif those("missing") != [] then {v: "wait", fix: "push", why: (those("missing") | map("\(.name) has not run") | unique | join(", "))}
          else {v: "green"} end' <<<"$cx" 2>>"$DLOG")" || v=""
    fi
    if [ -n "$v" ]; then
      last="$v"
      verdict="$(jq -r .v <<<"$v")"
      if [ "$verdict" != wait ]; then
        CHECKS="$verdict"
        break
      fi
    fi
    if [ "$WAITED" -ge $(($4 * 60)) ]; then
      CHECKS=never
      break
    fi
    if [ -n "$v" ]; then wait_tick; else wait_tick unread; fi
  done
  [ -n "$last" ] || last='{"v": "wait", "fix": "run", "why": "GitHub did not say how they did"}'
  WHY_FAILED="$(jq -r '.why // ""' <<<"$last")"
  if [ "$(jq -r .fix <<<"$last")" = push ]; then
    CHECKS_FIX="push a commit that runs it, or correct ci.required"
  else
    CHECKS_FIX="fix the runner or limit and re-run it"
  fi
}

# jq: record $r as the cars that are out of the default branch. With another list the items are gone
# through again, also those already marked: a car that is out now goes back to its lane, and one that
# is in again ships.
JQ_CARS_OUT='(if (.reverted_cars // []) != $r then .items_shipped = false else . end)
  | .reverted_cars = $r | .returned = [(.returned // [])[] | select(. as $n | any($r[]; .number == $n))]
  | .unreturned = [(.unreturned // [])[] | select(.number as $n | any($r[]; .number == $n))]'

# After the merge of a merge-only train: the required checks on the default branch decide. Returns
# when they are green; else the train is reverted, or stays open when nothing is proven.
depart_checks() { # owner/repo ID
  local repo="$1" id="$2" st m def wt required tmo target limit first red="" head
  st="$(state_read "$repo" "$id")"
  m="$(jq -r .merge <<<"$st")"
  def="$(jq -r .default_branch <<<"$st")"
  wt="$(jq -r .worktree <<<"$st")"
  required="$(train_ci "$st" | jq -c .required)"
  tmo="$(train_ci "$st" | jq -r '.timeout_minutes // 60')"
  state_phase "$repo" "$id" checks
  target="$m"
  limit="$tmo"
  # On another try the fix may be a newer commit, so the merge gets only a look at first.
  [ -z "$(jq -r '.unchecked // empty' <<<"$st")" ] || limit=0
  first="$limit"
  while :; do
    wait_checks "$repo" "$target" "$required" "$limit"
    reverted_by "$repo" "$st" ||
      die "couldn't fetch $repo to see whether train $id is still on $def. It stays open; run hopper train depart $repo again."
    if [ -n "$REVERTED_BY" ]; then
      [ "$target" != "$m" ] || [ "$CHECKS" != red ] || red="$WHY_FAILED"
      depart_revert "$repo" "$id" "${red:+its checks failed on $def: $red; }it was reverted by hand" \
        "$([ -n "$red" ] && printf checks || printf by-hand)"
    fi
    # What a newer commit's checks say counts only while that commit is there (a force-push can take
    # it away): else the merge is looked at afresh.
    if ! on_default "$st" "$target"; then
      say "${target:0:7} isn't on $def any more, so its checks don't count; looking at ${m:0:7} again"
      target="$m"
      limit="$first"
      red=""
      continue
    fi
    [ "$CHECKS" != green ] || break
    [ "$target" != "$m" ] || [ "$CHECKS" != red ] || red="$WHY_FAILED"
    # A newer push can cancel the checks of this one, or bring the fix. reverted_by just fetched it.
    head="$(git -C "$wt" rev-parse -q --verify "refs/remotes/origin/$def")" || head="$target"
    if [ "$head" != "$target" ]; then
      say "the checks of ${target:0:7} aren't green ($WHY_FAILED), but $def has moved on to ${head:0:7}; looking at that"
      target="$head"
      limit="$tmo"
      continue
    fi
    if [ -n "$red" ] && [ "$target" != "$m" ]; then
      # That was before the wait for the newer commit: the merge's checks may have been run again.
      target="$m"
      wait_checks "$repo" "$m" "$required" 0
      [ "$CHECKS" != green ] || break
      red="$WHY_FAILED"
      if [ "$CHECKS" != red ]; then
        red=""
        limit="$tmo"
        continue
      fi
    fi
    [ -z "$red" ] || depart_revert "$repo" "$id" "its checks failed on $def: $red" checks
    if [ "$target" = "$m" ] && [ "$CHECKS" = never ] && [ "$limit" != "$tmo" ]; then
      limit="$tmo"
      continue
    fi
    checks_unproven "$repo" "$id" "$target"
  done
  state_edit "$repo" "$id" "$JQ_CARS_OUT"' | .verified = true | .checked = $c | del(.unchecked)' \
    --arg c "$target" --argjson r "$(reverted_cars "$repo" "$st")"
  if [ "$target" = "$m" ]; then
    say "train $id: the checks of ${m:0:7} on $def are green"
  else
    say "train $id: the checks of ${target:0:7}, a newer commit of $def that contains ${m:0:7}, are green"
  fi
}

# A merge-only train whose checks were green before it was cut off: someone may have taken it, or one
# of its cars, out of the default branch since, or the commit whose checks were green. Returns when the
# train is still there: with .reverted_cars up to date, or with .verified false when its checks have
# to be looked at again.
depart_recheck() { # owner/repo ID
  local repo="$1" id="$2" st
  st="$(state_read "$repo" "$id")"
  reverted_by "$repo" "$st" ||
    die "couldn't fetch $repo to see whether train $id is still on $(jq -r .default_branch <<<"$st"). It stays open; run hopper train depart $repo again."
  [ -z "$REVERTED_BY" ] || depart_revert "$repo" "$id" "it was reverted by hand" by-hand
  if ! on_default "$st" "$(jq -r '.checked // .merge' <<<"$st")"; then
    say "the commit whose checks were green isn't on $(jq -r .default_branch <<<"$st") any more; looking at the checks again"
    state_edit "$repo" "$id" '.verified = false | del(.checked)'
    return 0
  fi
  state_edit "$repo" "$id" "$JQ_CARS_OUT" --argjson r "$(reverted_cars "$repo" "$st")"
}

# Nothing shows that the train is broken, or that it isn't: stop, tell the owner, revert nothing.
checks_unproven() { # owner/repo ID COMMIT
  local repo="$1" id="$2" why="$WHY_FAILED" fix="$CHECKS_FIX" def notify
  def="$(state_read "$repo" "$id" | jq -r .default_branch)"
  notify="$(state_read "$repo" "$id" | jq -r '.settings.notify.push != false')"
  if [ "$CHECKS" = red ]; then
    why="$why on ${3:0:7}, a newer commit, and the train's own checks didn't finish"
    fix="fix $def"
  fi
  state_edit "$repo" "$id" '.unchecked = $w | .unchecked_fix = $f' --arg w "$why" --arg f "$fix"
  (write_stop "$repo" "train $id is merged, but its checks on $def prove nothing: $why") >/dev/null 2>&1 ||
    printf "hopper: couldn't stop %s; run hopper train stop %s.\n" "$repo" "$repo" >&2
  events_append stopped "$repo" "$repo#$(state_read "$repo" "$id" | jq -r .release.pr)" \
    "train $id is merged, not reverted: its checks on $def prove nothing. To go on, $fix, then hopper train start $repo. Checks: $why" "$id" "$notify" "$(event_reason checks-unproven)"
  write_report "$repo" "$id"
  die "train $id is merged, but its checks on $def prove nothing: $why. Nothing was reverted, and departures for $repo are stopped. To go on, $fix, then run hopper train start $repo and hopper train depart $repo. Or revert it: hopper train depart $repo --train $id --revert"
}

# ---- assemble -----------------------------------------------------------------------------

# A list of texts cut short: the first 5, each at most 200 characters, and how many more there are.
# For messages, which go to gh and jq as arguments: 100 long paths don't fit.
JQ_BRIEF='def brief: (.[:5] | map(if length > 200 then .[:200] + "..." else . end))
  + (if length > 5 then ["and \(length - 5) more"] else [] end);'
# The files of a car that were merged by rule, as text. The names are JSON, as in the train's plan.
JQ_BY_RULE='def by_rule: map("\(.path | tojson) (\(.rule))") | join(", ");'

# Merge HEAD into DIR's current branch. On a conflict, finish it by the repo's merge RULES and say
# so in MERGED_BY_RULE. Or else undo it, set CONFLICT_LIST (the paths, a JSON array) and
# CONFLICT_PATHS (the same for a message, cut short), fail.
CONFLICT_LIST="[]"
CONFLICT_PATHS=""
merge_car() { # DIR HEAD MESSAGE LOG RULES
  local opts=()
  CONFLICT_LIST="[]"
  CONFLICT_PATHS=""
  MERGED_BY_RULE="[]"
  [ "$5" = "{}" ] || opts=(-c rerere.enabled=false) # no remembered resolution beside the rules
  train_git "$1" ${opts[@]+"${opts[@]}"} merge -q --no-ff --no-edit -m "$3" "$2" >>"$4" 2>&1 && return 0
  # Before the rules resolve any of them.
  CONFLICT_LIST="$(train_git "$1" diff --name-only --diff-filter=U -z 2>/dev/null |
    jq -Rsc 'split("\u0000") | map(select(. != ""))')"
  CONFLICT_PATHS="$(jq -r "$JQ_BRIEF"'map(gsub("[[:cntrl:]]"; "?")) | brief | join(", ")' <<<"$CONFLICT_LIST")"
  if finish_by_rule "$1" "$5" "$3" "$4"; then
    CONFLICT_LIST="[]"
    CONFLICT_PATHS=""
    return 0
  fi
  train_git "$1" merge --abort >/dev/null 2>&1 || train_git "$1" reset -q --hard >/dev/null 2>&1
  return 1
}

# 0 when HEAD conflicts with BASE, the default branch's commit, on its own (CONFLICT_PATHS says
# where), tried away from BRANCH, which is checked out again afterwards.
conflicts_alone() { # DIR BASE HEAD BRANCH LOG RULES
  local rc=1
  train_git "$1" switch -q --discard-changes --detach "$2" >>"$5" 2>&1 ||
    die "couldn't check out $2 in $1; see $5."
  merge_car "$1" "$3" "Trial merge" "$5" "$6" || rc=0
  train_git "$1" switch -q --discard-changes "$4" >>"$5" 2>&1 || die "couldn't go back to $4 in $1; see $5."
  return "$rc"
}

# End an assembly without a train: nothing of it is kept, and the caller exits 3.
no_train() { # owner/repo ID DIR BRANCH BASE NOTIFY REASON CODE
  local d
  d="$(runs_dir "$1")"
  rm -rf "${d:?}/${2:?}"
  train_git "$3" switch -q --discard-changes --detach "$5" >/dev/null 2>&1 || true
  train_git "$3" branch -q -D "$4" >/dev/null 2>&1 || true
  events_append abandoned "$1" "" "no train: $7" "$2" "$6" "$(event_reason "$8")"
  nothing "no train for $1: $7."
}

# Read the settings at COMMIT; fails only when they can't be read (see fetch_settings).
read_settings_at() { # owner/repo COMMIT
  fetch_settings "$1" "$2"
  [ "$SETTINGS_FETCH" != failed ]
}

# 0 when the settings at COMMIT are still SETTINGS, the ones the gate read. fetch_settings checks them
# with the gate's own rules (settings_errors), and settings that break one count as changed: jq alone
# would read some of them, such as a number written 05, as the same.
same_settings_at() { # owner/repo COMMIT SETTINGS
  retry read_settings_at "$1" "$2" || die "can't read $SETTINGS_PATH from $1 at ${2:0:7}. Check your network and gh auth status, then assemble again."
  [ "$SETTINGS_FETCH" = ok ] && [ -z "$SETTINGS_ERRORS" ] &&
    [ "$(jq -S . <<<"$SETTINGS_TEXT" 2>/dev/null)" = "$(jq -S . <<<"$3")" ]
}

# 0 when CAR is in the default branch already: BASE contains its head, or GitHub says it's merged
# (a squash or a rebase merge).
car_merged() { # owner/repo DIR BASE CAR-JSON
  local ps
  ! git -C "$2" merge-base --is-ancestor "$(jq -r .head <<<"$4")" "$3" 2>/dev/null || return 0
  ps="$(gh_pull_state "$1" "$(jq -r .number <<<"$4")" 2>/dev/null)" || return 1
  [ "$(jq -r '.state // empty' <<<"$ps" 2>/dev/null)" = MERGED ]
}

# The commit of the default branch whose own tests failed, and the cars that were ready then. While
# both stay the same, train next doesn't assemble again: it would only fail again.
broken_base_file() { printf '%s/broken-base' "$(repo_dir "$1")"; } # owner/repo

# From GATE_CARS: the ready cars and their heads.
ready_set() { jq -cS '[.[] | select(.ready) | {pr, head}] | sort_by(.pr)' <<<"$GATE_CARS"; }

# The broken commit, when nothing has changed since; else fails. A branch that can't be read
# counts as unchanged.
still_broken() { # owner/repo DEFAULT
  local f sha head
  f="$(broken_base_file "$1")"
  [ -f "$f" ] || return 1
  sha="$(jq -r --argjson now "$(ready_set)" 'select(.ready == $now) | .sha | strings' "$f" 2>/dev/null)" &&
    [ -n "$sha" ] || return 1
  head="$(gh_branch_head "$1" "$2" 2>/dev/null)" || head=""
  [ -z "$head" ] || [ "$head" = "$sha" ] || return 1
  printf '%s' "$sha"
}

# 0 when open train ID was built on a commit that is no longer the default branch's head. GitHub is
# read before the state: depart sets phase merge before it merges, so a head that the train's own
# merge moved never counts. A head that can't be read counts as not moved; depart_merge looks again.
train_outdated() { # owner/repo ID
  local head
  head="$(gh_branch_head "$1" "$(state_read "$1" "$2" | jq -r .default_branch)" 2>/dev/null)" && [ -n "$head" ] || return 1
  state_read "$1" "$2" | jq -e --arg h "$head" \
    '.status == "open" and .merge == null and .phase != "merge" and .base != $h' >/dev/null 2>&1
}

# 0 when a depart that still runs is working on train ID.
depart_busy() { # owner/repo ID
  train_busy_json "$1" | jq -e --arg id "$2" 'any(.[]; .doing == "depart" and .train == $id)' >/dev/null
}

# Assemble may replace open train ID only when it is out of date and nobody works on it.
need_replaceable() { # owner/repo ID
  ! depart_busy "$1" "$2" || die "hopper train depart is still working on train $2 of $1; wait until it ends."
  train_outdated "$1" "$2" ||
    die "train $2 of $1 is still open; depart or abandon it first (hopper train abandon $1 $2)."
}

# Sets TRAIN_N to the first number above every train of DAY that this machine or GitHub knows:
# the records here, the release branches on origin, and the release PRs, whose branches may be
# gone; every one opened after SINCE counts. Fails when origin or GitHub doesn't answer. A number has
# at most 6 digits; a longer one isn't a train's.
TRAIN_N=""
free_train_number() { # owner/repo DIR DAY SINCE LOG
  local here refs prs name n
  here="$(train_ids "$1")" || return 1
  refs="$(git_origin "$2" ls-remote origin "refs/heads/release/$3-*" 2>>"$5")" || return 1
  prs="$(gh_release_branches "$1" "$4" 2>>"$5")" || return 1
  TRAIN_N=0
  while IFS= read -r name; do
    n="${name##*-}"
    [[ "$n" =~ ^[1-9][0-9]{0,5}$ ]] || continue
    case "$name" in
      "${3//-/}-$n" | "release/$3-$n" | *[[:space:]]"refs/heads/release/$3-$n") ;;
      *) continue ;;
    esac
    [ "$n" -le "$TRAIN_N" ] || TRAIN_N="$n"
  done <<<"$here
$refs
$prs"
  [ "$TRAIN_N" -lt 999999 ] ||
    die "$1 has no train numbers left for $3: the highest is 999999, and a train has it. Run hopper train assemble $1 again tomorrow."
  TRAIN_N=$((TRAIN_N + 1))
}

# Another train took the number of the one that assemble has built and tested: give ours the next
# one. The branch is built again from the same commits, so that its merge messages name the right
# train; its files are the tested ones, so the tests needn't run again. Reads and changes
# cmd_train_assemble's own variables.
renumber_train() {
  local old="$id" old_branch="$branch" old_d="$d" tested car
  tested="$(git -C "$wt" rev-parse "HEAD^{tree}")" || die "couldn't read $branch in $wt."
  free_train_number "$repo" "$wt" "$day" "$since" "$log" ||
    die "another train took the number $old, and origin or GitHub didn't say which is free. Check your network and access, then run hopper train assemble $repo again."
  id="${day//-/}-$TRAIN_N"
  branch="release/$day-$TRAIN_N"
  d="$(runs_dir "$repo")/$id"
  { [ ! -e "$d" ] && mv "$old_d" "$d"; } || die "couldn't rename $old_d to $d; run hopper train assemble $repo again."
  log="$d/train.log"
  printf 'hopper: another train took the number %s; this one is now %s.\n' "$old" "$id" | tee -a "$log" >&2
  train_busy "$repo" "$id" assemble "train $id: assembling"
  train_git "$wt" switch -q --discard-changes -C "$branch" "$start" >>"$log" 2>&1 ||
    die "couldn't start $branch from ${start:0:7} in $wt; see $log."
  while IFS= read -r car; do
    merge_car "$wt" "$(jq -r .head <<<"$car")" "$(car_message "$id" "$car" "$mark")" "$log" "$rules" ||
      die "couldn't merge $(jq -r .pr <<<"$car") again for train $id; see $log."
  done < <(jq -c '.[]' <<<"$merged")
  [ "$caught_up" != true ] || merge_car "$wt" "$base" "Train $id: $def at ${base:0:7}" "$log" "{}" ||
    die "couldn't merge $def at ${base:0:7} again for train $id; see $log."
  [ "$(git -C "$wt" rev-parse "HEAD^{tree}")" = "$tested" ] ||
    die "train $id came out different from the files that were tested as $old; run hopper train assemble $repo again."
  train_git "$wt" branch -q -D "$old_branch" >>"$log" 2>&1 || true
  rhead="$(git -C "$wt" rev-parse HEAD)"
  was="${was:+$was, }$old"
}

# The message of a car's merge commit. MARK is random, so that no other machine can build the same
# commits from the same cars: a release branch on origin with our head is always ours.
car_message() { # ID CAR-JSON MARK
  printf 'Train %s: %s\n\nAssembly: %s' "$1" "$(jq -r '"\(.pr) \(.title)"' <<<"$2")" "$3"
}

cmd_train_assemble() {
  local repo="" skip=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --skip)
        [ $# -ge 2 ] || usage_error "--skip needs PR numbers, like --skip 250,251."
        [[ "$2" =~ ^[0-9]+(,[0-9]+)*$ ]] || usage_error "--skip takes PR numbers, like --skip 250,251: $2"
        skip="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for train assemble: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train assemble takes one owner/repo."
        repo="$1"
        shift
        ;;
    esac
  done
  repo_or_current assemble "$repo"
  repo="$REPO_ARG"
  # A repo without a folder has no train lock either, so it stops here.
  [ -d "$(repo_dir "$repo")" ] || die "$repo can't depart: not enabled: the owner runs hopper train enable $repo"
  train_lock "$repo" assemble
  local open
  open="$(open_train "$repo")"
  [ -z "$open" ] || need_replaceable "$repo" "$open"

  train_gate "$repo"
  [ "$(jq -r .ok <<<"$GATE_JSON")" = true ] ||
    die "$repo can't depart: $(jq -r '.problems | join("; ")' <<<"$GATE_JSON")"
  [ -n "$GATE_CO" ] || die "no local checkout of $repo; clone it first."
  local s="$GATE_SETTINGS" def="$GATE_DEF" co="$GATE_CO" notify per cars why ready
  why="$(release_folder_problem "$repo" "$co")" # before anything is written
  [ -z "$why" ] || die "$why"
  if [ -n "$open" ]; then
    # Before looking for ready cars: left open, it would make train next say assemble forever.
    need_replaceable "$repo" "$open" # again: the gate took a while
    abandon_train "$repo" "$open" "the default branch moved since assembly" base-moved
    printf 'hopper: train %s was out of date (%s moved since it was assembled); abandoned it.\n' "$open" "$def" >&2
  fi
  use_train_env "$s" # after abandon_train, which uses the old train's
  ready="$(ready_set)"
  notify="$(jq -r '.notify.push != false' <<<"$s")"
  per="$(jq -r .trains.cars_per_train <<<"$s")"
  local back reviewed rules
  reviewed="$(jq -r '.trains.review != false' <<<"$s")" ||
    die "couldn't read whether $repo reviews its trains; run hopper train assemble $repo again."
  rules="$(jq -c '.trains.merge_rules // {}' <<<"$s")" ||
    die "couldn't read the merge rules of $repo; run hopper train assemble $repo again."
  back="$(bump_send_back "$repo" "$s")" || exit
  jq -r '(.ci_failed | select(length > 0) | "sent back to their lanes (CI failed): \(join(", "))"),
    (.conflicts | select(length > 0) | "sent back to their lanes (conflict with the default branch): \(join(", "))")' <<<"$back" >&2
  local parked
  parked="$(park_excluded "$repo")" || exit
  [ "$parked" = "[]" ] || jq -r '"parked for the owner (excluded from trains): \(join(", "))"' <<<"$parked" >&2
  # Every ready car, in check order: the first cars_per_train that fit together make the train.
  cars="$(jq -c --arg skip "$skip" '
    ($skip | split(",") | map(select(. != "") | tonumber)) as $sk
    | [.[] | select(.ready) | select(.number as $n | $sk | index($n) | not)]' <<<"$GATE_CARS")"
  [ "$(jq length <<<"$cars")" -gt 0 ] || nothing "no ready cars in $repo; lanes are working."

  # The release folder, beside the checkout.
  local wt="$co-train"
  release_folder "$repo" "$co" >/dev/null || exit

  # The train's ID and records.
  local tz started day since id branch d log mark
  mark="$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
  [ "${#mark}" -eq 16 ] || die "couldn't read random bytes from /dev/urandom; run hopper train assemble $repo again."
  tz="$(jq -r .windows.timezone <<<"$s")"
  started="$(now)"
  day="$(local_day "$started" "$tz")"
  # Every look at the day's release PRs goes back to the same time, however long this takes (a Mac
  # may sleep for days). 3 days: a date lasts 50 hours from the first time zone to the last, and
  # windows.timezone can change between two trains of the same date.
  since="$(jq -nr --argjson t "$((started - 259200))" '$t | todate')" || die "couldn't work out the time; run hopper train assemble $repo again."
  free_train_number "$repo" "$wt" "$day" "$since" /dev/null ||
    die "couldn't see on GitHub which trains $repo had today; check your network and access, then run hopper train assemble $repo again."
  id="${day//-/}-$TRAIN_N"
  branch="release/$day-$TRAIN_N"
  d="$(runs_dir "$repo")/$id"
  # Plain mkdir: a folder that is there already is another train's.
  { mkdir -p "$(runs_dir "$repo")" && mkdir "$d"; } || die "can't create $d; run hopper train assemble $repo again."
  log="$d/train.log"
  : >"$log"
  train_busy "$repo" "$id" assemble "train $id: assembling"
  # shellcheck disable=SC2046 # branch names, one per word
  git_origin "$wt" fetch -q origin "$def" $(jq -r '.[].head_branch' <<<"$cars") >>"$log" 2>&1 ||
    die "couldn't fetch $repo's branches; check your network and access."

  # Cars whose branch moved since check are stale: leave them out.
  local car head bh kept="[]"
  while IFS= read -r car; do
    head="$(jq -r .head <<<"$car")"
    bh="$(git -C "$wt" rev-parse -q --verify "refs/remotes/origin/$(jq -r .head_branch <<<"$car")" 2>/dev/null)" || bh=""
    if [ "$bh" = "$head" ]; then
      kept="$(jq -c --argjson c "$car" '. + [$c]' <<<"$kept")"
    else
      printf 'left out %s: its branch moved since the check\n' "$(jq -r .pr <<<"$car")" >>"$log"
    fi
  done < <(jq -c '.[]' <<<"$cars")
  cars="$kept"

  # BASE is the commit the train is built on and tested with, whatever a later fetch brings.
  local base changed="$SETTINGS_PATH changed on $def meanwhile; run hopper train assemble $repo again"
  base="$(git -C "$wt" rev-parse "origin/$def")" || die "can't read origin/$def in $wt."
  same_settings_at "$repo" "$base" "$s" || no_train "$repo" "$id" "$wt" "$branch" "$base" "$notify" "$changed" settings-changed

  # Build: merge cars until there are LIMIT, then run the tests.
  # - A car that conflicts with the default branch is bumped. One that conflicts only with a
  #   car already in this train is left out: merging the default branch in couldn't help yet.
  # - When the tests fail, the last car merged is bumped, and the rest must pass on their own
  #   (a lower LIMIT) before the train is filled again. Adding a new car straight away would
  #   blame it for an older car's fault. But first BASE must pass without any car (BASE_OK).
  # - When the default branch moved during the tests, its new commits are merged in (BUILD is
  #   false for that round), or the train is built again on them, and the tests run again.
  FLAKY="[]"
  local merged="[]" bumped="[]" left_out="[]" with reason tail limit="$per" passed="" set n_merged
  local build=true base_ok=false caught_up=false moves=0 gone="" old pr_gone start
  while :; do
    if [ "$build" = true ]; then
      train_git "$wt" switch -q --discard-changes -C "$branch" "$base" >>"$log" 2>&1 ||
        die "couldn't start $branch from $def at ${base:0:7} in $wt."
      start="$base"
      caught_up=false
      merged="[]"
      left_out="[]"
      while IFS= read -r car; do
        [ -n "$car" ] || continue
        [ "$(jq length <<<"$merged")" -lt "$limit" ] || break
        head="$(jq -r .head <<<"$car")"
        if merge_car "$wt" "$head" "$(car_message "$id" "$car" "$mark")" "$log" "$rules"; then
          [ "$MERGED_BY_RULE" = "[]" ] ||
            printf 'merged by rule in %s: %s\n' "$(jq -r .pr <<<"$car")" "$(jq -r "$JQ_BY_RULE"'by_rule' <<<"$MERGED_BY_RULE")" >>"$log"
          merged="$(printf '%s\n' "$merged" "$car" "$MERGED_BY_RULE" | jq -cn 'input as $m | input as $c | input as $r
            | $m + [$c + {merged_by_rule: $r}]')" || die "couldn't add $(jq -r .pr <<<"$car") to train $id; run hopper train assemble $repo again."
          continue
        fi
        if [ "$merged" != "[]" ]; then
          # git may give a renamed file's new name, whichever of the two renamed it.
          with="$(printf '%s\n' "$CONFLICT_LIST" "$car" "$merged" | jq -rn '
            input as $new | input as $car | input
            | ($new + [$car.files[]? | select(.path as $f | $new | index($f)) | .previous // empty]) as $ps
            | [.[] | select(any(.files[]? | .path, (.previous // empty); . as $f | $ps | index($f))) | .pr]
            | join(", ")')" || die "couldn't work out which car $(jq -r .pr <<<"$car") conflicts with; run hopper train assemble $repo again."
          reason="conflicts with ${with:-the cars before it}${CONFLICT_PATHS:+ in $CONFLICT_PATHS}; it waits for a later train"
          if ! conflicts_alone "$wt" "$base" "$head" "$branch" "$log" "$rules"; then
            printf 'left out %s: %s\n' "$(jq -r .pr <<<"$car")" "$reason" >>"$log"
            left_out="$(jq -c --argjson c "$car" --arg r "$reason" '. + [$c | {pr, item, reason: $r}]' <<<"$left_out")"
            continue
          fi
        fi
        reason="$(jq -r .pr <<<"$car") conflicts with the default branch${CONFLICT_PATHS:+ in $CONFLICT_PATHS}. Bring the branch up to date with the default branch (merge it in; never rebase or force-push), resolve the conflict, run the diff audit again at the new head, and mark it In review again."
        bump_car "$repo" "$id" "$car" "$reason" "$notify" conflict \
          "$(conflict_json "$repo" "$wt" "$base" "$head" "$(jq -c '{real: true, paths: .}' <<<"$CONFLICT_LIST")")"
        bumped="$(jq -c --argjson c "$car" --arg r "$reason" '. + [$c | {pr, item, reason: $r}]' <<<"$bumped")"
        cars="$(jq -c --arg pr "$(jq -r .pr <<<"$car")" 'map(select(.pr != $pr))' <<<"$cars")"
      done < <(jq -c '.[]' <<<"$cars")
      if [ "$(jq length <<<"$merged")" -eq 0 ]; then
        reason="every car was bumped"
        [ -z "$gone" ] || reason="no car is left; merged into $def by hand meanwhile: $gone"
        no_train "$repo" "$id" "$wt" "$branch" "$base" "$notify" "$reason" no-cars
      fi
    fi
    build=true
    n_merged="$(jq length <<<"$merged")"
    set="$(jq -r 'map(.pr) | join(", ")' <<<"$merged")"
    local tlog="$d/tests.log" ok=true
    if [ "$set" != "$passed" ]; then # the same cars again need no second run
      printf -- '--- tests with %s on %s\n' "$set" "${base:0:7}" >>"$log"
      : >"$tlog"
      train_busy "$repo" "$id" assemble "train $id: testing $set" "$(jq -c 'map(.number)' <<<"$merged")"
      run_tests "$wt" "$tlog" "$(jq -c .tests <<<"$s")" "$set" "$d" || ok=false
      train_busy "$repo" "$id" assemble "train $id: assembling"
      cat "$tlog" >>"$log"
    fi
    if [ "$ok" = true ]; then
      passed="$set"
      base_ok=true
      rm -f "$(broken_base_file "$repo")"
      # Room left, and cars not tried yet? Fill the train.
      if [ "$limit" -lt "$per" ] &&
        [ "$(jq length <<<"$cars")" -gt $((n_merged + $(jq length <<<"$left_out"))) ]; then
        limit="$per"
        continue
      fi
      # Full. Did the default branch move while the tests ran?
      retry git_origin "$wt" fetch -q origin "$def" >>"$log" 2>&1 ||
        die "couldn't fetch $repo's $def after the tests; check your network and access, then assemble again."
      old="$base"
      base="$(git -C "$wt" rev-parse "origin/$def")" || die "can't read origin/$def in $wt."
      [ "$base" != "$old" ] || break
      passed="" # whatever passed, passed on the old base
      base_ok=false
      moves=$((moves + 1))
      [ "$moves" -le 2 ] || no_train "$repo" "$id" "$wt" "$branch" "$base" "$notify" \
        "$def kept moving while the train was tested; run hopper train assemble $repo again" base-moved
      printf 'hopper: %s moved to %s while the train was tested; testing again with it.\n' "$def" "${base:0:7}" | tee -a "$log" >&2
      same_settings_at "$repo" "$base" "$s" || no_train "$repo" "$id" "$wt" "$branch" "$base" "$notify" "$changed" settings-changed
      # Cars that someone merged by hand have arrived already.
      pr_gone=""
      while IFS= read -r car; do
        car_merged "$repo" "$wt" "$base" "$car" || continue
        pr_gone="$(jq -r .pr <<<"$car")"
        gone="${gone:+$gone, }$pr_gone"
        printf 'hopper: %s is merged into %s already; the train goes without it.\n' "$pr_gone" "$def" | tee -a "$log" >&2
        cars="$(jq -c --arg pr "$pr_gone" 'map(select(.pr != $pr))' <<<"$cars")"
      done < <(jq -c '.[]' <<<"$cars")
      [ -z "$pr_gone" ] || continue
      # Merge the new commits in. When that conflicts, or the branch was force-pushed, build again
      # on them, which finds the car that conflicts. What the tests changed must not get in the way.
      # No merge rules here: the new build uses them car by car, and so the train's review hears of it.
      if git -C "$wt" merge-base --is-ancestor "$old" "$base" 2>/dev/null &&
        train_git "$wt" reset -q --hard >>"$log" 2>&1 &&
        merge_car "$wt" "$base" "Train $id: $def at ${base:0:7}" "$log" "{}"; then
        build=false
        caught_up=true
      fi
      continue
    fi
    tail="$(tail -n 40 "$tlog")"
    if [ "$base_ok" != true ]; then
      # Nothing has passed on this base yet: is it the cars, or the default branch itself?
      printf -- '--- tests with no car on %s\n' "${base:0:7}" >>"$log"
      : >"$tlog"
      train_git "$wt" switch -q --discard-changes --detach "$base" >>"$log" 2>&1 ||
        die "couldn't check out $def at ${base:0:7} in $wt; see $log."
      train_busy "$repo" "$id" assemble "train $id: testing $def without cars"
      run_tests "$wt" "$tlog" "$(jq -c .tests <<<"$s")" "no car" "$d" || ok=broken
      train_busy "$repo" "$id" assemble "train $id: assembling"
      cat "$tlog" >>"$log"
      if [ "$ok" = broken ]; then
        jq -cn --arg sha "$base" --argjson ready "$ready" '{sha: $sha, ready: $ready}' |
          publish "$(broken_base_file "$repo")" || die "can't write $(broken_base_file "$repo")."
        printf "hopper: the tests' last lines on %s without any car:\n" "$def" >&2
        tail -n 20 "$tlog" | sed 's/^/  /' >&2
        no_train "$repo" "$id" "$wt" "$branch" "$base" "$notify" \
          "the tests fail on $def at ${base:0:7} without any car, so no car was bumped for it; fix $def, or run hopper train assemble $repo again if that was a fluke" base-broken
      fi
      base_ok=true
      rm -f "$(broken_base_file "$repo")"
    fi
    car="$(jq -c '.[-1] | del(.merged_by_rule)' <<<"$merged")"
    reason="The train's tests failed with $(jq -r .pr <<<"$car") added to $(jq -r '.[:-1] | if length == 0 then "the default branch" else map(.pr) | join(", ") end' <<<"$merged"). Bring the branch up to date with the default branch (merge it in), fix it, audit again, and mark it In review again. The tests' last lines:
\`\`\`
$tail
\`\`\`"
    bump_car "$repo" "$id" "$car" "$reason" "$notify" train-tests
    bumped="$(jq -c --argjson c "$car" --arg r "The train's tests failed with it." '. + [$c | {pr, item, reason: $r}]' <<<"$bumped")"
    cars="$(jq -c --arg pr "$(jq -r .pr <<<"$car")" 'map(select(.pr != $pr))' <<<"$cars")"
    limit=$((n_merged - 1))
    [ "$limit" -gt 0 ] || limit="$per"
  done
  jq -r "$JQ_BY_RULE"'.[] | select(.merged_by_rule != [])
    | "merged by rule: \(.pr) in \(.merged_by_rule | by_rule)"' <<<"$merged" >&2
  [ "$left_out" = "[]" ] || jq -r '.[] | "left out: \(.pr) \(.reason)"' <<<"$left_out" >&2
  [ "$FLAKY" = "[]" ] || jq -r '.[] | .with as $w | .tests[] | "flaky test: \(.) (failed once with \($w), then passed)"' <<<"$FLAKY" >&2

  # Push the release branch and open its PR.
  local rhead manifest url pr st plan="" review_id="" was="" tries=0 theirs used
  rhead="$(git -C "$wt" rev-parse HEAD)"
  # The empty lease makes the push create the branch or fail: without it, git would move another
  # train's branch that points at a commit ours contains.
  until git_origin "$wt" push -q -u --force-with-lease="refs/heads/$branch:" origin "$branch" >>"$log" 2>&1; do
    theirs="$(git_origin "$wt" ls-remote origin "refs/heads/$branch" 2>>"$log")" || theirs=""
    theirs="${theirs%%[[:space:]]*}"
    [ -n "$theirs" ] || die "couldn't push $branch to $repo; see $log."
    [ "$theirs" != "$rhead" ] || break # it got there, only the answer was lost
    [ "$tries" -lt 5 ] ||
      die "couldn't push a release branch to $repo: other trains took $((tries + 1)) numbers in a row. Is another machine running its trains? Stop one of them, then run hopper train assemble $repo again."
    tries=$((tries + 1))
    renumber_train
  done
  # Another train may have had this number and be gone again, branch and all, since it was picked.
  # Its PR still shows, and ours isn't open yet.
  used="$(gh_release_branches "$repo" "$since" 2>>"$log")" ||
    die "pushed $branch, but GitHub didn't say whether another train had used the number $id, so no PR was opened. Check your network and access, then run hopper train assemble $repo again; you can delete the branch."
  ! grep -Fxq -- "$branch" <<<"$used" ||
    die "another train already used the number $id, so no PR was opened. Run hopper train assemble $repo again; you can delete the new branch $branch."
  manifest="$(train_manifest "$repo" "$id" "$def" "$base" "$merged" "$bumped" "$left_out" "$was")"
  url="$(gh_pr_create "$repo" "$def" "$branch" "Train $id" "$manifest")" ||
    die "pushed $branch, but couldn't open its PR; open it by hand or run hopper train abandon $repo $id."
  pr="${url##*/}"
  [[ "$pr" =~ ^[0-9]+$ ]] || die "couldn't read the release PR's number from: $url"

  if [ "$reviewed" = true ]; then
    review_id="$(train_review_id "$repo" "$id")"
    plan="${REX_PAIR_PLANS:-$HOME/.claude/plans}/train-$(slug_part "${repo%%/*}")-$(slug_part "${repo##*/}")-$id.md"
    mkdir -p "$(dirname "$plan")" || die "can't create $(dirname "$plan")"
    train_plan "$repo" "$id" "$def" "$base" "$merged" "$manifest" "$s" "$caught_up" | publish "$plan" || die "couldn't write the train's plan $plan."
  fi

  # The cars come on stdin: together, their files can be too long for an argument.
  st="$(printf '%s\n' "$merged" "$bumped" "$left_out" "$FLAKY" | jq -n --arg id "$id" --arg repo "$repo" --arg def "$def" --arg base "$base" --arg head "$rhead" \
    --arg branch "$branch" --argjson pr "$pr" --arg url "$url" --arg wt "$wt" --arg plan "$plan" \
    --arg rid "$review_id" --argjson s "$s" \
    --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
    input as $cars | input as $bumped | input as $left | input as $flaky
    | {id: $id, repo: $repo, status: "open", phase: "assembled", created: $t, updated: $t,
     default_branch: $def, base: $base, release: {branch: $branch, pr: $pr, url: $url, head: $head},
     worktree: $wt, review_id: (if $rid == "" then null else $rid end),
     plan: (if $plan == "" then null else $plan end),
     cars: [$cars[] | {pr, number, url, title, head, head_branch, kind, item, files, merged_by_rule}],
     bumped: [$bumped[] | {pr, item, reason}], left_out: [$left[] | {pr, reason}], settings: $s}
     + (if $flaky == [] then {} else {flaky_tests: $flaky} end)')" || die "couldn't put together the state of train $id for $d/state.json."
  printf '%s\n' "$st" | publish "$d/state.json" || die "couldn't write $d/state.json."
  events_append assembled "$repo" "$repo#$pr" "train $id: $(jq -r 'map(.pr) | join(", ")' <<<"$merged")" "$id" "$notify"
  printf '%s\n' "$merged" "$bumped" "$left_out" "$FLAKY" | jq -n --arg id "$id" --argjson pr "$pr" --arg url "$url" --arg wt "$wt" --arg rid "$review_id" \
    --arg plan "$plan" --arg base "$base" \
    --argjson back "$back" --argjson parked "$parked" '
    input as $cars | input as $bumped | input as $left | input as $flaky
    | {train: $id, release_pr: $pr, url: $url, worktree: $wt, base: $base,
     review_id: (if $rid == "" then null else $rid end), plan: (if $plan == "" then null else $plan end),
     cars: [$cars[].pr], bumped: [$bumped[] | {pr, reason}],
     merged_by_rule: [$cars[] | select(.merged_by_rule != []) | {pr, files: .merged_by_rule}],
     left_out: [$left[] | {pr, reason}], ci_failed: $back.ci_failed, conflicts: $back.conflicts,
     parked: $parked, flaky_tests: $flaky}'
}

# The release PR's body: its cars and what each touches.
# WAS is the numbers it had before, when other trains took them.
train_manifest() { # owner/repo ID DEFAULT BASE CARS BUMPED LEFT-OUT WAS
  printf '%s\n' "$5" "$6" "$7" | jq -rn --arg repo "$1" --arg id "$2" --arg def "$3" --arg base "$4" --arg was "$8" '
    input as $cars | input as $bumped | input as $left |
    "Release train \($id) for \($repo): \($cars | length) car(s) on \($def) at \($base[:7]).",
    "",
    "| Car | Item | Title | Head |", "|---|---|---|---|",
    ($cars[] | "| \(.pr) | \(.item) | \(.title | gsub("\\|"; "/")) | \(.head[:7]) |"),
    "",
    (if ($bumped | length) > 0 then "Bumped: \($bumped | map(.pr) | join(", "))", "" else empty end),
    (if ($left | length) > 0 then "Left for a later train:", ($left[:20][] | "- \(.pr) \(.reason)"),
       (if ($left | length) > 20 then "- and \(($left | length) - 20) more" else empty end), "" else empty end),
    (if $was != "" then "Built as \($was), until another train took that number. Bump comments from then still name it.", "" else empty end),
    ([$cars[] | select((.merged_by_rule // []) != [])]
     | if length > 0 then "Conflicts merged by the repo'"'"'s rules (`trains.merge_rules`):",
         (.[] | "- \(.pr): \(.merged_by_rule | map("\(.path | tojson) (\(.rule))") | join(", "))"), "" else empty end),
    "Built and departed by `hopper train depart`. Each car keeps its own PR; GitHub marks them merged when this merges."'
}

# The train's plan for rex-pair: the cars, the files each touches (a renamed one under both
# names), the overlaps, and each car's own reviewed plan. File names are JSON, so that one with a
# comma in it can't be read as two.
train_plan() { # owner/repo ID DEFAULT BASE CARS MANIFEST SETTINGS CAUGHT-UP
  local car rid f
  jq -r --arg repo "$1" --arg id "$2" --arg def "$3" --arg base "$4" --argjson up "$8" "$JQ_BY_RULE"'
    . as $cars |
    def names: [.files[]? | .path, (.previous // empty)] | unique;
    "# Release train \($id) for \($repo)",
    "",
    "## What to review",
    "",
    "This train merges the cars below onto \($def) at \($base) in one merge each, in this order.",
    (if $up then "\($def) moved while the train was tested, so the release branch also merges \($def) itself, after the cars." else empty end),
    "Each car already passed its own plan review and diff audit. Review them **together**: do",
    "any two conflict in behavior, data, migrations, configuration or shared code, even where",
    "git merged them cleanly? Name the car(s) behind each finding by PR (like \($cars[0].pr)).",
    "The diff audit then reviews the release branch as a whole.",
    "",
    "## Cars",
    "",
    ($cars[] | "- \(.pr) (\(.kind), item \(.item)): \(.title), head \(.head[:7])"),
    "",
    "## Files each car touches",
    "",
    ($cars[] | "- \(.pr): \([.files[]? | if .previous then {path, renamed_from: .previous} else .path end] | tojson)"),
    "",
    ([$cars[] | select((.merged_by_rule // []) != [])]
     | if length > 0 then "## Merged by rule", "",
         "These files conflicted, and hopper merged them by the repo'"'"'s rules:",
         "`rails-schema` takes the higher schema version. No car'"'"'s own audit saw the result, so read",
         "these files as they are on the release branch: is anything lost, doubled or out of place?", "",
         (.[] | "- \(.pr): \(.merged_by_rule | by_rule)"), "" else empty end),
    "## Overlaps",
    "",
    ([$cars[] as $a | $cars[] as $b | select($a.pr < $b.pr)
      | (($a | names) - (($a | names) - ($b | names))) as $both
      | select($both | length > 0) | "- \($a.pr) and \($b.pr): \($both | tojson)"]
     | if length == 0 then "None by file." else .[] end)' <<<"$5"
  train_hold_rule "$7" # SETTINGS, after the manifest
  printf '\n## Each car'"'"'s plan\n'
  while IFS= read -r car; do
    rid="$(jq -r '.review // empty' <<<"$car")"
    printf '\n### %s: %s\n\n' "$(jq -r .pr <<<"$car")" "$(jq -r .title <<<"$car")"
    f=""
    if [ -n "$rid" ]; then
      for f in "${REX_PAIR_PLANS:-$HOME/.claude/plans}"/rex-pair-reviews/*/runs/"$rid"/round-*.plan.md; do :; done
    fi
    if [ -n "$f" ] && [ -f "$f" ]; then
      sed 's/^#/###&/' "$f"
    else
      printf '(No plan copy found for review %s.)\n' "${rid:-?}"
    fi
  done < <(jq -c '.[]' <<<"$5")
}

# ---- depart -------------------------------------------------------------------------------

cmd_train_depart() {
  local repo="" id="" recover="" why
  while [ $# -gt 0 ]; do
    case "$1" in
      --revert | --redeploy)
        [ -z "$recover" ] || [ "$recover" = "${1#--}" ] || usage_error "use either --revert or --redeploy."
        recover="${1#--}"
        shift
        ;;
      --train)
        [ $# -ge 2 ] || usage_error "--train needs a train ID."
        [[ "$2" =~ ^[0-9]{8}-[0-9]+$ ]] || usage_error "--train takes a train ID like 20261210-1: $2"
        id="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for train depart: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train depart takes one owner/repo."
        repo="$1"
        shift
        ;;
    esac
  done
  repo_or_current depart "$repo"
  repo="$REPO_ARG"
  [ -z "$recover" ] || [ -n "$id" ] || usage_error "--$recover needs the train: --train ID."
  train_lock "$repo" depart
  [ -z "$id" ] || state_read "$repo" "$id" >/dev/null || die "no train $id for $repo."
  # An open train goes first: its deploy or rollback doesn't wait for a lane. Cars of a train that is
  # put back ship with it.
  [ "$recover" = redeploy ] || [ -n "$(open_train "$repo")" ] || return_left_cars "$repo"
  [ -n "$id" ] || id="$(open_train "$repo")"
  [ -n "$id" ] || id="$(last_departed "$repo" | jq -r 'select(.status == "revert-failed") | .id')"
  if [ -n "$LEFT_DONE$LEFT_OWED" ]; then
    [ -z "$LEFT_DONE" ] || LEFT_DONE="back from a reverted train: $LEFT_DONE"
    [ -z "$LEFT_OWED" ] || LEFT_OWED="couldn't send back from a reverted train: $LEFT_OWED. Run hopper train depart $repo again in a few minutes"
    if [ -z "$recover" ] && { [ -z "$id" ] || [ "$(state_read "$repo" "$id" | jq -r .status)" != revert-failed ]; }; then
      [ -z "$LEFT_DONE" ] || say "$LEFT_DONE"
      [ -z "$LEFT_OWED" ] || die "$LEFT_OWED."
      return 0
    fi
    [ -z "$LEFT_DONE" ] || printf 'hopper: %s.\n' "$LEFT_DONE" >&2
    [ -z "$LEFT_OWED" ] || printf 'hopper: %s.\n' "$LEFT_OWED" >&2
  fi
  [ -n "$id" ] || nothing "$repo has no open train; run hopper train assemble $repo first."
  local st
  st="$(state_read "$repo" "$id")" || die "no train $id for $repo."
  DLOG="$(runs_dir "$repo")/$id/train.log"
  use_train_env "$(jq -c .settings <<<"$st")"
  case "$(jq -r .status <<<"$st")" in
    open)
      if [ -n "$(jq -r '.unchecked // empty' <<<"$st")" ]; then
        # A merge-only train whose checks never ran: look again, or revert it as the owner asks.
        [ "$recover" != redeploy ] || die "train $id has nothing to deploy; look at its checks again with hopper train depart $repo."
        refresh_ci "$repo" "$id" "$(jq -r .default_branch <<<"$st")"
        if [ "$recover" = revert ]; then
          state_edit "$repo" "$id" '.reverting = true | .failure = "its checks never ran (\(.unchecked)), and the owner asked for the revert" | .failure_reason = "owner-revert" | del(.unchecked)'
          recover=""
        fi
        st="$(state_read "$repo" "$id")"
      fi
      [ -z "$recover" ] || die "train $id is still open; finish it with hopper train depart $repo."
      ;;
    revert-failed) ;;
    reverted) [ -n "$recover" ] || nothing "train $id of $repo is reverted." ;;
    *) nothing "train $id of $repo is $(jq -r .status <<<"$st")." ;;
  esac
  keep_awake
  train_busy "$repo" "$id" depart "train $id: departing"
  if [ "$(jq -r .status <<<"$st")" != open ]; then
    depart_recover "$repo" "$id" "${recover:-check}"
    [ -n "$recover" ] || return 0
    st="$(state_read "$repo" "$id")" # open again
  elif [ -n "$(jq -r '.merge // empty' <<<"$st")" ] && why="$(awake_problem)" && [ -n "$why" ]; then
    printf 'hopper: %s. Train %s has merged, so depart goes on.\n' "$why" "$id" >&2
  fi
  if [ -z "$(jq -r '.merge // empty' <<<"$st")" ] && [ "$(jq -r .phase <<<"$st")" = merge ]; then
    # The merge may have happened before a crash: ask GitHub.
    local ps
    ps="$(gh_pull_state "$repo" "$(jq -r .release.pr <<<"$st")")" || die "can't read the release PR of train $id."
    if [ "$(jq -r .state <<<"$ps")" = MERGED ]; then
      merged_now "$repo" "$id" "$(jq -r .mergeCommit.oid <<<"$ps")"
      st="$(state_read "$repo" "$id")"
    fi
  fi
  if [ -z "$(jq -r '.merge // empty' <<<"$st")" ]; then
    depart_gate "$repo" "$id"
    depart_push_check "$repo" "$id"
    depart_review "$repo" "$id"
    depart_ci "$repo" "$id"
    depart_gate "$repo" "$id" # again, right before the merge: CI may have taken an hour
    depart_merge "$repo" "$id"
  fi
  st="$(state_read "$repo" "$id")"
  if [ "$(jq -r '.reverting // false' <<<"$st")" = true ]; then
    depart_revert "$repo" "$id" "$(jq -r '.failure // "verification failed"' <<<"$st")" \
      "$(jq -r '.failure_reason // ""' <<<"$st")"
  fi
  if [ "$(jq -r '.verified // false' <<<"$st")" = true ] && merge_only "$(jq -c .settings <<<"$st")"; then
    depart_recheck "$repo" "$id"
    st="$(state_read "$repo" "$id")"
  fi
  if [ "$(jq -r '.verified // false' <<<"$st")" != true ]; then
    if merge_only "$(jq -c .settings <<<"$st")"; then
      depart_checks "$repo" "$id"
    else
      depart_deploy_verify "$repo" "$id"
    fi
  fi
  depart_finish "$repo" "$id"
}

# Gate refusals leave the train open; a stale car abandons it.
depart_gate() { # owner/repo ID
  local repo="$1" id="$2" st s stale why
  state_phase "$repo" "$id" gate
  why="$(awake_problem)"
  [ -z "$why" ] || die "train $id can't depart: $why. It stays open."
  train_gate "$repo"
  [ "$(jq -r 'length' <<<"$GATE_HARD")" -eq 0 ] ||
    die "train $id can't depart: $(jq -r 'join("; ")' <<<"$GATE_HARD"). It stays open."
  [ "$(jq -r .window.open <<<"$GATE_JSON")" = true ] ||
    die "train $id can't depart: the deploy window is closed ($(jq -r .window.reason <<<"$GATE_JSON")). It stays open."
  s="$GATE_SETTINGS"
  [ "$(trains_today "$repo" "$s")" -lt "$(budget_today "$repo" "$s")" ] ||
    die "train $id can't depart: today's budget of $(budget_today "$repo" "$s") trains is spent. It stays open."
  st="$(state_read "$repo" "$id")"
  stale="$(printf '%s\n' "$GATE_CARS" "$st" | jq -rn "$JQ_BRIEF"'
    input as $cars | input
    | [.cars[] as $c | ($cars | map(select(.pr == $c.pr)) | .[0]) as $now
     | if $now == null then "\($c.pr) is no longer a car"
       elif $now.head != $c.head then "\($c.pr) moved to \($now.head[:7])"
       elif ($now.ready | not) then "\($c.pr) is no longer ready: \($now.reasons | brief | join("; "))"
       else empty end] | join("; ")')" || die "couldn't check the cars of train $id; run hopper train depart $repo again. It stays open."
  if [ -n "$stale" ]; then
    abandon_train "$repo" "$id" "a car changed: $stale" car-changed
    die "train $id abandoned: $stale. Assemble a new one."
  fi
}

# Could a revert of this train be committed and pushed from here? Does what revert_branch does,
# hooks, signing and all, but pushes with --dry-run. 0 yes, 1 no, 128 origin can't be reached.
rehearse_revert() { # DIR ID BASE HEAD BRANCH LOG
  local b="revert/$2" m i rc=1
  # A revert that was cut off would stop git switch.
  train_git "$1" revert --quit >/dev/null 2>&1 || true
  train_git "$1" reset -q --hard >>"$6" 2>&1 || true
  # The merge as GitHub would make it, then its revert.
  if m="$(train_git "$1" commit-tree -p "$3" -p "$4" -m "Rehearsal of train $2" "$4^{tree}" 2>>"$6")" &&
    train_git "$1" switch -q --discard-changes --no-track -C "$b" "$m" >>"$6" 2>&1 &&
    train_git "$1" revert -m 1 --no-edit "$m" >>"$6" 2>&1 &&
    # What is pushed is the release head: its diff from the default branch is the train's files,
    # as the real revert's is, so hooks limited to changed files run. The branch has no
    # upstream, which hook managers would compare it with.
    train_git "$1" switch -q --discard-changes --no-track -C "$b" "$4" >>"$6" 2>&1; then
    for i in 1 2 3 4; do
      rc=0
      git_origin "$1" push --dry-run -q origin "$b" >>"$6" 2>&1 || rc=$?
      [ "$rc" -eq 128 ] && [ "$i" -lt 4 ] || break
      sleep $((POLL_SECONDS * i))
    done
  fi
  train_git "$1" revert --quit >/dev/null 2>&1 || true
  train_git "$1" reset -q --hard >/dev/null 2>&1 || true
  train_git "$1" switch -q --discard-changes "$5" >/dev/null 2>&1 || true
  [ "$(git -C "$1" symbolic-ref -q --short HEAD)" != "$b" ] ||
    train_git "$1" switch -q --discard-changes --detach "$4" >/dev/null 2>&1 || true
  train_git "$1" branch -q -D "$b" >/dev/null 2>&1 || true
  case "$rc" in 0 | 128) return "$rc" ;; *) return 1 ;; esac
}

# A train whose revert couldn't be pushed doesn't merge. A pass counts for this release head and
# this session's environment, so a slow hook runs once; the next session may lack its tools.
depart_push_check() { # owner/repo ID
  local repo="$1" id="$2" st head mark log rc=0 result=ok why next
  st="$(state_read "$repo" "$id")"
  head="$(jq -r .release.head <<<"$st")"
  mark="$(session_mark)"
  ! jq -e --arg h "$head" --arg m "$mark" '.push_check | .result == "ok" and .head == $h and .session == $m' \
    >/dev/null <<<"$st" || return 0
  log="$(runs_dir "$repo")/$id/push-check.log"
  : >"$log"
  rehearse_revert "$(jq -r .worktree <<<"$st")" "$id" "$(jq -r .base <<<"$st")" "$head" \
    "$(jq -r .release.branch <<<"$st")" "$log" || rc=$?
  { printf -- '--- push check\n' && cat "$log"; } >>"$DLOG"
  case "$rc" in
    0) ;;
    128) result=unreachable ;;
    *) result=refused ;;
  esac
  state_edit "$repo" "$id" '.push_check = {result: $r, head: $h, session: $m, at: $t,
      refusals: (if $r == "ok" then 0 else (.push_check.refusals // 0) + (if $r == "refused" then 1 else 0 end) end),
      announced: (if $r == "ok" then null elif $r == "refused" then $r else (.push_check.announced // $r) end)}' \
    --arg r "$result" --arg h "$head" --arg m "$mark" --argjson t "$(now)"
  [ "$result" != ok ] || return 0
  if [ "$result" = refused ]; then
    why="its revert couldn't be pushed from this session"
    next="Fix the hook, key or tool it names, then run hopper train depart $repo"
  else
    why="git couldn't reach origin to check that its revert could be pushed"
    next="Check the network and this session's access to origin, then run hopper train depart $repo"
  fi
  # Once for each kind of trouble; an outage that the owner let pass must not hide a refusal.
  if [ "$(jq -r '.push_check.announced // empty' <<<"$st")" != "$(state_read "$repo" "$id" | jq -r .push_check.announced)" ]; then
    events_append push-refused "$repo" "$repo#$(jq -r .release.pr <<<"$st")" "$next. Train $id can't depart: $why" "$id" \
      "$(jq -r '.settings.notify.push != false' <<<"$st")"
  fi
  printf 'hopper: the last lines of %s:\n' "$log" >&2
  tail -n 20 "$log" | sed 's/^/  /' >&2
  die "train $id can't depart: $why. It stays open. $next. If the fix is a commit on $(jq -r .default_branch <<<"$st") (the settings' env, say), run hopper train abandon $repo $id and assemble a new train instead."
}

depart_review() { # owner/repo ID
  local repo="$1" id="$2" st rid plans dir why="" first=""
  # No review ID means no review, so a failed read must not look like one.
  local unread="couldn't read whether train $id needs a review; run hopper train depart $repo again."
  st="$(state_read "$repo" "$id")" || die "$unread"
  rid="$(jq -rs 'if length == 1 and (.[0] | type) == "object" then .[0].review_id // empty
    else error("not a state") end' <<<"$st" 2>/dev/null)" || die "$unread"
  [ -n "$rid" ] || return 0
  state_phase "$repo" "$id" review
  plans="${REX_PAIR_PLANS:-$HOME/.claude/plans}/rex-pair-reviews"
  for dir in "$plans"/*/runs/"$rid"; do
    [ -d "$dir" ] || continue
    # The release head is only in the release folder.
    why="$(run_problem "$dir" "$repo" "$(jq -r .release.head <<<"$st")" "$(jq -r .default_branch <<<"$st")" "$(jq -r .worktree <<<"$st")")" ||
      [ -n "$why" ] || why="couldn't check the review"
    if [ -z "$why" ]; then
      keep_findings "$repo" "$id" "$dir"
      return 0
    fi
    [ -n "$first" ] || first="$why"
  done
  die "review train $id first (rex-pair review ID $rid): ${first:-no review found}."
}

depart_ci() { # owner/repo ID
  local repo="$1" id="$2" st s pr n f
  st="$(state_read "$repo" "$id")"
  s="$GATE_SETTINGS"
  state_phase "$repo" "$id" ci
  pr="$(jq -r .release.pr <<<"$st")"
  if wait_ci "$repo" "$pr" "$(jq -c .ci.required <<<"$s")" "$(jq -r '.ci.timeout_minutes // 60' <<<"$s")" "$(jq -r .release.head <<<"$st")"; then
    return 0
  fi
  # Count a failed train against each car; bump those at the limit.
  local why="$WHY_FAILED" limit car c notify
  limit="$(jq -r '.trains.bump_after_failed // 2' <<<"$s")"
  notify="$(jq -r '.notify.push != false' <<<"$s")"
  f="$(repo_dir "$repo")/failures"
  touch "$f"
  while IFS= read -r car; do
    c="$(jq -r .pr <<<"$car")"
    n="$(awk -v p="$c" '$1 == p {print $2}' "$f")"
    n=$((${n:-0} + 1))
    {
      awk -v p="$c" '$1 != p' "$f"
      printf '%s %s\n' "$c" "$n"
    } | publish "$f"
    if [ "$n" -ge "$limit" ]; then
      bump_car "$repo" "$id" "$car" "$c was in $n trains whose CI failed (last: $why). Bring the branch up to date with the default branch (merge it in), check CI on its own PR, audit again, and mark it In review again." "$notify" train-ci
      { awk -v p="$c" '$1 != p' "$f"; } | publish "$f"
    fi
  done < <(jq -c '.cars[]' <<<"$st")
  abandon_train "$repo" "$id" "$why" ci
  die "train $id abandoned: $why."
}

merged_now() { # owner/repo ID MERGE-SHA
  local tz
  tz="$(state_read "$1" "$2" | jq -r .settings.windows.timezone)"
  state_edit "$1" "$2" '.merge = $m | .merged_at = $t | .merged_day = $d' --arg m "$3" \
    --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg d "$(local_day "$(now)" "$tz")"
}

depart_merge() { # owner/repo ID
  local repo="$1" id="$2" st before ps m text
  st="$(state_read "$repo" "$id")"
  before="$(gh_branch_head "$repo" "$(jq -r .default_branch <<<"$st")")" && [ -n "$before" ] ||
    die "can't read $repo's default branch head; train $id stays open."
  # The default branch must not have moved since assembly: the release branch was tested on it.
  [ "$before" = "$(jq -r .base <<<"$st")" ] || {
    abandon_train "$repo" "$id" "the default branch moved since assembly" base-moved
    die "train $id abandoned: the default branch moved since it was assembled. Assemble a new one."
  }
  state_edit "$repo" "$id" '.before = $b' --arg b "$before"
  state_phase "$repo" "$id" merge
  if [ "$(jq -r '.merge_announced // false' <<<"$st")" != true ]; then # once, however often it's tried
    text="train $id is merging and deploying; don't merge by hand until it ships"
    ! merge_only "$(jq -c .settings <<<"$st")" ||
      text="train $id is merging; don't merge by hand until its checks on $(jq -r .default_branch <<<"$st") are done"
    events_append merging "$repo" "$repo#$(jq -r .release.pr <<<"$st")" "$text" "$id" \
      "$(jq -r '.settings.notify.push != false' <<<"$st")"
    state_edit "$repo" "$id" '.merge_announced = true'
  fi
  if ! gh_pr_merge "$repo" "$(jq -r .release.pr <<<"$st")" "$(jq -r .release.head <<<"$st")" >>"$DLOG" 2>&1; then
    # Back before merge only when GitHub says the PR is still open; otherwise a rerun checks.
    ps="$(gh_pull_state "$repo" "$(jq -r .release.pr <<<"$st")")" || ps=""
    [ "$(jq -r '.state // empty' <<<"$ps" 2>/dev/null)" != OPEN ] || state_phase "$repo" "$id" ci
    die "GitHub refused to merge train $id's PR; see $DLOG. The train stays open."
  fi
  ps="$(gh_pull_state "$repo" "$(jq -r .release.pr <<<"$st")")" || ps=""
  m="$(jq -r '.mergeCommit.oid // empty' <<<"$ps" 2>/dev/null)"
  [ -n "$m" ] || die "merged train $id, but couldn't read its merge commit; run hopper train depart $repo again."
  merged_now "$repo" "$id" "$m"
  say "merged train $id into $(jq -r .default_branch <<<"$st") as ${m:0:7}"
}

# SHA is deployed. So a second try of it whose end an interrupted depart missed has worked.
deploy_done() { # owner/repo ID SHA
  state_edit "$1" "$2" '.deployed = true
    | if .deploy_retry.sha == $sha and .deploy_retry.result == null then .deploy_retry.result = "success" else . end' --arg sha "$3"
}

depart_deploy_verify() { # owner/repo ID
  local repo="$1" id="$2" st s m def wt target deployed head
  st="$(state_read "$repo" "$id")"
  s="$(jq -c .settings <<<"$st")"
  m="$(jq -r .merge <<<"$st")"
  def="$(jq -r .default_branch <<<"$st")"
  wt="$(jq -r .worktree <<<"$st")"
  deployed="$(jq -r '.deployed // false' <<<"$st")"
  REDEPLOY="$(jq -r '.redeploy // false' <<<"$st")"
  target="$(jq -r '.deploying // .merge' <<<"$st")" # a newer head, if an earlier run got that far
  # Not for a redeploy: production may show the commit from the first time.
  if [ "$deployed" != true ] && [ "$REDEPLOY" != true ] && [ "$(jq -r .phase <<<"$st")" = deploy ] &&
    wait_live "$(jq -r .deploy.verify.version_url <<<"$s")" "$target" 0 "$def" "$wt"; then
    deployed=true # an interrupted deploy that finished
    deploy_done "$repo" "$id" "$target"
  fi
  while :; do
    if [ "$deployed" != true ]; then
      state_phase "$repo" "$id" deploy
      deploy_current "$repo" "$id" "$s" "$target" "$wt" "$def" ||
        depart_revert "$repo" "$id" "deploy failed: $WHY_FAILED" deploy
      target="$DEPLOYED_SHA"
      deploy_done "$repo" "$id" "$target"
    fi
    state_phase "$repo" "$id" verify
    ! verify_sha "$s" "$target" "$def" "$wt" || break # the commit deployed, not the merge
    # A deploy that stepped aside for a newer push can also finish without an error.
    if [ "$VERSION_MISSING" = true ] && head="$(newer_head "$repo" "$def" "$target" "$wt")"; then
      say "${target:0:7} never went live, but $def has moved on to ${head:0:7}; deploying that"
      target="$head"
      deployed=false
      state_edit "$repo" "$id" '.deployed = false | .deploying = $h' --arg h "$head"
      continue
    fi
    depart_revert "$repo" "$id" "verification failed: $WHY_FAILED" verification
  done
  state_edit "$repo" "$id" '.verified = true | .live = $l' --arg l "$LIVE_SHA"
  if [ "$LIVE_SHA" = "$m" ]; then
    say "train $id is live at ${m:0:7}"
  else
    say "train $id is live in ${LIVE_SHA:0:7}, a newer commit of $def that contains ${m:0:7}"
  fi
}

# DIR on branch revert/ID: DEFAULT with MERGE reverted, pushed. One already on origin is used as
# it is: an earlier try pushed it, and another couldn't be pushed over it.
revert_branch() { # DIR ID DEFAULT MERGE
  local b="revert/$2" i rc
  retry fetch_origin "$1" "$DLOG" || return 1
  for i in 1 2 3 4; do
    rc=0
    git_origin "$1" ls-remote --exit-code origin "refs/heads/$b" >>"$DLOG" 2>&1 || rc=$?
    case "$rc" in 0 | 2) break ;; esac # there, or certainly not; anything else is no answer
    [ "$i" -eq 4 ] || sleep $((POLL_SECONDS * i))
  done
  case "$rc" in
    0)
      retry git_origin "$1" fetch -q origin "$b" >>"$DLOG" 2>&1 &&
        train_git "$1" switch -q --discard-changes -C "$b" FETCH_HEAD >>"$DLOG" 2>&1
      ;;
    2)
      train_git "$1" switch -q --discard-changes -C "$b" "origin/$3" >>"$DLOG" 2>&1 &&
        train_git "$1" revert -m 1 --no-edit "$4" >>"$DLOG" 2>&1 &&
        retry push_branch "$1" "$b"
      ;;
    *) return 1 ;;
  esac
}

push_branch() { git_origin "$1" push -q -u origin "$2" >>"$DLOG" 2>&1; } # DIR BRANCH

# Open the revert PR, unless GitHub has it: the answer to an earlier try may have got lost.
open_revert_pr() { # owner/repo ID DEFAULT BODY
  ! find_revert_pr "$1" "$2" "$3" || [ -z "$REVERT_PR" ] || return 0
  gh_pr_create "$1" "$3" "revert/$2" "Revert train $2" "$4" >>"$DLOG" 2>&1 || true
  find_revert_pr "$1" "$2" "$3" && [ -n "$REVERT_PR" ]
}

# Look on GitHub for the train's revert PR, merged or open. Sets REVERT_PR to its JSON, or ""
# when there is none, and records it in the train's state. Fails when GitHub doesn't answer.
REVERT_PR=""
find_revert_pr() { # owner/repo ID DEFAULT
  REVERT_PR="$(gh_pr_for_branch "$1" "revert/$2" "$3" 2>>"$DLOG")" || {
    REVERT_PR=""
    return 1
  }
  [ -z "$REVERT_PR" ] || state_edit "$1" "$2" '.revert_pr = $p.number | .revert_head = $p.headRefOid' --argjson p "$REVERT_PR"
}

# Merge a PR. A merge whose answer got lost counts.
merge_or_merged() { # owner/repo PR HEAD
  gh_pr_merge "$1" "$2" "$3" >>"$DLOG" 2>&1 ||
    [ "$(gh_pull_state "$1" "$2" 2>>"$DLOG" | jq -r '.state // empty' 2>/dev/null)" = MERGED ]
}

# Roll back, revert, stop departures, send the cars back. Exits 1.
# CODE is WHY in one word, for the event. It stays in the train's state for a revert that is resumed.
depart_revert() { # owner/repo ID WHY CODE
  local repo="$1" id="$2" why="$3" st s m before def wt notify rb ok=false rpr rm="" since unmerged only=false again=false
  REDEPLOY=false
  st="$(state_read "$repo" "$id")"
  s="$(jq -c .settings <<<"$st")"
  m="$(jq -r .merge <<<"$st")"
  before="$(jq -r .before <<<"$st")"
  def="$(jq -r .default_branch <<<"$st")"
  wt="$(jq -r .worktree <<<"$st")"
  notify="$(jq -r '.notify.push != false' <<<"$s")"
  ! merge_only "$s" || only=true
  state_edit "$repo" "$id" '.reverting = true | .failure = $w | .failure_reason = $c | del(.unchecked)' \
    --arg w "$why" --arg c "$4"
  state_phase "$repo" "$id" revert
  (write_stop "$repo" "train $id failed: $why") >/dev/null 2>&1 ||
    printf "hopper: couldn't stop %s; run hopper train stop %s.\n" "$repo" "$repo" >&2
  events_append stopped "$repo" "" "departures stopped: train $id failed: $why" "$id" "$notify" "$(event_reason "$4")"

  # 1. Roll back to the commit before the train, when the settings say how. A merge-only train has
  # nothing to roll back, but someone may have reverted it already.
  if [ "$only" = true ]; then
    reverted_by "$repo" "$st" ||
      die "couldn't fetch $repo to revert train $id; run hopper train depart $repo again to finish the revert."
    rm="$REVERTED_BY"
    if [ -n "$rm" ]; then
      state_edit "$repo" "$id" '.revert_merge = $m' --arg m "$rm"
      rpr="$(jq -r '.revert_pr // empty' <<<"$st")"
      [ -z "$rpr" ] || drop_revert_pr "$repo" "$id" "$rpr"
    else
      # A revert noted before may be gone again; its PR is asked below.
      state_edit "$repo" "$id" 'del(.revert_merge)'
    fi
    st="$(state_read "$repo" "$id")"
  fi
  rb="$(jq -c 'if .deploy.none then null elif .deploy.rollback then .deploy.rollback
    elif any(.deploy.command[]; contains("{sha}")) then .deploy.command else null end' <<<"$s")"
  if [ "$(jq -r '.rolled_back // false' <<<"$st")" != true ] && [ "$rb" != null ]; then
    since="$(now)"
    if checkout_sha "$wt" "$before" "$DLOG" && run_commands "$wt" "$DLOG" "[$rb]" "$before"; then
      ! wait_version "$(jq -r .deploy.verify.version_url <<<"$s")" "$before" "$(jq -r '.deploy.timeout_minutes // 30' <<<"$s")" || ok=true
    else
      # The command failed, but the rollback may be going on without it. The train's own runs
      # count too: one that is still deploying would undo the rollback.
      ! settle_deploy "$repo" "$s" "$before" "$m" "$since" "$def" rollback "$rb" "$wt" || ok=true
    fi
    [ "$ok" != true ] || state_edit "$repo" "$id" '.rolled_back = true'
  elif [ "$(jq -r '.rolled_back // false' <<<"$st")" = true ]; then
    ok=true
  fi

  # 2. A revert PR on the default branch, merged once its CI is green.
  rpr="$(jq -r '.revert_pr // empty' <<<"$st")"
  if [ -z "$rpr" ] && [ -z "$rm" ]; then
    if retry find_revert_pr "$repo" "$id" "$def" && {
      [ -n "$REVERT_PR" ] || { revert_branch "$wt" "$id" "$def" "$m" &&
        retry open_revert_pr "$repo" "$id" "$def" "Train $id failed after $([ "$only" = true ] && echo merging || echo deploying): $why. This reverts its merge ${m:0:7}."; }
    }; then
      rpr="$(jq -r .number <<<"$REVERT_PR")"
    else
      printf 'hopper: could not open the revert PR for train %s; see %s\n' "$id" "$DLOG" >&2
    fi
  fi
  if [ -n "$rpr" ]; then
    st="$(state_read "$repo" "$id")"
    rm="$(jq -r '.revert_merge // empty' <<<"$st")"
    if [ -z "$rm" ]; then # merged before an interruption?
      rm="$(gh_pull_state "$repo" "$rpr" | jq -r 'select(.state == "MERGED") | .mergeCommit.oid // empty')" || rm=""
      if [ "$only" = true ] && [ -n "$rm" ] && ! revert_holds "$repo" "$st" "$rm" "$rpr"; then
        printf "hopper: the revert PR #%s was merged in %s, but %s holds the train again.\n" "$rpr" "${rm:0:7}" "$def" >&2
        rm="" again=true
      fi
      [ -z "$rm" ] || state_edit "$repo" "$id" '.revert_merge = $m' --arg m "$rm"
    fi
    if [ -z "$rm" ] && [ "$again" = false ]; then
      unmerged=""
      if ! wait_ci "$repo" "$rpr" "$(train_ci "$st" | jq -c .required)" "$(train_ci "$st" | jq -r '.timeout_minutes // 60')" "$(jq -r .revert_head <<<"$st")"; then
        unmerged="$WHY_FAILED"
      fi
      # CI can take an hour: someone may have reverted the train by now.
      if [ "$only" = true ]; then
        if ! reverted_by "$repo" "$st"; then
          unmerged="couldn't fetch $repo to see whether the train is still on $def"
        elif [ -n "$REVERTED_BY" ]; then
          rm="$REVERTED_BY"
          unmerged=""
          state_edit "$repo" "$id" '.revert_merge = $m' --arg m "$rm"
          drop_revert_pr "$repo" "$id" "$rpr"
          rpr="$(state_read "$repo" "$id" | jq -r '.revert_pr // empty')"
        fi
      fi
      if [ -n "$unmerged" ] || [ -n "$rm" ]; then
        :
      elif ! retry merge_or_merged "$repo" "$rpr" "$(jq -r .revert_head <<<"$st")"; then
        unmerged="GitHub refused the merge (see the train log)"
      else
        rm="$(gh_pull_state "$repo" "$rpr" | jq -r '.mergeCommit.oid // empty')" || rm=""
        if [ -z "$rm" ] && [ "$only" = true ] && reverted_by "$repo" "$st"; then rm="$REVERTED_BY"; fi
        [ -z "$rm" ] || state_edit "$repo" "$id" '.revert_merge = $m' --arg m "$rm"
      fi
      [ -z "$unmerged" ] || printf "hopper: the revert PR #%s wasn't merged: %s.\n" "$rpr" "$unmerged" >&2
    fi
  fi
  # For a merge-only train, the merged revert is the whole way back.
  [ "$only" != true ] || [ -z "$rm" ] || ok=true
  # With no rollback, production gets back to a good state only by deploying the revert.
  if [ "$ok" != true ] && [ -n "$rm" ]; then
    if deploy_current "$repo" "$id" "$s" "$rm" "$wt" "$def" &&
      wait_live "$(jq -r .deploy.verify.version_url <<<"$s")" "$rm" "$(jq -r '.deploy.timeout_minutes // 30' <<<"$s")" "$def" "$wt"; then
      ok=true
    fi
  fi

  # 3. The cars go back. The merge closed their issues after the board was read, so read it
  # again (in revert_car): an issue believed open wouldn't be reopened.
  reload_project
  local car told="" how
  how="reverted in ${rm:0:7}"
  [ -z "$rpr" ] || how="revert PR #$rpr merged"
  if [ "$only" = true ]; then
    told="was merged, but $why. It is reverted in ${rm:0:7}. The failure may not be this car's fault."
    [ -n "$rm" ] || told="was merged, but $why. When it failed, its revert${rpr:+ (PR #$rpr)} wasn't merged yet and needed the owner, so $def still held it. The failure may not be this car's fault."
  fi
  if [ "$(jq -r '.cars_returned // false' <<<"$st")" != true ]; then
    while IFS= read -r car; do return_car "$repo" "$id" "$car" "$notify" "$told"; done < <(
      # Not those that went back before.
      jq -c '(.returned // []) as $r | .cars[] | select(.number as $n | $r | index($n) | not)' <<<"$st"
    )
    state_edit "$repo" "$id" '.cars_returned = ((.unreturned // []) == [])'
    note_left_cars "$repo" "$id"
  fi
  # An event keeps only its first 200 characters, so what to do comes before why.
  local text event
  text="train $id failed ($why)"
  if [ "$only" = true ] && [ "$ok" = true ]; then
    text="$text; $how"
    event="train $id: $how. Departures are stopped; the owner runs hopper train start $repo. It failed: $why"
  elif [ "$only" = true ]; then
    text="$text and could NOT be reverted${rpr:+ (revert PR #$rpr)}: $def still holds it"
    event="train $id could NOT be reverted${rpr:+ (PR #$rpr)}; $def still holds it. The owner must act now: hopper train report $repo $id. It failed: $why"
  elif [ "$ok" = true ]; then
    text="$text and was rolled back"
    if [ -n "$rm" ]; then
      text="$text; revert PR #$rpr merged"
      event="train $id was rolled back and revert PR #$rpr merged. Departures are stopped; the owner runs hopper train start $repo. It failed: $why"
    else
      text="$text; the revert PR${rpr:+ #$rpr} needs the owner (not merged). $(ways_on "$repo" "$id" "$def")"
      event="train $id was rolled back, but $def still holds it: revert it or redeploy it, see hopper train report $repo $id. Departures are stopped. It failed: $why"
    fi
  else
    text="$text and production could NOT be shown back on a good commit${rpr:+ (revert PR #$rpr)}"
    event="train $id: production could NOT be shown back on a good commit. The owner must act now. Check again: hopper train depart $repo --train $id. It failed: $why"
  fi
  if [ "$ok" = true ]; then
    state_edit "$repo" "$id" '.status = "reverted" | .reverting = false | .failed_at //= $t' \
      --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    events_append reverted "$repo" "$repo#$(jq -r .release.pr <<<"$st")" "$event" "$id" "$notify"
  else
    state_edit "$repo" "$id" '.status = "revert-failed" | .reverting = false | .failed_at //= $t' \
      --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    events_append revert-failed "$repo" "$repo#$(jq -r .release.pr <<<"$st")" "$event" "$id" "$notify"
    write_report "$repo" "$id"
    [ "$only" != true ] || die "$text. Departures for $repo are stopped. $(ways_on_merged "$repo" "$id")."
    die "$text. Departures for $repo are stopped. When nothing is deploying any more, check production again with hopper train depart $repo --train $id."
  fi
  write_report "$repo" "$id"
  die "$text. Departures for $repo are stopped."
}

# The ways on for a train whose revert isn't merged: production is back on the commit before it,
# and the default branch still holds it.
ways_on() { # owner/repo ID DEFAULT
  printf '%s still holds the train. Revert it: hopper train depart %s --train %s --revert. Or put it back: hopper train start %s, then hopper train depart %s --train %s --redeploy' \
    "$3" "$1" "$2" "$1" "$1" "$2"
}

# The ways on for a merge-only train that couldn't be reverted.
ways_on_merged() { # owner/repo ID
  printf 'Fix the revert PR and try again: hopper train depart %s --train %s --revert. If you reverted it by hand, record that: hopper train depart %s --train %s' \
    "$1" "$2" "$1" "$2"
}

# Refuse a redeploy that the owner must prepare first. They had to start departures to ask for it,
# and the default branch still holds the train, so stop them again: the next train would deploy it.
refuse_redeploy() { # owner/repo ID WHY WHAT-TO-DO
  local stopped="Departures are stopped again."
  (stop_departures "$1" "train $2 can't be redeployed: $3" redeploy-refused) >/dev/null 2>&1 ||
    stopped="Departures couldn't be stopped; run hopper train stop $1 now."
  die "train $2 can't be redeployed: $3. Nothing was deployed. $stopped $4."
}

# After a failed train: MODE check looks at production again and records a rollback that worked
# after all; revert and redeploy reopen the train so that depart finishes it that way.
depart_recover() { # owner/repo ID check|revert|redeploy
  local repo="$1" id="$2" mode="$3" st s m before def wt url rpr rm ps why runs since notify cmd off=false rc only=false
  st="$(state_read "$repo" "$id")"
  s="$(jq -c .settings <<<"$st")"
  m="$(jq -r .merge <<<"$st")"
  before="$(jq -r .before <<<"$st")"
  def="$(jq -r .default_branch <<<"$st")"
  wt="$(jq -r .worktree <<<"$st")"
  url="$(jq -r .deploy.verify.version_url <<<"$s")"
  notify="$(jq -r '.notify.push != false' <<<"$s")"
  [ "$(last_departed "$repo" | jq -r .id)" = "$id" ] ||
    die "a later train of $repo has left since train $id; it can't be finished any more."
  [ -z "$(open_train "$repo")" ] || die "train $(open_train "$repo") of $repo is open; depart or abandon it first."

  # Is the revert merged? GitHub knows better than the state: the owner may have pushed to the
  # revert PR since, or closed it.
  rpr="$(jq -r '.revert_pr // empty' <<<"$st")"
  rm="$(jq -r '.revert_merge // empty' <<<"$st")"
  # A merge-only train has no production to ask, so a revert noted before is looked up again.
  ! merge_only "$s" || { only=true && rm=""; }
  if [ -z "$rm" ]; then
    find_revert_pr "$repo" "$id" "$def" || die "can't tell whether train $id has a revert PR; try again when GitHub answers."
    if [ -n "$REVERT_PR" ]; then
      rpr="$(jq -r .number <<<"$REVERT_PR")"
    elif [ -n "$rpr" ]; then # closed without merging: a revert needs a new one
      rpr=""
      state_edit "$repo" "$id" 'del(.revert_pr, .revert_head)'
    fi
  fi
  if [ -n "$rpr" ] && [ -z "$rm" ]; then
    ps="$(gh_pull_state "$repo" "$rpr")" && [ -n "$ps" ] || die "can't read the revert PR #$rpr; try again when GitHub answers."
    rm="$(jq -r 'select(.state == "MERGED") | .mergeCommit.oid // empty' <<<"$ps")"
    [ "$only" != true ] || [ -z "$rm" ] || revert_holds "$repo" "$st" "$rm" "$rpr" || rm=""
  fi
  if [ "$only" = true ] && [ -z "$rm" ]; then
    reverted_by "$repo" "$st" || die "couldn't fetch $repo; check your network and try again."
    rm="$REVERTED_BY"
    [ -z "$rm" ] || [ -z "$rpr" ] || drop_revert_pr "$repo" "$id" "$rpr"
  fi
  if [ "$mode" = revert ] && [ -n "$rm" ] && [ "$(jq -r .status <<<"$st")" = reverted ]; then
    nothing "the revert of train $id is already merged."
  fi
  [ "$mode" != redeploy ] || [ -z "$rm" ] ||
    die "the revert of train $id is merged, so $def no longer holds it; bring its changes back with new PRs."
  if [ "$mode" = redeploy ] && [ "$only" = false ]; then
    train_gate "$repo"
    [ "$GATE_HARD" = "[]" ] || die "train $id can't be redeployed: $(jq -r 'join("; ")' <<<"$GATE_HARD")."
    why="$(awake_problem)"
    [ -z "$why" ] || die "train $id can't be redeployed: $why."
    fetch_origin "$wt" "$DLOG" || die "couldn't fetch $repo; check your network and try again."
    git -C "$wt" merge-base --is-ancestor "$m" "refs/remotes/origin/$def" 2>/dev/null ||
      die "$def of $repo doesn't contain train $id's merge ${m:0:7}; it can't be redeployed."
  fi

  if [ "$only" = true ]; then
    [ "$mode" != redeploy ] ||
      die "train $id has nothing to deploy. To keep it, close its revert PR, run hopper shipped ITEM --commit ${m:0:7} --merged for each of its items, then hopper train start $repo."
    if [ "$mode" = revert ]; then
      refresh_ci "$repo" "$id" "$def"
      state_edit "$repo" "$id" '.status = "open" | .reverting = true
        | if $rm == "" then del(.revert_merge) else .revert_merge = $rm end' --arg rm "$rm"
      return 0
    fi
    [ -n "$rm" ] || die "train $id is still revert-failed: $def still holds it. The owner must act now. $(ways_on_merged "$repo" "$id")."
    state_edit "$repo" "$id" '.status = "reverted" | .revert_merge = $rm' --arg rm "$rm"
    write_report "$repo" "$id"
    events_append reverted "$repo" "$repo#$(jq -r .release.pr <<<"$st")" \
      "train $id is reverted after all, in ${rm:0:7}. Departures are stopped; the owner runs hopper train start $repo" "$id" "$notify"
    say "train $id is reverted, in ${rm:0:7}. The owner runs hopper train start $repo."
    return 0
  fi

  # Never over a deploy or rollback that is still going: it would change production afterwards.
  since="$(jq -r '.merged_at | fromdateiso8601' <<<"$st")"
  runs="$(gh_runs_since "$repo" "$def" "$since" "$m" 2>>"$DLOG")" ||
    die "can't read $repo's workflow runs, so a deploy may still be going; nothing was changed. Try again."
  why="$(jq -r "$JQ_DEPLOY_RUNS"' | map(select(.status != "completed") | .name // .path) | unique | join(", ")' <<<"$runs")" ||
    die "can't read $repo's workflow runs, so a deploy may still be going; nothing was changed. Try again."
  [ -z "$why" ] || die "a workflow run of $repo hasn't finished ($why); nothing was changed. Try again when it has."

  if [ "$mode" = redeploy ]; then
    # Only a change of production proves a run that can't be matched, so it must be off the train.
    cmd="$(jq -c .deploy.command <<<"$s")"
    if command_dispatches "$cmd" && [ -z "$(command_workflow "$repo" "$cmd" "$def")" ]; then
      rc=0
      off_commit "$url" "$m" "$def" "$wt" || rc=$?
      case "$rc" in
        0) off=true ;;
        1) refuse_redeploy "$repo" "$id" "production already shows it, and hopper can't match the runs of its deploy command, so nothing would prove a new deploy" \
          "Put production back on ${before:0:7} yourself (run your rollback command, or deploy that commit), then run hopper train start $repo and this command again. For later trains, let deploy.command name a workflow's .yml file in $repo, without another --ref or -R" ;;
        *) refuse_redeploy "$repo" "$id" "hopper can't tell what production is on from $url, and can't match the runs of its deploy command" \
          "When the URL answers, run hopper train start $repo and this command again" ;;
      esac
    fi
    # An earlier rollback says nothing about this deploy, so every result starts over.
    state_edit "$repo" "$id" '.status = "open" | .redeploy = true | .redeploy_off = $off | .rolled_back = false
      | .reverting = false | .deployed = false | .verified = false | del(.deploying, .live, .failure, .failure_reason)
      | del(.stops.deploy, .stops.verify, .stops.revert, .stops.finish, .failed_at)
      | del(.unreturned, .return_tries)' --argjson off "$off" # they ship, or another revert returns them
    say "putting train $id back: deploying ${m:0:7} again"
    return 0
  fi

  # What is production on?
  local i good=""
  for i in 1 2 3 4; do
    if probe_version "$url" "$before"; then
      good="$before"
    elif [ -n "$rm" ] && probe_live "$url" "$rm" "$def" "$wt"; then
      good="$LIVE_SHA"
    fi
    [ -z "$good$VERSION_BODY" ] && [ "$i" -lt 4 ] || break
    sleep $((POLL_SECONDS * i))
  done
  if [ "$mode" = revert ]; then
    state_edit "$repo" "$id" '.status = "open" | .reverting = true | .rolled_back = $ok
      | if $rm == "" then . else .revert_merge = $rm end' --argjson ok "$([ -n "$good" ] && echo true || echo false)" --arg rm "$rm"
    return 0
  fi
  if [ -z "$good" ]; then
    why="$url shows neither ${before:0:7} nor the revert"
    [ -n "$VERSION_BODY" ] || why="$url doesn't answer"
    ! probe_version "$url" "$m" || why="production is still on the train (${m:0:7})"
    die "train $id is still revert-failed: $why. The owner must act now: $(ways_on "$repo" "$id" "$def")."
  fi
  state_edit "$repo" "$id" '.status = "reverted" | .rolled_back = true
    | if $rm == "" then . else .revert_merge = $rm end' --arg rm "$rm"
  write_report "$repo" "$id"
  if [ -n "$rm" ]; then
    why="the revert PR #$rpr is merged. The owner runs hopper train start $repo"
  else
    why="$(ways_on "$repo" "$id" "$def")"
  fi
  events_append reverted "$repo" "$repo#$(jq -r .release.pr <<<"$st")" \
    "train $id: production is back on ${good:0:7} after all$([ -n "$rm" ] || printf ', but %s still holds the train: revert it or redeploy it' "$def"); see hopper train report $repo $id" "$id" "$notify"
  say "train $id: production is back on ${good:0:7}; $why."
}

depart_finish() { # owner/repo ID
  local repo="$1" id="$2" st s m def wt notify car item live rpr only=false out by went how args rc
  st="$(state_read "$repo" "$id")"
  s="$(jq -c .settings <<<"$st")"
  m="$(jq -r .merge <<<"$st")"
  def="$(jq -r .default_branch <<<"$st")"
  wt="$(jq -r .worktree <<<"$st")"
  notify="$(jq -r '.notify.push != false' <<<"$s")"
  ! merge_only "$s" || only=true
  # Cars that someone took out again by hand aren't on the default branch: they don't ship.
  out="$(jq -c '.reverted_cars // []' <<<"$st")"
  state_phase "$repo" "$id" finish
  if [ "$(jq -r '.items_shipped // false' <<<"$st")" != true ]; then
    # The loaded board can be from before CI and the deploy: read it again, so train_shipped has
    # the holds made since. The old one will do if that fails.
    refresh_project 2>>"$DLOG" || true
    while IFS= read -r car; do
      item="$(jq -r .item <<<"$car")"
      by="$(jq -r --argjson c "$car" '.[] | select(.number == $c.number) | .by' <<<"$out")"
      if [ -n "$by" ]; then
        # Once: a lane may have it again by now.
        ! jq -e --argjson c "$car" '(.returned // []) | index($c.number)' >/dev/null <<<"$st" || continue
        return_car "$repo" "$id" "$car" "$notify" "was merged, and this car was reverted by hand in ${by:0:7}; the rest of the train stays."
        continue
      fi
      args=(--commit "$m")
      [ "$only" != true ] || args+=(--merged)
      rc=0
      (train_shipped "$item" "${args[@]}") >>"$DLOG" 2>&1 || rc=$?
      stop_if_interrupted "$rc"
      [ "$rc" -eq 0 ] ||
        printf "hopper: couldn't mark %s shipped; run hopper shipped %s %s.\n" "$item" "$item" "${args[*]}" >&2
    done < <(jq -c '.cars[]' <<<"$st")
    state_edit "$repo" "$id" '.items_shipped = true'
    note_left_cars "$repo" "$id"
  fi
  drop_shipped_left_cars "$repo" "$id" "$(jq -c --argjson out "$out" '[.cars[] | select(.number as $n | any($out[]; .number == $n) | not) | {item}]' <<<"$st")"
  if [ "$(jq 'has("post_deploy")' <<<"$s")" = true ] && [ "$(jq -r '.post_deployed // false' <<<"$st")" != true ]; then
    # From a checkout of the live (or checked) commit, which may be newer than the merge.
    live="$(jq -r '.live // .checked // .merge' <<<"$st")"
    if ! checkout_sha "$wt" "$live" "$DLOG" || ! run_commands "$wt" "$DLOG" "$(jq -c .post_deploy <<<"$s")" "$live"; then
      events_append post-deploy-failed "$repo" "" "train $id shipped, but a post-deploy command failed; see hopper train report $repo $id" "$id" "$notify"
    fi
    state_edit "$repo" "$id" '.post_deployed = true'
  fi
  # After a redeploy, the revert PR isn't wanted any more.
  rpr="$(jq -r '.revert_pr // empty' <<<"$st")"
  if [ -n "$rpr" ]; then
    gh_pr_close "$repo" "$rpr" "Train $id was deployed again and shipped, so it isn't reverted." 2>>"$DLOG" ||
      printf "hopper: couldn't close the revert PR #%s; close it by hand.\n" "$rpr" >&2
  fi
  # Branches: the cars' and the release branch on origin (never the default), then local.
  while IFS= read -r b; do
    [ -n "$b" ] && [ "$b" != "$def" ] || continue
    git_origin "$wt" push -q origin --delete "$b" >>"$DLOG" 2>&1 || true
  done < <(
    jq -r '.cars[].head_branch' <<<"$st"
    jq -r .release.branch <<<"$st"
    [ -z "$rpr" ] || printf 'revert/%s\n' "$id"
  )
  train_git "$wt" checkout -q --detach "origin/$def" >>"$DLOG" 2>&1 || train_git "$wt" checkout -q --detach >>"$DLOG" 2>&1 || true
  train_git "$wt" branch -q -D "$(jq -r .release.branch <<<"$st")" >>"$DLOG" 2>&1 || true
  state_edit "$repo" "$id" '.status = "shipped" | .shipped_at = $t' --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  write_report "$repo" "$id"
  went="$(jq -r --argjson out "$out" '.cars | map(select(.number as $n | any($out[]; .number == $n) | not) | .pr) | join(", ")' <<<"$st")"
  how="train $id shipped ${m:0:7}: $went"
  [ "$only" != true ] || how="train $id merged in ${m:0:7}, and its checks on $def are green: $went"
  [ "$out" = "[]" ] || how="$how. Reverted by hand, so not shipped: $(jq -r --argjson out "$out" '.cars | map(select(.number as $n | any($out[]; .number == $n)) | .pr) | join(", ")' <<<"$st")"
  events_append shipped "$repo" "$repo#$(jq -r .release.pr <<<"$st")" "$how" "$id" "$notify"
  if [ "$only" = true ]; then say "$how"; else say "train $id shipped: $went"; fi
}

# CAUSE is for hopper map and the event: car-changed, ci, base-moved, review or conductor.
abandon_train() { # owner/repo ID WHY CAUSE
  local st notify
  st="$(state_read "$1" "$2")"
  use_train_env "$(jq -c .settings <<<"$st")"
  notify="$(jq -r '.settings.notify.push != false' <<<"$st")"
  gh_pr_close "$1" "$(jq -r .release.pr <<<"$st")" "Train $2 abandoned: $3" 2>/dev/null ||
    printf "hopper: couldn't close train %s's PR #%s; close it by hand.\n" "$2" "$(jq -r .release.pr <<<"$st")" >&2
  state_edit "$1" "$2" '.status = "abandoned" | .abandoned = $w | .abandoned_for = $c | .updated = $t' \
    --arg w "$3" --arg c "$4" --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  local wt
  wt="$(jq -r .worktree <<<"$st")"
  train_git "$wt" checkout -q --detach >/dev/null 2>&1 || true
  train_git "$wt" branch -q -D "$(jq -r .release.branch <<<"$st")" >/dev/null 2>&1 || true
  events_append abandoned "$1" "$1#$(jq -r .release.pr <<<"$st")" "train $2 abandoned: $3" "$2" "$notify" "$(event_reason "$4")"
}

# The report: what shipped (or failed), the PRs, and each car PR's verification steps.
write_report() { # owner/repo ID
  local repo="$1" id="$2" st f car body
  st="$(state_read "$repo" "$id")"
  f="$(runs_dir "$repo")/$id/report.md"
  {
    report_head <<<"$st"
    printf '\n## Your verification steps\n'
    while IFS= read -r car; do
      body="$(gh_pull_state "$repo" "$(jq -r .number <<<"$car")" 2>/dev/null | jq -r '.body // ""' 2>/dev/null)" || body=""
      printf '\n### %s\n\n' "$(jq -r .pr <<<"$car")"
      printf '%s\n' "$body" | awk '
        /^#+ / { if (on) exit; if (tolower($0) ~ /verif/) { on = 1; next } }
        on { print }' | sed '/./,$!d'
    done < <(jq -c '.cars[]' <<<"$st")
    followups_section "$st"
  } | publish "$f" 2>/dev/null || printf "hopper: couldn't write the report %s.\n" "$f" >&2
}

# The report again after the train's state changed, without asking GitHub: the verification steps and
# what follows them stay as they are. Nothing when there is no report.
refresh_report() { # owner/repo ID
  local f
  f="$(runs_dir "$1")/$2/report.md"
  grep -qx '## Your verification steps' "$f" 2>/dev/null || return 0
  {
    state_read "$1" "$2" | report_head
    printf '\n'
    sed -n '/^## Your verification steps$/,$p' "$f"
  } | publish "$f" 2>/dev/null || printf "hopper: couldn't write the report %s.\n" "$f" >&2
}

# The report up to the verification steps, from the train's state on stdin.
report_head() {
  jq -r '
      def took: if . < 60 then "\(.)s" elif . < 3600 then "\(. / 60 | floor)m \(. % 60)s"
        else "\(. / 3600 | floor)h \(. % 3600 / 60 | floor)m" end;
      # Stops are in the order the train came to them. Each lasts until the next one, the last
      # until the train ended, and merge until it merged: a redeploy may be days later.
      def stop_lines: . as $st | (.stops // {} | to_entries) as $s | range($s | length)
        | $s[.] as $stop
        | ((if $stop.key == "merge" then $st.merged_at else null end)
           // $s[. + 1].value // $st.shipped_at // $st.failed_at) as $end
        | "- \($stop.key): " + (if $end then
            "\([($end | fromdateiso8601) - ($stop.value | fromdateiso8601), 0] | max | took) (from \($stop.value))"
          else "from \($stop.value)" end);
      (.settings.deploy.none == true) as $only | (.unreturned // []) as $owed | .repo as $repo | . as $st
      | "# Train \(.id) of \(.repo): \(.status)", "",
      (if $only then "- Merge-only: nothing is deployed. Shipped means merged, with green checks on \(.default_branch)" else empty end),
      "- Release PR: \(.release.url)",
      (if .merge then "- Merge commit: \(.merge)" else empty end),
      (if .live != null and .live != .merge then "- Live commit: \(.live) (newer, and contains the merge)" else empty end),
      (if .checked != null and .checked != .merge then "- Checked commit: \(.checked) (newer, and contains the merge)" else empty end),
      "- Assembled: \(.created)",
      (if .merged_at then "- Merged: \(.merged_at)" else empty end),
      (if .shipped_at then "- Shipped: \(.shipped_at)" else empty end),
      (if .failure then "- Failure: \(.failure)" else empty end),
      (if .revert_pr then "- Revert PR: #\(.revert_pr)\(if .revert_merge then " (merged \(.revert_merge[:7]))" else " (not merged)" end)"
       elif .revert_merge then "- Reverted in: \(.revert_merge)" else empty end),
      ((.reverted_cars // [])[] as $r | .cars[] | select(.number == $r.number)
        | "- Reverted by hand: \(.pr), in \($r.by[:7]); "
          + (if .kind != "issue" then "a new PR has to bring it back"
             elif any($owed[]; .number == $r.number) then "it goes back to its lane"
             elif any(($st.returned // [])[]; . == $r.number) then "it is back in its lane"
             else "a later train shipped its item" end)),
      ($owed[] as $o | .cars[] | select(.number == $o.number)
        | "- Not back in its lane yet: \(.item) (\(.pr)). `hopper train depart \($repo)` tries again"),
      (if .unchecked then "- Checks: \(.unchecked)", "", "## What next", "",
        "The train is merged, and its checks on \(.default_branch) prove nothing. Either:", "",
        "- \(.unchecked_fix), then `hopper train start \(.repo)` and `hopper train depart \(.repo)`, or",
        "- revert it: `hopper train depart \(.repo) --train \(.id) --revert`" else empty end),
      (if $only and .status == "revert-failed" and .revert_merge == null then
        "", "## What next", "", "\(.default_branch) still holds the train. Either:", "",
        "- fix the revert PR and try again: `hopper train depart \(.repo) --train \(.id) --revert`, or",
        "- if you reverted it by hand, record that: `hopper train depart \(.repo) --train \(.id)`" else empty end),
      (if ($only | not) and (.status == "reverted" or .status == "revert-failed") and .revert_merge == null then
        "", "## What next", "",
        (if .status == "revert-failed" then
          "Production could not be shown back on a good commit. When nothing is deploying any more, check it again: `hopper train depart \(.repo) --train \(.id)`.", "" else empty end),
        "\(.default_branch) still holds the train. Either:", "",
        "- revert it: `hopper train depart \(.repo) --train \(.id) --revert`, or",
        "- put it back: `hopper train start \(.repo)`, then `hopper train depart \(.repo) --train \(.id) --redeploy`"
       else empty end),
      (if (.stops // {} | length) > 0 then "", "## Stops", "", stop_lines else empty end),
      (if (.ci_reruns // [] | length) > 0 then "", "## CI re-runs", "", (.merge as $m | .ci_reruns[]
        | "- \(.checks | join(", ")) failed on \(.sha[:7]) (\(.url)/attempts/1). "
          + (if .started | not then
               if .refused > 0 and (.pending | not) then "GitHub refused to re-run the failed jobs."
               else "It isn'"'"'t known whether the failed jobs were re-run." end
             elif .result == null then "The failed jobs were re-run once, and hadn'"'"'t finished when the deploy ended."
             elif .result == "success" then "The failed jobs were re-run once and passed."
             elif .result == "failure" then "The failed jobs were re-run once and failed again"
               + (if (.failed_again // []) != [] then ": \(.failed_again | join(", "))." else "." end)
             else "The failed jobs were re-run once, and that ended as \(.result)." end)
          + (if .deploy_cancel == "yes" then " The deploy gave up while its run still waited, so depart cancelled that run: a re-run that passed later couldn'"'"'t deploy the train after its rollback."
             elif .deploy_cancel == "finished" then " The deploy gave up while its run still waited, but that run ended by itself or before the cancel took effect."
             elif .deploy_cancel == "unconfirmed" then " The deploy gave up while its run still waited, and depart asked GitHub to cancel that run but didn'"'"'t see it stop: check that it didn'"'"'t deploy the train after its rollback."
             elif .deploy_cancel == "failed" then " The deploy gave up while its run still waited, and depart couldn'"'"'t cancel that run: check that it didn'"'"'t deploy the train after its rollback."
             else "" end)
          + (if .sha == $m then " The same code passed CI on the release PR, so the check is probably unreliable: fix it." else "" end))
       else empty end),
      (.before as $before | .deploy_retry // empty | "", "## Deploy retry", "",
        "- Deploying \(.sha[:7]) failed (\(.why)), and production still showed \($before[:7]), from before the train.",
        (if .run then "- Failed jobs: \(if (.jobs // []) == [] then "not known" else .jobs | join(", ") end) (\(.url)/attempts/1)" else empty end),
        "- " + (if .result == "not-started" then "The failed jobs couldn\u0027t be re-run."
          elif .run and .result != "success" and .result != "failure" then
            "A re-run of the failed jobs was asked for once; whether it started and how it ended isn\u0027t known."
          else (if .run then "The failed jobs were re-run once" else "The deploy command was run once more" end)
          + (if .result == "success" then " and that worked."
             elif .result == "failure" then ", and the deploy failed again."
             else "; how that ended isn\u0027t known." end) end)),
      (if (.flaky_tests // [] | length) > 0 then "", "## Flaky tests", "",
        "These failed once in the train\u0027s tests and passed when they ran again on their own. Fix them.", "",
        (.flaky_tests[] | .with as $w | .tests[] | "- \(.) (with \($w))") else empty end),
      "", "## Cars", "",
      (.cars[] | "- \(.pr) (item \(.item)): \(.title)"),
      (if (.bumped | length) > 0 then "", "## Bumped", "", (.bumped[] | "- \(.pr): \(.reason | split("\n")[0])") else empty end)'
}

# ---- next ---------------------------------------------------------------------------------

cmd_train_next() {
  local repo="" json=false
  while [ $# -gt 0 ]; do
    case "$1" in
      --json)
        json=true
        shift
        ;;
      -*) usage_error "unknown option for train next: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train next takes one owner/repo."
        repo="$1"
        shift
        ;;
    esac
  done
  repo_or_current next "$repo"
  repo="$REPO_ARG"
  local out
  out="$(train_next_json "$repo")" || exit
  # For the status line. Only into a repo dir that exists (an enabled repo has one).
  [ ! -d "$(repo_dir "$repo")" ] || printf '%s\n' "$out" | publish "$(repo_dir "$repo")/next.json" 2>/dev/null || true
  if [ "$json" = true ]; then
    printf '%s\n' "$out"
  else
    jq -r '"\(.action)\(if .until then " until \(.until_local)" else "" end): \(.reason)"' <<<"$out"
  fi
}

# Cars that only wait for CI or for GitHub to work out whether they merge: soon ready, and no
# event says when. A required check that hasn't run doesn't count alone; it may never run.
JQ_PENDING_CI='
  def unfinished: . == "GitHub is still checking whether it merges"
    or test("^CI: .+ is ((pending|expected|success)/)*(pending|expected|success)$");
  [.[] | select(.item != null and any(.reasons[]; unfinished)
      and all(.reasons[]; unfinished or test("^CI: .+ has not run$"))) | .pr]'

# One decision as JSON: {action, reason, until?, until_local?, train?, ...}.
train_next_json() { # owner/repo
  local repo="$1" id st t s now_s
  now_s="$(now)"
  id="$(open_train "$repo")"
  # A merged train finishes whatever else is true, so a revert is never left half done.
  if [ -n "$id" ]; then
    st="$(state_read "$repo" "$id")"
    if [ -n "$(jq -r '.merge // empty' <<<"$st")" ] || [ "$(jq -r .phase <<<"$st")" = merge ]; then
      if ! merge_only "$(jq -c .settings <<<"$st")"; then
        decision depart "train $id merged; finish deploying, verifying or reverting it" "" "$id" "$st"
      elif [ "$(jq -r '.reverting // false' <<<"$st")" != true ] && [ "$(stop_json "$repo")" != null ] &&
        [ -n "$(jq -r '.unchecked // empty' <<<"$st")" ]; then
        # Looking again finds the same until the owner has done something.
        decision stopped "train $id is merged, but its checks prove nothing: $(jq -r .unchecked <<<"$st"). To go on, $(jq -r .unchecked_fix <<<"$st"), then hopper train start $repo; or revert it: hopper train depart $repo --train $id --revert" "" "$id" ""
      else
        decision depart "train $id merged; finish its checks on $(jq -r .default_branch <<<"$st"), or its revert" "" "$id" "$st"
      fi
      return
    fi
  else
    # Cars that a revert couldn't send back to their lanes, also when departures are stopped. Not for
    # ever: an item that is gone from the board would block every train.
    local left
    left="$(trains_with_left_cars "$repo" | awk -v max="$RETURN_TRIES" '$2 < max' | sort -k3,3n | head -n 1)"
    if [ -n "$left" ]; then
      st="$(state_read "$repo" "${left%% *}")"
      t=$((${left##* } + RETURN_RETRY))
      if [ "$t" -le "$now_s" ]; then
        decision depart "cars of train ${left%% *} aren't back in their lanes yet; depart sends them" "" "${left%% *}" "$st"
      else
        decision wait "cars of train ${left%% *} aren't back in their lanes yet; depart tries again then" "$t" "${left%% *}" "$st"
      fi
      return
    fi
  fi
  train_gate "$repo"
  if [ "$(jq length <<<"$GATE_HARD")" -gt 0 ]; then
    local why
    why="$(jq -r 'join("; ")' <<<"$GATE_HARD")"
    st="$(last_departed "$repo")"
    [ "$(jq -r '.status // empty' <<<"$st")" != revert-failed ] ||
      why="$why. $(merge_only "$(jq -c .settings <<<"$st")" && echo 'See whether it is reverted' || echo 'Check production again') with hopper train depart $repo --train $(jq -r .id <<<"$st")"
    decision stopped "$why" "" "$id" ""
    return
  fi
  s="$GATE_SETTINGS"
  local wopen ready budget today
  wopen="$(jq -r .window.open <<<"$GATE_JSON")"
  ready="$(jq -r .ready <<<"$GATE_JSON")"
  budget="$(budget_today "$repo" "$s")"
  today="$(trains_today "$repo" "$s")"
  # The time departures can next happen, when the window is closed or the budget spent.
  later() {
    if [ "$today" -ge "$budget" ]; then
      next_opening "$s" "$(next_midnight "$s" "$now_s")"
    else
      next_opening "$s" "$now_s"
    fi
  }
  if [ -n "$id" ]; then
    if depart_busy "$repo" "$id"; then
      decision wait "train $id waits: a depart is still working on it" "$((now_s + 300))" "$id" "$(state_read "$repo" "$id")"
      return
    fi
    # Built on an old commit, it could never merge: no review or CI for it.
    if train_outdated "$repo" "$id"; then
      if [ "$wopen" = true ] && [ "$today" -lt "$budget" ]; then
        decision assemble "train $id is out of date: $GATE_DEF moved since it was assembled; assemble builds a new one" "" "$id" ""
      else
        decision wait "train $id is out of date ($GATE_DEF moved), and a new one waits: $(window_or_budget)" "$(later)" "$id" ""
      fi
      return
    fi
    st="$(state_read "$repo" "$id")"
    # The last push check: a refusal holds for the session it ran in, or for all after three in
    # a row; an origin that couldn't be reached is tried again after 10 minutes.
    t="$(jq -r --arg m "$(session_mark)" --argjson now "$now_s" '.push_check // {}
      | if .result == "refused" and (.session == $m or .refusals >= 3) then "refused"
        elif .result == "unreachable" and .at + 600 > $now then .at + 600 else "" end' <<<"$st")"
    if [ "$t" = refused ]; then
      decision stopped "train $id can't depart: its revert couldn't be pushed. Fix what hopper train depart $repo printed and run it again, or run hopper train abandon $repo $id" "" "$id" ""
    elif [ -n "$t" ]; then
      decision wait "train $id waits: git couldn't reach origin to check that its revert could be pushed" "$t" "$id" "$st"
    elif [ -n "$(jq -r '.review_id // empty' <<<"$st")" ] && ! review_done "$repo" "$st"; then
      decision review "train $id needs its rex-pair review" "" "$id" "$st"
    elif [ "$wopen" = true ] && [ "$today" -lt "$budget" ]; then
      t="$(awake_problem)"
      if [ -n "$t" ]; then
        decision wait "train $id waits: $t" "$((now_s + 300))" "$id" "$st"
      else
        decision depart "train $id is assembled and reviewed" "" "$id" "$st"
      fi
    else
      t="$(later)"
      decision wait "train $id waits: $(window_or_budget)" "$t" "$id" "$st"
    fi
    return
  fi
  if [ "$wopen" != true ] || [ "$today" -ge "$budget" ]; then
    decision wait "$(window_or_budget)" "$(later)" "" ""
    return
  fi
  local per every last lt due
  per="$(jq -r .trains.cars_per_train <<<"$s")"
  every="$(jq -r .trains.every_hours <<<"$s")"
  last="$(last_departed "$repo")"
  lt=0
  if [ -n "$last" ]; then
    lt="$(jq -r '.merged_at | fromdateiso8601' <<<"$last")"
  fi
  due="$(jq -rn --argjson lt "$lt" --argjson e "$every" '$lt + ($e * 3600) | floor')"
  local back excluded pending soon
  back="$(jq "$JQ_SEND_BACK | length" <<<"$GATE_CARS")"
  excluded="$(jq "$JQ_EXCLUDED | length" <<<"$GATE_CARS")"
  pending="$(jq -c "$JQ_PENDING_CI" <<<"$GATE_CARS")"
  soon=$((now_s + 180))
  # Wait until UNTIL, or look again in 3 minutes while a car waits for its CI.
  wait_for() { # REASON UNTIL
    local why="$1" until="$2"
    if [ "$pending" != "[]" ]; then
      why="$why; CI is still running for $(jq -r 'join(", ")' <<<"$pending")"
      [ "$until" -le "$soon" ] || until="$soon"
    fi
    decision wait "$why" "$until" "" "" | jq --argjson p "$pending" 'if $p == [] then . else . + {pending_ci: $p} end'
  }
  local broken
  # Cars to send back or to park go first, whatever the branch does: one of them may hold its fix.
  if [ "$ready" -ge 1 ] && [ "$back" -eq 0 ] &&
    { [ "$excluded" -eq 0 ] || park_failed_lately "$repo"; } &&
    broken="$(still_broken "$repo" "$GATE_DEF")"; then
    wait_for "the tests fail on $GATE_DEF at ${broken:0:7} without any car; waiting for it to move or for another ready car" "$((now_s + 1800))"
  elif [ "$ready" -ge "$per" ]; then
    decision assemble "$ready cars ready" "" "" ""
  elif [ "$back" -gt 0 ]; then
    decision assemble "$back car(s) failed CI or conflict with the default branch; assemble sends them back to their lanes" "" "" ""
  elif [ "$excluded" -gt 0 ] && ! park_failed_lately "$repo"; then
    decision assemble "$excluded item(s) excluded from trains; assemble parks them for the owner" "" "" ""
  elif [ "$ready" -ge 1 ] && { [ "$today" -eq 0 ] || [ "$now_s" -ge "$due" ]; }; then
    decision assemble "$ready car(s) ready and the timer is due" "" "" ""
  elif [ "$ready" -eq 0 ] && [ "$(active_items "$repo")" -eq 0 ]; then
    decision "done" "nothing ready and nothing in progress for $repo" "" "" ""
  elif [ "$ready" -ge 1 ]; then
    wait_for "$ready car(s) ready; waiting for $per or the timer" "$due"
  else
    wait_for "nothing ready yet; lanes are working" "$((now_s + 1800))"
  fi
}

window_or_budget() {
  if [ "$today" -ge "$budget" ]; then
    printf "today's budget of %s trains is spent" "$budget"
  else
    printf 'the deploy window is closed (%s)' "$(jq -r .window.reason <<<"$GATE_JSON")"
  fi
}

# Board items of REPO that are Todo, In progress, In review, or Waiting (Todo again by themselves).
active_items() { # owner/repo
  pj '[.items[] | select((.ref | ascii_downcase | split("#")[0]) == $r)
       | select((.status // "Todo" | ascii_downcase) as $s | ["todo", "waiting", "in progress", "in review"] | index($s))] | length' \
    -r --arg r "$1"
}

review_done() { # owner/repo STATE
  local rid plans dir why
  rid="$(jq -r .review_id <<<"$2")"
  plans="${REX_PAIR_PLANS:-$HOME/.claude/plans}/rex-pair-reviews"
  for dir in "$plans"/*/runs/"$rid"; do
    [ -d "$dir" ] || continue
    # Nothing and a failure means that nobody looked, as in depart_review.
    why="$(run_problem "$dir" "$1" "$(jq -r .release.head <<<"$2")" "$(jq -r .default_branch <<<"$2")" "$(jq -r .worktree <<<"$2")")" || continue
    [ -n "$why" ] || return 0
  done
  return 1
}

decision() { # ACTION REASON UNTIL TRAIN STATE
  local tz="UTC" ul=""
  [ -z "${GATE_SETTINGS:-}" ] || tz="$(jq -r .windows.timezone <<<"$GATE_SETTINGS")"
  [ -n "$5" ] && tz="$(jq -r '.settings.windows.timezone // "UTC"' <<<"$5")"
  [ -z "$3" ] || ul="$(date_at "$3" "$tz" '%a %H:%M %Z')"
  jq -n --arg a "$1" --arg r "$2" --arg u "$3" --arg ul "$ul" --arg t "$4" --slurpfile state <(printf '%s\n' "${5:-null}") '
    $state[0] as $st # with the findings it can be too long for an argument
    | {action: $a, reason: $r}
    + (if $u == "" then {} else {until: ($u | tonumber), until_local: $ul} end)
    + (if $t == "" then {} else {train: $t} end)
    + (if $st == null then {} else {release_pr: $st.release.pr, worktree: $st.worktree, base: $st.base,
        head: $st.release.head, review_id: $st.review_id, plan: $st.plan, phase: $st.phase} end)'
}

# The standing notes of a repo's conductor (notes.sh). They outlive its context.
cmd_train_note() { # owner/repo [TEXT | --done N]
  local repo="${1:-}" notes
  valid_repo "$repo" || usage_error 'usage: hopper train note OWNER/REPO ["TEXT" | --done N]'
  repo="$(lower "$repo")"
  shift
  [ -d "$(repo_dir "$repo")" ] || die "$repo has no trains; the owner turns them on with hopper train enable $repo."
  if [ $# -gt 0 ]; then
    notes_edit "$(repo_dir "$repo")" "train note" "hopper train note $repo" "hopper train note $repo lists them" "$@"
    return
  fi
  notes="$(notes_read "$(repo_dir "$repo")/notes.json")" ||
    die "the notes in $(repo_dir "$repo")/notes.json are damaged; fix the file or move it away."
  [ "$(jq '.notes | length' <<<"$notes")" -gt 0 ] || nothing "no notes for $repo."
  jq -r '.notes[] | "\(.n). \(.text) (\(.at))"' <<<"$notes"
}

# ---- status, report, abandon, budget, bump --------------------------------------------------

# The enabled repos (owner/repo, lower-case), one per line.
enabled_repos() {
  local f
  for f in "$(trains_dir)"/*/*/enabled; do
    [ -f "$f" ] || continue
    f="${f%/enabled}"
    printf '%s\n' "${f#"$(trains_dir)/"}"
  done
}

cmd_train_status() {
  local repo="" all=false json=false
  while [ $# -gt 0 ]; do
    case "$1" in
      --all)
        all=true
        shift
        ;;
      --json)
        json=true
        shift
        ;;
      -*) usage_error "unknown option for train status: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train status takes one owner/repo."
        valid_repo "$1" || usage_error "train status takes owner/repo: $1"
        repo="$(lower "$1")"
        shift
        ;;
    esac
  done
  local repos="" cur
  if [ -n "$repo" ]; then
    repos="$repo"
  elif [ "$all" = true ] || ! cur="$(origin_repo "$(git config --get remote.origin.url 2>/dev/null)")"; then
    repos="$(enabled_repos)"
  else
    repos="$(lower "$cur")"
  fi
  local out="[]" r
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    out="$(jq -c --argjson x "$(repo_status_json "$r")" '. + [$x]' <<<"$out")"
  done <<<"$repos"
  if [ "$json" = true ]; then
    printf '%s\n' "$out"
  else
    jq -r '.[] | "\(.repo): "
      + (if .enabled | not then "not enabled"
         elif .stopped then "STOPPED (\(.stopped.reason))"
         else "running" end)
      + (if .window then ", window \(if .window.open then "open" else "closed" end)" else "" end)
      + (if .ready != null then ", \(.ready) ready" else "" end)
      + (if .open_train then ", train \(.open_train.id) \(.open_train.phase)"
          + (if .open_train.hold then ": don'"'"'t merge by hand now" else "" end) else "" end)
      + (if .last_train then ", last \(.last_train.id) \(if .last_train.merge_only and .last_train.status == "shipped" then "merged" else .last_train.status end)" else "" end)
      + (if .today != null then ", \(.today)/\(.budget) today" else "" end)' <<<"$out"
  fi
}

# Who holds the train lock now, as JSON, or null. A live mark that doesn't say who it is counts too.
train_working() { # owner/repo
  local f pid
  TRAIN_LOCK_DIR="$(repo_dir "$1")/train.lock"
  train_holder
  if [ -n "$TRAIN_HOLDER" ]; then
    jq -c '{doing, pid}' <<<"$TRAIN_HOLDER"
    return
  fi
  for f in "$TRAIN_LOCK_DIR"/pid.*; do
    pid="${f##*/pid.}"
    if ! [[ "$pid" =~ ^[1-9][0-9]*$ ]] || [ ! -f "$f" ] || ! kill -0 "$pid" 2>/dev/null; then continue; fi
    jq -cn --argjson pid "$pid" '{doing: null, pid: $pid}'
    return
  done
  echo null
}

# One repo's status from local state only (never gh). The window is the one now, by the cached
# settings, as are today and budget. When the last check found the settings broken, the cached
# ones are out of date, so that check's (closed) window stands.
repo_status_json() { # owner/repo
  local r="$1" d stopped check s id open="null" last="null" today=null budget=null window st w
  d="$(repo_dir "$r")"
  stopped="$(stop_json "$r")"
  check="$(cat "$d/last-check.json" 2>/dev/null)" || check=null
  # Without its cars: their reasons can be too long for an argument.
  check="$(jq -ce 'select(type == "object") | del(.cars)' 2>/dev/null <<<"$check")" || check=null
  window="$(jq -c 'if . then .window else null end' <<<"$check")"
  s="$(cat "$d/settings.json" 2>/dev/null)" || s=""
  id="$(open_train "$r")"
  if [ -n "$id" ]; then
    # Once a merge-only train's checks proved nothing, the owner may have to merge the fix.
    open="$(state_read "$r" "$id" | jq -c '{id, phase, release_pr: .release.pr,
      hold: (.unchecked == null and (.phase as $p | ["merge", "deploy", "verify", "checks", "revert"] | index($p) != null)),
      merge_only: (.settings.deploy.none == true)}')"
  fi
  for id in $(train_ids "$r"); do
    st="$(state_read "$r" "$id")" || continue
    [ "$(jq -r .status <<<"$st")" = open ] && continue
    last="$(jq -c '{id, status, merge, cars: [(.cars // [])[].number], when: (.shipped_at // .merged_at // .updated),
      merge_only: (.settings.deploy.none == true),
      cause: (if .status == "abandoned" then .abandoned_for else null end)}' <<<"$st")"
  done
  if [ -n "$s" ] && jq -e .windows.timezone >/dev/null 2>&1 <<<"$s"; then
    today="$(trains_today "$r" "$s")"
    budget="$(budget_today "$r" "$s")"
    if jq -e '(.settings_errors // []) | length == 0' >/dev/null <<<"$check"; then
      w="$(window_state "$s" "$(now)" 2>/dev/null)" || w="closed: couldn't work out the deploy window"
      window="$(window_json "$w")"
    fi
  fi
  jq -n --arg r "$r" --argjson en "$([ -f "$d/enabled" ] && echo true || echo false)" \
    --argjson stopped "$stopped" --argjson check "$check" --argjson open "$open" --argjson last "$last" \
    --argjson today "$today" --argjson budget "$budget" --argjson window "$window" \
    --argjson working "$(train_working "$r")" '
    {repo: $r, enabled: $en, stopped: $stopped, window: $window,
     ready: (if $check then $check.ready else null end),
     checked_at: (if $check then $check.checked_at else null end),
     open_train: $open, working: $working, last_train: $last, today: $today, budget: $budget}'
}

cmd_train_report() {
  local repo="${1:-}" id="${2:-}" f
  [ -n "$repo" ] && [ $# -le 2 ] || usage_error "usage: hopper train report OWNER/REPO [ID]"
  valid_repo "$repo" || usage_error "train report takes owner/repo: $repo"
  repo="$(lower "$repo")"
  if [ -z "$id" ]; then
    for id in $(train_ids "$repo"); do [ -f "$(runs_dir "$repo")/$id/report.md" ] && f="$id"; done
    id="${f:-}"
    [ -n "$id" ] || nothing "$repo has no train reports yet."
  fi
  [[ "$id" =~ ^[0-9]{8}-[0-9]+$ ]] || usage_error "a train ID looks like 20261210-1: $id"
  f="$(runs_dir "$repo")/$id/report.md"
  [ -f "$f" ] || nothing "no report for train $id of $repo."
  cat "$f"
}

cmd_train_abandon() {
  local repo="${1:-}" id="${2:-}" st cause
  [ $# -eq 2 ] || usage_error "usage: hopper train abandon OWNER/REPO ID"
  valid_repo "$repo" || usage_error "train abandon takes owner/repo: $repo"
  [[ "$id" =~ ^[0-9]{8}-[0-9]+$ ]] || usage_error "a train ID looks like 20261210-1: $id"
  repo="$(lower "$repo")"
  train_lock "$repo" abandon
  train_lock_note "$id"
  st="$(state_read "$repo" "$id")" || die "no train $id for $repo."
  [ "$(jq -r .status <<<"$st")" = open ] || nothing "train $id of $repo is already $(jq -r .status <<<"$st")."
  [ -z "$(jq -r '.merge // empty' <<<"$st")" ] && [ "$(jq -r .phase <<<"$st")" != merge ] ||
    die "train $id has merged (or is merging); only hopper train depart $repo can finish it."
  # The review sent it back when one of its own cars was bumped before CI. Those bumped while it was
  # assembled never were its cars.
  cause="$(jq -r '[.cars[].pr] as $cars
    | if (.phase as $p | ["assembled", "gate", "review"] | index($p) != null)
        and any(.bumped[]?; .pr as $b | $cars | index($b) != null)
      then "review" else "conductor" end' <<<"$st")" || die "can't read the cars of train $id of $repo."
  abandon_train "$repo" "$id" "abandoned by the conductor" "$cause"
  say "abandoned train $id of $repo"
}

cmd_train_budget() {
  local repo="" n="" clear=false s per tz f
  while [ $# -gt 0 ]; do
    case "$1" in
      --clear)
        clear=true
        shift
        ;;
      -*) usage_error "unknown option for train budget: $1" ;;
      *)
        if [ -z "$repo" ]; then
          repo="$1"
        elif [ -z "$n" ]; then
          n="$1"
        else usage_error "usage: hopper train budget OWNER/REPO (N | --clear)"; fi
        shift
        ;;
    esac
  done
  valid_repo "$repo" || usage_error "usage: hopper train budget OWNER/REPO (N | --clear)"
  repo="$(lower "$repo")"
  f="$(repo_dir "$repo")/budget"
  if [ "$clear" = true ]; then
    [ -z "$n" ] || usage_error "use either N or --clear."
    [ -f "$f" ] || nothing "$repo has no budget override."
    rm -f "$f" || die "can't remove $f"
    say "$repo: today's budget is back to the settings' per_day"
    return 0
  fi
  [[ "$n" =~ ^[0-9]+$ ]] || usage_error "the budget is a number of trains: ${n:-missing}"
  s="$(cat "$(repo_dir "$repo")/settings.json" 2>/dev/null)" ||
    die "no settings known for $repo yet; run hopper train check $repo first."
  per="$(jq -r .trains.per_day <<<"$s")"
  [ "$n" -le "$per" ] || die "the budget can only go down: $repo's settings allow $per trains a day."
  tz="$(jq -r .windows.timezone <<<"$s")"
  printf '%s %s\n' "$n" "$(local_day "$(now)" "$tz")" | publish "$f" || die "can't write $f"
  say "$repo: at most $n trains today (until local midnight)"
}

cmd_train_bump() {
  local repo="" pr="" id="" reason="" st car notify
  while [ $# -gt 0 ]; do
    case "$1" in
      --train | --reason)
        [ $# -ge 2 ] || usage_error "$1 needs a value."
        if [ "$1" = --train ]; then id="$2"; else reason="$2"; fi
        shift 2
        ;;
      -*) usage_error "unknown option for train bump: $1" ;;
      *)
        if [ -z "$repo" ]; then
          repo="$1"
        elif [ -z "$pr" ]; then
          pr="$1"
        else usage_error "usage: hopper train bump OWNER/REPO PR --train ID --reason TEXT"; fi
        shift
        ;;
    esac
  done
  valid_repo "$repo" && [ -n "$pr" ] && [ -n "$id" ] && [ -n "$reason" ] ||
    usage_error "usage: hopper train bump OWNER/REPO PR --train ID --reason TEXT"
  [[ "$pr" =~ ^[0-9]+$ ]] || usage_error "PR is a number: $pr"
  [[ "$id" =~ ^[0-9]{8}-[0-9]+$ ]] || usage_error "a train ID looks like 20261210-1: $id"
  repo="$(lower "$repo")"
  train_lock "$repo" bump
  train_lock_note "$id"
  st="$(state_read "$repo" "$id")" || die "no train $id for $repo."
  car="$(jq -c --argjson n "$pr" '.cars[] | select(.number == $n)' <<<"$st")"
  [ -n "$car" ] || die "$repo#$pr isn't a car of train $id."
  notify="$(jq -r '.settings.notify.push != false' <<<"$st")"
  bump_car "$repo" "$id" "$car" "$reason" "$notify" \
    "$(jq -r 'if .phase as $p | ["assembled", "gate", "review"] | index($p) != null then "review" else "conductor" end' <<<"$st")"
  state_edit "$repo" "$id" '.bumped += [{pr: $c.pr, item: $c.item, reason: $r}]' --argjson c "$car" --arg r "$reason"
  say "bumped $repo#$pr from train $id"
}

# ---- the status line ---------------------------------------------------------------------

# One line for Claude Code's status line, from local state only (no gh): the repo of the
# session's folder, when it is enabled. Reads Claude Code's status-line JSON on stdin.
cmd_train_statusline() {
  local in dir repo st tz line
  in="$(cat)"
  dir="$(jq -r '.workspace.current_dir // .cwd // empty' <<<"$in" 2>/dev/null)" || dir=""
  [ -n "$dir" ] || dir="$PWD"
  repo="$(origin_repo "$(git -C "$dir" config --get remote.origin.url 2>/dev/null)")" || return 0
  repo="$(lower "$repo")"
  [ -f "$(repo_dir "$repo")/enabled" ] || return 0
  st="$(repo_status_json "$repo")"
  tz="$(jq -r '.windows.timezone // "UTC"' "$(repo_dir "$repo")/settings.json" 2>/dev/null)" || tz=UTC
  line="trains $repo: "
  if [ "$(jq -r '.stopped != null' <<<"$st")" = true ]; then
    line="${line}STOPPED"
  else
    line="$line$(jq -r '.ready // "?"' <<<"$st") ready"
  fi
  local next until open last lw when
  open="$(jq -r '.open_train | if . then "train \(.id) \(.phase)" else empty end' <<<"$st")"
  if [ -n "$open" ]; then
    line="$line · $open"
  else
    next="$(cat "$(repo_dir "$repo")/next.json" 2>/dev/null)" || next=""
    until="$(jq -r '.until // empty' <<<"$next" 2>/dev/null)" || until=""
    [ -z "$until" ] || [ "$until" -le "$(now)" ] || line="$line · next $(date_at "$until" "$tz" '%H:%M')"
  fi
  last="$(jq -c '.last_train // empty' <<<"$st")"
  if [ -n "$last" ]; then
    lw="$(jq -r 'if .status == "shipped" then "✓" elif .status == "abandoned" then "–" else "✗" end' <<<"$last")"
    when="$(jq -r '.when // empty | fromdateiso8601? // empty' <<<"$last")"
    line="$line · last $lw${when:+ $(date_at "$when" "$tz" '%H:%M')}"
  fi
  [ "$(jq -r .today <<<"$st")" = null ] || line="$line · $(jq -r '"\(.today)/\(.budget)"' <<<"$st") today"
  local f n
  f="$(events_file)"
  if [ -f "$f" ]; then
    n="$(jq -R --arg r "$repo" --argjson since "$(($(now) - 86400))" '
      fromjson? | select(.kind == "in-review" and ((.repo // "") | ascii_downcase) == $r)
      | select(((.time | fromdateiso8601?) // 0) >= $since) | 1' "$f" 2>/dev/null | grep -c .)" || n=0
    [ "$n" -eq 0 ] || line="$line · lanes $(awk -v n="$n" 'BEGIN { printf "%.1f", n / 24 }')/h"
  fi
  printf '%s\n' "$line"
}
