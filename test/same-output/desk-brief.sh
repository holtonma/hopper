# shellcheck shell=bash
# hopper desk brief, for scripts/same-output.
# shellcheck disable=SC2016,SC2028,SC2034 # scripts for a fake to expand; COMMAND is read by scripts/same-output
# shellcheck disable=SC2030,SC2031 # the folders of another machine are set in a subshell on purpose
COMMAND="desk brief"
# shellcheck source=desk.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/desk.bash"

case_usage() {
  desk_setup
  hopper_run desk
  hopper_run desk ''
  hopper_run desk --help
  hopper_run desk nope
  hopper_run desk nope --help
  hopper_run desk brief --help
  hopper_run desk brief x
  hopper_run desk brief ''
  hopper_run desk brief --json x
  hopper_run desk brief --json --json
  local v
  for v in 10s 0 1.5 10000 08 ' 5' x; do
    HOPPER_DESK_WAIT="$v" hopper_run desk brief
    HOPPER_DESK_REX_WAIT="$v" hopper_run desk brief
  done
  HOPPER_DESK_WAIT=x HOPPER_DESK_REX_WAIT=y hopper_run desk brief
  HOPPER_DESK_WAIT='' HOPPER_DESK_REX_WAIT='' hopper_run desk brief
}

case_bad_hosts() {
  local line
  for line in 'machine=' 'machine=-oProxyCommand=x' 'machine=@mini' 'machine= mini' 'machine=mi/ni' 'machine=mini;ls' 'machine=mïni'; do
    desk_setup 'machine=good' "$line"
    hopper_run desk brief
  done
  rm "$XDG_CONFIG_HOME/hopper/config"
  hopper_run desk brief
}

case_nothing_here() {
  desk_setup
  rm bin/rex bin/rex-pair
  briefs
  with_project '[]'
  briefs
  comments '[]'
  with_project '[{"id": "I1", "ref": "o/app#1", "status": "Done"}]'
  briefs
}

case_everything() {
  desk_setup
  checkout_of app https://github.com/O/App.git
  checkout_of web git@github.com:o/web.git
  repo_folder o/app "$always"
  repo_folder o/web "$always | .deploy = {none: true}"
  repo_folder o/new
  train_state o/app 20261210-1 '{"id":"20261210-1","status":"shipped","shipped_at":"S1","cars":[{"number":4},{"number":5}]}'
  train_state o/app 20261210-2 '{"id":"20261210-2","status":"reverted","merged_at":"M2","updated":"U2"}'
  train_state o/app 20261210-10 '{"id":"20261210-10","status":"revert-failed","updated":"U10","settings":{"notify":{"push":false}}}'
  train_state o/app 20261211-1 '{"id":"20261211-1","status":"open","phase":"verify","review_id":"train-o-app-20261211-1","cars":[{"number":1}]}'
  train_state o/web 20261210-1 '{"id":"20261210-1","status":"shipped","shipped_at":"S1","settings":{"deploy":{"none":true}}}'
  train_state o/web 20261210-2 '{"id":"20261210-2","status":"revert-failed","settings":{"deploy":{"none":true}}}'
  printf 'a reason\nT\n' >"$TRAINS/o/web/stop"
  printf '{"window":{"open":true,"reason":null},"settings_errors":[],"ready":2,"checked_at":5,"cars":[]}\n' >"$TRAINS/o/app/last-check.json"
  claim o/app 1 '"lane-1"' '"block:a"'
  claim o/app 2 '"lane-2"' '"block:b"' 2026-12-11
  claim O/Web 11 null null 2026-12-10
  claim o/web 9 '"block:c"'
  pane_file a '"role":"lane","repo":"o/app","registered":"R1"'
  pane_file b '"role":"lane","repo":"o/app","registered":"R2","paused":{"reset_local":"Sat 3pm"}'
  pane_file d '"role":"lane","repo":null'
  pane_file e '"role":"conductor","repo":"O/App","registered":"R1","paused":{"reset_local":"Sat 3pm","sent":true}'
  pane_file f '"role":"conductor","repo":"o/app","registered":"R0"'
  pane_file g '"role":"conductor","repo":"o/web","registered":"R0","paused":{"reset_local":"Sun 4pm"}'
  pane_file h '"role":"desk","repo":null'
  : >"$XDG_STATE_HOME/hopper/wake/block_g.refresh"
  local name
  for name in a:working b:blocked c:hung d:broken e:idle g:screen; do echo "${name#*:}" >"panes/${name%:*}"; done
  printf '⏺ Done.\n\n────────\n❯ \n────────\n  auto mode\n' >panes/g.screen
  reviews '[["hopper-app-1","app","2026-12-12T01",1,"SHIP","round"],["hopper-app-1-2","app","2026-12-12T03",4,"HOLD","audit"],
    ["hopper-app-12","app","2026-12-12T05",5,"SHIP","round"],["hopper-app-1-3","web","2026-12-12T06",6,"SHIP","round"],
    ["train-o-app-20261211-1","app","2026-12-12T07",2,null,"round"],["hopper-web-11","web",null,null,null,null]]'
  events_log 4
  hopper_run desk cursor 2
  hopper_run desk note "a note"
  HOPPER_DESK_REX_WAIT=2 briefs
  echo 'for all' >"$TRAINS/stop-all"
  HOPPER_DESK_REX_WAIT=2 hopper_run desk brief
}

case_other_machines() {
  desk_setup 'machine=me@mini   # the small one' machine=me@mini machine=off machine=quiet machine=bare machine=not-run machine=old \
    machine=junk machine=two machine=killed machine=failed machine=failed-quietly machine=hung machine=none
  mkdir -p mini/.local/bin
  ln -s "$HOPPER" mini/.local/bin/hopper
  printf 'export HOME=%q XDG_STATE_HOME=%q\necho "Welcome!" >&2\neval "$1"\n' "$HOME/mini" "$HOME/mini/state" >hosts/me@mini
  (
    export XDG_STATE_HOME="$HOME/mini/state"
    TRAINS="$XDG_STATE_HOME/hopper/trains"
    repo_folder o/far "$always"
    claim o/app 1 '"lane-9"'
    claim o/app 5 '"lane-8"'
    events_log 3
    HOPPER_DESK_REX_WAIT=5 "$HOPPER" desk note 'on the mini' >/dev/null
  )
  echo 'printf "first\nssh: connect to host off port 22: \tno\n \n" >&2; exit 255' >hosts/off
  echo 'exit 255' >hosts/quiet
  echo 'exit 127' >hosts/bare
  echo 'exit 126' >hosts/not-run
  echo 'echo "hopper: unknown command: desk" >&2; exit 2' >hosts/old
  echo 'echo "{\"v\": 1}"' >hosts/junk
  echo 'echo "{} {}"' >hosts/two
  echo 'kill -KILL $$' >hosts/killed
  echo 'printf "a\nhopper: it broke, %0300d\n" 1 >&2; exit 1' >hosts/failed
  echo 'exit 7' >hosts/failed-quietly
  echo 'exec sleep 300' >hosts/hung
  local way
  for way in json text; do
    if [ "$way" = json ]; then HOPPER_DESK_WAIT=6 hopper_run desk brief --json; else HOPPER_DESK_WAIT=6 hopper_run desk brief; fi
    differs_like stderr '*Killed*ssh -o BatchMode=yes*' '' "bash's own words about an ssh that was killed"
  done
  rm mini/.local/bin/hopper
}

# Each wrong type makes the whole answer unreadable; what isn't used may be anything.
case_odd_answers() {
  desk_setup machine=mini
  local good='{"v":1,"cursor":{"saved":null,"end":3,"from":3},"notes":[{"n":1,"at":"T","text":"x"}],
    "trains":[{"repo":"o/far","enabled":true,"stopped":null,"window":{"open":false,"reason":"r"},"ready":null,"today":1,"budget":null,
      "open_train":{"id":"t","phase":null,"hold":true},"recent":[{"id":"a","status":null,"when":null,"cars":[1],"merge_only":false,"notify":true}]},
      {"repo":"o/bad","error":"why"}],
    "lanes":[{"repo":"o/app","lane":null,"ref":"O/APP#1","claimed_at":"T","block":"block:a","registered":true,
      "pane":{"block":"block:a","state":"idle","paused_until":null},"review":{"run":"r","kind":null,"n":null,"outcome":"ok","verdict":null}},
      {"repo":"o/app","lane":"x","ref":"o/app#5","claimed_at":"T","block":"block:z","registered":true,"review":null,"review_limit":50},
      {"repo":"o/app","lane":"y","ref":"o/app#6","claimed_at":"T","block":"block:z","registered":true},
      {"repo":"o/app","lane":"z","ref":"o/app#7","claimed_at":"T","block":null,"registered":true}],
    "conductors":[{"repo":"o/far","registered":true,"train":"t","phase":null,"pane":null,"review":null,"review_limit":50}]}' edit
  echo 'cat "$HOME/answer"' >hosts/mini
  for edit in . '.extra = [1]' '.name = "me" | .local = true' '.error = "mine"' '.v = 1.0' '.notes_error = "n"' '.cursor.error = "e"' \
    '.lanes[0].pane.refresh = true' '.lanes[0].review.kind = "audit"' '.trains[0].stopped = {}' 'del(.trains[0].window)' \
    '.v = 2' '.v = "1"' '[.]' 'null' '.cursor = null' '.cursor.from = "1"' '.cursor.saved = {}' '.notes = null' '.notes[0].n = "1"' \
    '.notes[0].text = {}' '.notes_error = 1' '.trains = {}' '.trains[0].repo = null' '.trains[0].enabled = null' '.trains[0].stopped = "x"' \
    '.trains[0].window.open = 1' '.trains[0].ready = "1"' '.trains[0].open_train.id = null' '.trains[0].open_train.hold = 1' \
    '.trains[0].recent = [1]' '.trains[0].recent[0].cars = [null]' '.trains[0].recent[0].notify = null' 'del(.trains[0].recent)' \
    '.trains[1].error = null' '.lanes[0] = 5' '.lanes[0].ref = 5' '.lanes[0].registered = null' '.lanes[0].pane.state = "odd"' \
    '.lanes[0].review.run = null' '.lanes[0].review_limit = null' '.lanes[0].review_limit = "x"' '.conductors[0].repo = []' \
    '.conductors[0].review_limit = null' '.conductors[0].train = 1'; do
    jq -c "$edit" <<<"$good" >answer
    hopper_run desk brief --json
  done
  jq -c . <<<"$good" >answer
  hopper_run desk brief
  jq -c '.lanes[0].pane.refresh = true | .trains[0].stopped = {} | .notes_error = "n" | .cursor.error = "e"' <<<"$good" >answer
  hopper_run desk brief
  printf '' >answer
  hopper_run desk brief
}

case_no_board() {
  desk_setup
  claim o/app 1 '"lane-1"'
  claim o/app 5 '"lane-5"'
  answer_exit HopperProject 1 'no network'
  briefs
  answer_exit HopperProject 1 'Post "https://api.github.com/graphql": net/http: TLS handshake timeout'
  briefs
  desk_setup
  rm "$MOCK_GH_DIR/HopperProject.exit" "$MOCK_GH_DIR/HopperProject.err"
  answer HopperProject '{"data":{"repositoryOwner":null}}'
  briefs
  write_config owner=o
  hopper_run desk brief
  write_config owner=o project=x
  hopper_run desk brief
}

case_no_comments() {
  desk_setup
  local good edit
  good="$(cat "$MOCK_GH_DIR/HopperLaneItems.out")"
  for edit in '{data: {}}' '{data: {nodes: {}}}' '[]' '"x"' '.data.nodes = [null] + .data.nodes' '.data.nodes[2] = null' 'del(.data.nodes[2])' \
    '.data.nodes[2].comments = null' 'del(.data.nodes[2].comments)' '.data.nodes[2].comments = {}' '.data.nodes[2].comments.nodes = null' \
    '.data.nodes[2].comments.nodes = {"a": "x"}' '.data.nodes[2].comments.nodes = 7' '.data.nodes[2].comments = "x"' '.data.nodes[2] = "x"' \
    '.data.nodes[2].id = 7' '.data.nodes[2].comments.nodes = ["x"]' '.data.nodes[2].comments.nodes[0].body = 7' \
    '.data.nodes[2].comments.nodes[0].body = null' '.data.nodes[2].comments.nodes[0].createdAt = {}' \
    '.data.nodes[2].comments.nodes[0].createdAt = null' '.data.nodes[2].comments.nodes += [null]'; do
    jq -c "$edit" <<<"$good" >"$MOCK_GH_DIR/HopperLaneItems.out"
    hopper_run desk brief --json
  done
  echo 'not json' >"$MOCK_GH_DIR/HopperLaneItems.out"
  briefs
  answer_exit HopperLaneItems 1 'gh: no (HTTP 401)'
  briefs
  answer_exit HopperLaneItems 1 'Post "https://api.github.com/graphql": net/http: TLS handshake timeout'
  briefs
}

# More than GitHub takes at a time, in two pages, with an item that has too many labels.
case_big_board() {
  desk_setup
  answer HopperProject.1 "$(project_page "$(jq -nc '[range(1; 101) | {id: "I\(.)", ref: "o/app#\(.)", title: "long \(.)"}]')" "$STD_FIELDS" true c1)"
  answer HopperProject.2 "$(project_page "$(jq -nc '[range(101; 131) | {id: "I\(.)", ref: "o/app#\(.)", title: "long \(.)"}]')")"
  comments "$(jq -nc '[range(1; 131) | ["o/app#\(.)"]]')"
  hopper_run desk brief --json
}

case_damaged_files() {
  desk_setup
  repo_folder o/app "$always"
  repo_folder o/web
  train_state o/app 20261211-1 '{"status":"shipped","shipped_at":"S1"}'
  train_state o/app 20261211-2 '{"status":"shipped","shipped_at":"S2"}'
  echo '{"id"' >"$TRAINS/o/app/runs/20261211-1/state.json"
  train_state o/web 20261211-1 '{"id"'
  mkdir -p "$DESK" "$XDG_STATE_HOME/hopper/lanes/o/app"
  printf junk >"$DESK/notes.json"
  printf junk >"$DESK/cursor"
  events_log 1
  printf junk >"$XDG_STATE_HOME/hopper/lanes/o/app/7.json"
  claim o/app 1 '"lane-1"'
  pane_file a '"role":"lane","repo":"o/app"'
  printf junk >"$XDG_STATE_HOME/hopper/wake/block_b.json"
  briefs
  chmod 000 "$XDG_STATE_HOME/hopper/events.jsonl"
  briefs
  rm -r "$XDG_STATE_HOME/hopper/wake"
  echo 'not a folder' >"$XDG_STATE_HOME/hopper/wake"
  hopper_run desk brief
}
