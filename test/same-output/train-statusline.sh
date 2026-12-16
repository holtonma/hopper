# shellcheck shell=bash
# hopper train statusline, for scripts/same-output.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; always is in trains.bash
COMMAND="train statusline"
# shellcheck source=trains.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/trains.bash"

line_for() { # STDIN-JSON
  printf '%s' "$1" >"$HOME/in"
  STDIN="$HOME/in" hopper_run train statusline
}

case_which_folder() {
  repo_folder o/app "$always"
  checkout_of app git@github.com:O/App.git
  checkout_of off git@github.com:o/off.git
  checkout_of lab git@gitlab.com:o/app.git
  local f
  for f in app off lab gone; do line_for "{\"workspace\": {\"current_dir\": \"$HOME/$f\"}, \"cwd\": \"$HOME/app\"}"; done
  line_for "{\"workspace\": {\"current_dir\": null}, \"cwd\": \"$HOME/app\"}"
  line_for "{\"cwd\": \"$HOME/off\"}"
  for f in "$HOME" "$HOME/app"; do
    cd "$f" || return
    hopper_run train statusline
    line_for nope
    line_for '{}'
    line_for '{"workspace": "x"}'
    line_for '{"cwd": ""}'
  done
}

case_line() {
  local d="$TRAINS/o/app" t=2026-12-10T10:05:00Z status
  repo_folder o/app "$always | .windows.timezone = \"Asia/Kolkata\""
  checkout_of app https://github.com/o/app.git
  cd "$HOME/app" || return
  hopper_run train statusline
  echo '{"ready": 0}' >"$d/last-check.json"
  hopper_run train statusline
  echo '{"ready": 3}' >"$d/last-check.json"
  echo '{"until": 4000000000}' >"$d/next.json"
  hopper_run train statusline
  for status in shipped abandoned reverted; do
    train_state o/app 20261210-1 '{"id": "20261210-1", "status": "'"$status"'", "updated": "'"$t"'"}'
    hopper_run train statusline
  done
  train_state o/app 20261210-1 '{"id": "20261210-1", "status": "shipped", "updated": "yesterday"}'
  echo '{"until": 5}' >"$d/next.json"
  hopper_run train statusline
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "ci"}'
  echo '{"until": 4000000000}' >"$d/next.json"
  hopper_run train statusline
  echo why >"$d/stop"
  hopper_run train statusline
  rm "$d/settings.json"
  hopper_run train statusline
  echo nope >"$d/next.json"
  rm -r "$d/runs"
  hopper_run train statusline
}

case_lane_speed() {
  local i
  repo_folder o/app "$always"
  checkout_of app https://github.com/o/app.git
  cd "$HOME/app" || return
  {
    for i in 1 2 3 4; do
      jq -nc --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" --arg r "$([ "$i" = 1 ] && echo O/App || echo o/app)" '{time: $t, kind: "in-review", repo: $r}'
      jq -nc --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{time: $t, kind: "in-review", repo: "o/web"}, {time: $t, kind: "done", repo: "o/app"}'
    done
    echo '{"time": "2020-01-01T00:00:00Z", "kind": "in-review", "repo": "o/app"}'
    echo '{"time": "soon", "kind": "in-review", "repo": "o/app"}'
    echo '{"kind": "in-review", "repo": null}'
    echo 'damaged {'
  } >"$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run train statusline
}

case_damaged_state() {
  repo_folder o/app
  checkout_of app https://github.com/o/app.git
  cd "$HOME/app" || return
  train_state o/app 20261210-1 nope
  hopper_run train statusline
  differs_like stdout '*' '' "no half a line"
  differs_like stderr '*' '' "jq's errors are gone"
}
