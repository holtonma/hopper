# shellcheck shell=bash
# hopper train status, and what the map and the desk make of it, for scripts/same-output.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; always is in trains.bash
COMMAND="train status"
# shellcheck source=trains.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/trains.bash"

both() { # ARGS...
  hopper_run train status "$@"
  hopper_run train status "$@" --json
}

case_arguments() {
  both
  both --all
  both o/app
  hopper_run train status --x
  hopper_run train status o/app o/web
  hopper_run train status 'o/app#1'
  hopper_run train status ''
  hopper_run train status app --all
  repo_folder o/app
  repo_folder o/web
  repo_folder o-x/app
  mkdir -p "$TRAINS/o/off" "$TRAINS/.o/app" "$TRAINS/o/.app"
  echo main >"$TRAINS/.o/app/enabled"
  echo main >"$TRAINS/o/.app/enabled"
  export LC_ALL=C # the old version listed the repos in the order of the locale, the new one always in this
  both
  both --all
  both O/App
  both o/app --all
  both o/off
}

case_current_repo() {
  local url
  repo_folder o/app
  repo_folder o/web
  for url in git@github.com:O/App.git https://github.com/o/app https://x@github.com/o/off.git ssh://git@github.com/o/web.git/ \
    https://gitlab.com/o/app.git; do
    checkout_of here "$url"
    cd "$HOME/here" || return
    hopper_run train status --json
    cd "$HOME" || return
    rm -rf here
  done
}

case_phases() {
  local phase
  repo_folder o/app "$always"
  for phase in assembled gate review ci merge deploy verify checks revert; do
    train_state o/app 20261210-2 "$(jq -nc --arg p "$phase" '{id: "20261210-2", status: "open", phase: $p, release: {pr: 900}, cars: []}')"
    both o/app
  done
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "checks", "unchecked": "why", "settings": {"deploy": {"none": true}}}'
  both o/app
  train_state o/app 20261210-10 '{"id": "20261210-10", "status": "open", "phase": null, "unchecked": false}'
  both o/app
}

case_last_train() {
  local t=2026-12-10T10:00:00Z
  repo_folder o/app "$always"
  train_state o/app 20261210-9 '{"id": "20261210-9", "status": "reverted", "updated": "'"$t"'", "merge": "abc", "cars": [{"number": 5}, {"number": 7}]}'
  both o/app
  train_state o/app 20261210-10 '{"id": "20261210-10", "status": "shipped", "shipped_at": "'"$t"'", "updated": "x", "cars": null}'
  both o/app
  train_state o/app 20261211-1 '{"id": "20261211-1", "status": "shipped", "merged_at": "'"$t"'", "settings": {"deploy": {"none": true}}}'
  both o/app
  train_state o/app 20261211-2 '{"id": "20261211-2", "status": "abandoned", "updated": "'"$t"'", "abandoned_for": "review"}'
  both o/app
  train_state o/app 20261211-3 '{"id": "20261211-3", "status": "abandoned"}'
  both o/app
  mkdir -p "$TRAINS/o/app/runs/20261212-1" # without a state
  both o/app
  echo nope >"$TRAINS/o/app/runs/20261210-9/state.json" # an older one that is damaged
  hopper_run train status o/app
  differs_like stderr '*' '' "no jq errors about a state that doesn't matter"
}

case_stopped() {
  repo_folder o/app "$always"
  printf 'a "reason" é\n2026-12-10T10:00:00Z\n' >"$TRAINS/o/app/stop"
  both o/app
  printf 'no line end' >"$TRAINS/o/app/stop"
  both o/app
  printf '\n\nthird\n' >"$TRAINS/o/app/stop"
  both o/app
  : >"$TRAINS/o/app/stop"
  both o/app
  printf 'everything\xff\n2026-12-10T10:00:00Z\n' >"$TRAINS/stop-all"
  both --all
}

case_budget() {
  local zone=Pacific/Kiritimati day f="$TRAINS/o/app/budget"
  repo_folder o/app "$always | .windows.timezone = \"$zone\""
  day="$(day_in "$zone")"
  train_state o/app 20261210-1 '{"id": "20261210-1", "status": "shipped", "merged_day": "'"$day"'"}'
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "deploy", "merged_day": "'"$day"'"}'
  train_state o/app 20261210-3 '{"id": "20261210-3", "status": "shipped", "merged_day": "2020-01-01"}'
  both o/app
  local line
  for line in "2 $day" "  2   $day  " "2 $day more" '2 2020-01-01' "99 $day" "x $day" "-1 $day" 2 '' "0 $day"; do
    printf '%s\n' "$line" >"$f"
    hopper_run train status o/app --json
  done
  printf '1 %s' "$day" >"$f"
  hopper_run train status o/app
}

case_window_and_check() {
  local f="$TRAINS/o/app/last-check.json" check edit
  for edit in "$always" '.windows.blackouts = [{"from": "2020-01-01T00:00", "to": "2099-01-01T00:00", "why": "a rest"}]' \
    '.windows.open = []' '.version = 99 | .newer = {"key": 1} | .windows.open = []'; do
    repo_folder o/app "$edit"
    rm -f "$f"
    both o/app
    for check in '{"window": {"open": false, "reason": "settings not read"}, "settings_errors": ["bad"], "ready": 0, "checked_at": 5, "cars": []}' \
      '{"window": {"open": true, "reason": null}, "settings_errors": [], "ready": 3, "checked_at": 1765000000, "cars": [{"pr": 1}]}' \
      '{"ready": 2}' '[]' nope null; do
      printf '%s\n' "$check" >"$f"
      both o/app
    done
  done
}

# The last check's window stands when the settings it kept have no time zone, or aren't there.
case_settings_without_a_zone() {
  local text
  for text in '{}' '[]' nope '' '{"windows": {"timezone": null}, "trains": {"per_day": 3}}'; do
    repo_folder o/app
    rm -f "$TRAINS/o/app/last-check.json"
    printf '%s' "$text" >"$TRAINS/o/app/settings.json"
    both o/app
    echo '{"window": {"open": false, "reason": "as it was"}, "ready": 1}' >"$TRAINS/o/app/last-check.json"
    both o/app
  done
}

case_unknown_zone() {
  local why="shell counted an unknown zone as UTC"
  repo_folder o/app "$always | .windows.timezone = \"Nowhere/Land\""
  echo '{"window": {"open": true, "reason": null}, "ready": 1}' >"$TRAINS/o/app/last-check.json"
  hopper_run train status o/app
  differs_like stdout '*window open, 1 ready, 0/*' 'o/app: running, window closed, 1 ready' "$why"
  echo '{"window": {"open": true, "reason": null}, "settings_errors": ["bad"], "ready": 1}' >"$TRAINS/o/app/last-check.json"
  hopper_run train status o/app
  differs_like stdout '*window open, 1 ready, 0/*' 'o/app: running, window open, 1 ready' "$why"
}

case_damaged_state() {
  local say="can't read the train state of o/app in $TRAINS/o/app; look for a damaged state.json under its runs folder."
  repo_folder o/app
  repo_folder o/web
  train_state o/app 20261210-1 nope
  hopper_run train status --all
  differs_like stderr '*' "hopper: $say" "jq's errors are now one sentence"
  differs stdout '' 'o/web: running' "a damaged repo no longer hides the others"
  differs code 0 1 "a state that can't be read is an error"
  hopper_run train status o/app --json
  differs_like stderr '*' "hopper: $say" "jq's errors are now one sentence"
  differs_like stdout '*' '' "no empty line"
  differs code 0 1 "a state that can't be read is an error"
}

case_map_and_desk() {
  write_config owner=o project=1
  use_mock_gh
  with_project '[{"id": "I1", "ref": "O/App#1", "priority": "P1"}, {"id": "I2", "ref": "o/other#2"}]'
  repo_folder o/app "$always"
  echo '{"window": {"open": true, "reason": null}, "ready": 1, "checked_at": 1765000000, "cars": []}' >"$TRAINS/o/app/last-check.json"
  train_state o/app 20261210-1 '{"id": "20261210-1", "status": "shipped", "cars": [{"number": 5}], "shipped_at": "2026-12-10T10:00:00Z"}'
  hopper_run map --json
  hopper_run desk brief --json
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "review", "release": {"pr": 9}, "cars": [{"number": 6}]}'
  echo why >"$TRAINS/o/app/stop"
  hopper_run map --json
  hopper_run desk brief --json
  hopper_run desk brief
  train_state o/app 20261210-1 nope
  hopper_run map --json
  hopper_run desk brief
}

case_without_home() {
  unset HOME XDG_STATE_HOME
  hopper_run train status o/app --x
}
