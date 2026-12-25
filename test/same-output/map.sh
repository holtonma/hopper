# shellcheck shell=bash
# hopper map: --json over boards with train state, lanes and busy records, its options, and map install and uninstall
# on Linux, for scripts/same-output. The live server (serve, --lan, --link, the browser, install on macOS) is in
# test/integration/map.bats and test/unit/map_install.bats.
# shellcheck disable=SC2034,SC2153,SC2154 # read or set by scripts/same-output; always is in trains.bash
COMMAND="map"
# shellcheck source=trains.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/trains.bash"

ITEMS='[
  {"id": "A", "ref": "o/app#1", "priority": "P2", "queue": 1},
  {"id": "B", "ref": "O/App#2", "priority": "P0", "labels": ["Needs-Owner"]},
  {"id": "C", "ref": "o/app#3", "labels": ["owner-task", "wontfix"], "queue": 2},
  {"id": "D", "ref": "o/app#4", "status": "In Progress", "title": "Fourth <b>&"},
  {"id": "E", "ref": "o/app#10", "status": "In progress"},
  {"id": "F", "ref": "o/app#5", "status": "In review", "kind": "pr"},
  {"id": "G", "ref": "o/app#6", "status": "Needs you"},
  {"id": "H", "ref": "o/app#7", "blocked_by": [{"ref": "o/app#1"}, {"ref": "o/web#2"}]},
  {"id": "I", "ref": "o/app#8", "archived": true, "status": "In progress"},
  {"id": "J", "ref": "o/app#9", "state": "CLOSED"},
  {"id": "K", "ref": "o/web#2", "labels": ["store-release"]},
  {"id": "L", "ref": "o/web#3", "status": "Todo", "priority": "P1"},
  {"id": "M", "ref": "o/app#11", "priority": "P3"},
  {"id": "N", "ref": "o/app#12"},
  {"id": "O", "ref": "o/app#13", "labels": ["ready-for-claude"]},
  {"id": "P", "ref": "o/app#14", "status": "Done"}]'

setup_board() {
  write_config owner=o project=1
  use_mock_gh
  with_project "$ITEMS"
}

# A lane's record, where lanes keep them: lanes/<owner>/<repo>/<number>.json, in lower case.
lane_record() { # REF LANE CLAIMED_AT  (LANE "" for none)
  local repo number dir
  repo="$(printf '%s' "${1%#*}" | tr '[:upper:]' '[:lower:]')"
  number="${1#*#}"
  dir="$XDG_STATE_HOME/hopper/lanes/$repo"
  mkdir -p "$dir"
  jq -nc --arg ref "$1" --arg lane "$2" --arg at "$3" '{lane: (if $lane == "" then null else $lane end), ref: $ref,
    claimed_at: $at, block: null}' >"$dir/$number.json"
}

case_board_only() {
  setup_board
  hopper_run map --json
  hopper_run map --json --repo o/web
  hopper_run map --json --repo O/WEB
  hopper_run map --json --repo o/none
}

case_lanes() {
  setup_board
  lane_record o/app#10 lane-2 2026-12-10T10:00:00Z
  lane_record O/APP#4 lane-1 2026-12-10T10:00:00Z
  lane_record o/app#8 lane-3 2026-12-09T10:00:00Z
  lane_record o/app#1 lane-4 2026-12-09T10:00:00Z
  lane_record o/web#3 "" 2026-12-08T10:00:00Z
  hopper_run map --json
  # The claims are there, oldest first and #4 before #10, or the case would compare two empty lists.
  [ "$(jq -c '[.repos[] | .lanes[] | [.lane, .ref]]' "$SAME_OUT/$CALL.stdout")" = '[["lane-1","o/app#4"],["lane-2","o/app#10"]]' ] ||
    die "the lanes case shows no claims: $(cat "$SAME_OUT/$CALL.stdout")"
  printf 'nope\n' >"$XDG_STATE_HOME/hopper/lanes/o/app/10.json"
  hopper_run map --json
}

case_trains() {
  setup_board
  repo_folder o/app "$always"
  repo_folder o/zed
  echo '{"window": {"open": true, "reason": null}, "ready": 1, "checked_at": 1765000000, "cars": [
    {"pr": "o/app#20", "title": "Ready one", "item": "O/APP#1", "url": "u20", "ready": true},
    {"pr": "o/app#21", "title": "", "item": null, "url": "u21", "ready": false, "reasons": ["CI is red"]}]}' >"$TRAINS/o/app/last-check.json"
  train_state o/app 20261210-1 '{"id": "20261210-1", "status": "shipped", "cars": [{"number": 5}], "shipped_at": "2026-12-10T10:00:00Z"}'
  hopper_run map --json
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "review", "release": {"pr": 9},
    "stops": {"review": "2026-12-10T11:00:00Z"}, "cars": [{"number": 6, "title": "Six", "item": "o/APP#2", "url": "u6"}]}'
  hopper_run map --json
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "assembled", "created": "2026-12-10T09:00:00Z", "cars": false}'
  hopper_run map --json
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "deploy", "phase_at": "2026-12-10T12:00:00Z"}'
  hopper_run map --json
  echo why >"$TRAINS/o/app/stop"
  hopper_run map --json --repo o/app
  jq -c '.deploy = {"none": true}' <<<"$SETTINGS" >"$TRAINS/o/app/settings.json"
  hopper_run map --json --repo o/app
  jq -c '.deploy.verify.version_url = "https://app.example.com/version?x=1"' <<<"$SETTINGS" >"$TRAINS/o/app/settings.json"
  hopper_run map --json --repo o/app
}

case_busy() {
  local started
  setup_board
  repo_folder o/app "$always"
  started="$(ps -o lstart= -p $$ | sed 's/^ *//; s/ *$//')"
  busy() { # NAME JSON
    printf '%s\n' "$2" >"$TRAINS/o/app/$1"
  }
  busy busy.1.json "$(jq -nc --argjson pid $$ --arg s "$started" '{pid: $pid, started: $s, train: "20261210-3", doing: "assemble",
    since: "2026-12-10T10:00:00Z", testing: [1, 2]}')"
  busy busy.2.json "$(jq -nc --argjson pid $$ --arg s "$started" '{pid: $pid, started: $s, train: "20261210-4", doing: "assemble",
    since: "2026-12-10T09:00:00Z", testing: []}')"
  busy busy.3.json "$(jq -nc --argjson pid $$ --arg s "$started" '{pid: $pid, started: $s, train: "bad", doing: "assemble",
    since: "2026-12-10T08:00:00Z", testing: []}')"
  busy busy.4.json "$(jq -nc --arg s "$started" '{pid: 999999999, started: $s, train: "20261210-5", doing: "assemble",
    since: "2026-12-10T07:00:00Z", testing: []}')"
  busy busy.5.json nope
  hopper_run map --json --repo o/app
  train_state o/app 20261210-3 '{"id": "20261210-3", "status": "open", "phase": "ci", "cars": []}'
  busy busy.6.json "$(jq -nc --argjson pid $$ --arg s "$started" '{pid: $pid, started: $s, train: "20261210-3", doing: "depart",
    since: "2026-12-10T11:00:00Z", testing: []}')"
  hopper_run map --json --repo o/app
  rm "$TRAINS"/o/app/busy.*.json # they name this shell, which isn't the same in the two runs
}

case_damaged() {
  local broken="hopper: couldn't put together the map of o/app from its train state in $TRAINS/o/app."
  setup_board
  repo_folder o/app "$always"
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "review", "cars": "x"}'
  hopper_run map --json
  train_state o/app 20261210-2 '{"id": "20261210-2", "status": "open", "phase": "review", "cars": []}'
  echo '{"cars": [{"pr": "no number"}]}' >"$TRAINS/o/app/last-check.json"
  hopper_run map --json
  differs_like stderr '*' "$broken" "jq's own errors are no longer shown before the sentence"
  echo '{"cars": [{"pr": "o/app#x"}]}' >"$TRAINS/o/app/last-check.json"
  hopper_run map --json
  differs_like stderr '*' "$broken" "jq's own errors are no longer shown before the sentence"
  echo '{"cars": [{"pr": "o/app#1.5", "ready": true}]}' >"$TRAINS/o/app/last-check.json"
  hopper_run map --json
  echo '{"cars": [3]}' >"$TRAINS/o/app/last-check.json"
  hopper_run map --json
  differs_like stderr '*' "$broken" "jq's own errors are no longer shown before the sentence"
  echo '{"cars": [{"pr": "o/app#Inf", "ready": true}]}' >"$TRAINS/o/app/last-check.json"
  hopper_run map --json
  differs_like stdout '*' '' "a car number that isn't finite is damaged, as #x is (jq made it the largest double)"
  differs stderr '' "$broken" "a car number that isn't finite is damaged, as #x is"
  differs code 0 1 "a car number that isn't finite is damaged, as #x is"
  rm "$TRAINS/o/app/last-check.json"
  jq -c '.deploy.verify.version_url = 5' <<<"$SETTINGS" >"$TRAINS/o/app/settings.json"
  hopper_run map --json
  differs_like stderr '*' "$broken" "jq's own errors are no longer shown before the sentence"
}

# Says the board was last tried long ago, so that the next snapshot asks GitHub, however slow this machine is.
tried_long_ago() {
  local f="$XDG_STATE_HOME/hopper/map/board.json"
  jq -c '.tried_at = 1' "$f" >"$f.new" && mv "$f.new" "$f"
}

case_board_max_age() {
  local board="$XDG_STATE_HOME/hopper/map/board.json" cant
  setup_board
  hopper_run map --json --board-max-age 60
  hopper_run map --json --board-max-age 60
  answer_exit HopperProject 1 'gh: down'
  tried_long_ago
  hopper_run map --json --board-max-age 60
  hopper_run map --json --board-max-age 60
  rm "$board"
  hopper_run map --json --board-max-age 60
  # gh says something on a read that works.
  answer_exit HopperProject 0
  rm "$board"
  hopper_run map --json --board-max-age 60
  differs stderr 'gh: down

' 'gh: down' "no empty line after what gh said"
  rm "$MOCK_GH_DIR/HopperProject.err"
  printf '{"owner":"o","project":"2","tried_at":1,"read_at":1,"error":null,"board":{"items":[]}}\n' >"$board"
  hopper_run map --json --board-max-age 60
  printf 'nope\n' >"$board"
  hopper_run map --json --board-max-age 60
  rm "$board"
  mkdir "$board"
  hopper_run map --json --board-max-age 60
  cant="hopper: couldn't save the board in $board, so every snapshot reads it from GitHub."
  differs stderr '' "$cant" "a folder in board.json's place is no longer written into"
  rm -r "$board" # the old version left its temporary file in it
}

case_no_project() {
  use_mock_gh
  hopper_run map --json
  write_config owner=o project=x
  hopper_run map --json
  write_config owner=o project=1
  answer_exit HopperProject 1 'gh: no'
  hopper_run map --json
}

case_options() {
  local args
  setup_board
  for args in '--json --repo' '--json --repo app' '--json --board-max-age' '--json --board-max-age 1.5' '--json --board-max-age 1234567' \
    '--port' '--port 0' '--port 65536' '--port 08' '--port x' '--json --port 9' '--json --no-open' '--json --lan' \
    '--json --link' '--json --new-token' '--lan --link' '--link --new-token' '--new-token --port 7811' '--new-token --no-open' \
    '--link --no-open' '--repo o/app' '--board-max-age 5' '--x' 'install --x' 'install --port' 'install --port 0' \
    'uninstall x' '--json --json --repo o/app --repo o/web'; do
    # shellcheck disable=SC2086 # one word per argument
    hopper_run map $args
  done
}

case_install_on_linux() {
  setup_board
  export HOPPER_OWNER='o"x' HOPPER_PROJECT=5 GH_CONFIG_DIR="$HOME/gh 100%"
  hopper_run map install
  hopper_run map install --lan --port 9000 --dry-run
  hopper_run map uninstall
}
