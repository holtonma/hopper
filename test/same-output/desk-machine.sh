# shellcheck shell=bash
# hopper desk machine, which desk brief runs on the other machines, for scripts/same-output.
# shellcheck disable=SC2034,SC2119 # COMMAND is read by scripts/same-output; desk_setup may go without arguments
COMMAND="desk machine"
# shellcheck source=desk.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/desk.bash"

machine() { hopper_run desk machine --json; }

case_usage() {
  desk_setup
  hopper_run desk machine
  hopper_run desk machine ''
  hopper_run desk machine x
  hopper_run desk machine --json x
  hopper_run desk machine --help
  HOPPER_DESK_REX_WAIT=10s hopper_run desk machine --json
  HOPPER_DESK_REX_WAIT=0 hopper_run desk machine --json
  HOPPER_DESK_REX_WAIT='' hopper_run desk machine --json
  HOPPER_DESK_WAIT=x hopper_run desk machine --json
}

case_trains() {
  desk_setup
  local state n=0
  repo_folder o-x/app
  repo_folder o/app "$always"
  mkdir -p "$TRAINS/o/off"
  for state in '{"status":"shipped","shipped_at":"S","merged_at":"M","updated":"U","cars":[{"number":1}]}' \
    '{"status":"shipped","shipped_at":false,"merged_at":"M"}' '{"status":null}' '{}' '{"cars":null}' '{"cars":["x"]}' '{"cars":[{}]}' '[]' 'nope' \
    '{"settings":null}' '{"settings":"x"}' '{"settings":{"deploy":"x"}}' '{"settings":{"deploy":{"none":"true"},"notify":{"push":null}}}' \
    '{"settings":{"deploy":{"none":true},"notify":{"push":false}}}' '{"settings":{"notify":[]}}' '{"status":"open","phase":"ci"}'; do
    n=$((n + 1))
    rm -rf "$TRAINS/o/app/runs"
    train_state o/app 20261210-1 '{"status":"old"}'
    train_state o/app 20261210-2 "$state"
    machine
    # The newest must be readable, or the repo's whole state isn't.
    train_state o/app 20261210-3 '{"status":"abandoned","abandoned_for":"review"}'
    train_state o/app 20261210-10 '{"status":"shipped"}'
    machine
  done
}

case_claims() {
  desk_setup
  local dir="$XDG_STATE_HOME/hopper/lanes/o/app" record n=0
  mkdir -p "$dir" "$XDG_STATE_HOME/hopper/lanes/.o/app" "$dir/folder.json"
  for record in '{"lane":"a","ref":"o/app#1","claimed_at":"T3"}' '{"lane":"block:a","ref":"o/app#2","claimed_at":"T1"}' \
    '{"lane":null,"ref":"o/app#3","claimed_at":"T2","block":"block:b"}' '{"ref":"o/app#4","claimed_at":"T2","block":7}' \
    '{"lane":7,"ref":"o/app#5","claimed_at":"T"}' '{"lane":"a","ref":"o/app#0","claimed_at":"T"}' '{"lane":"a","ref":"app#5","claimed_at":"T"}' \
    '{"lane":"a","ref":5,"claimed_at":"T"}' '{"lane":"a","ref":"o/app#5"}' '[]' 'nope' \
    '{"lane":"a","ref":"o/app#6","claimed_at":"T0"} {"lane":"b","ref":"o/app#7","claimed_at":"T9"} x'; do
    n=$((n + 1))
    printf '%s\n' "$record" >"$dir/$n.json"
  done
  cp "$dir/1.json" "$dir/other.txt"
  cp "$dir/1.json" "$XDG_STATE_HOME/hopper/lanes/.o/app/1.json"
  machine
  rm bin/rex
  machine
  rm bin/rex-pair
  machine
}

case_panes() {
  desk_setup
  repo_folder o/app
  repo_folder o/web
  claim o/app 1 '"lane-1"' '"block:lane"'
  pane_file lane '"role":"lane","repo":"O/App"'
  pane_file lane2 '"role":"lane","repo":7,"registered":8,"paused":null'
  pane_file odd '"role":"lane","paused":"x"'
  pane_file odd2 '"role":"lane","paused":{"reset_local":7,"sent":"no"}'
  pane_file norole '"repo":"o/app"'
  pane_file c1 '"role":"conductor","repo":"O/App","registered":"R1"'
  pane_file c2 '"role":"conductor","repo":"o/app","registered":"R3"'
  pane_file c3 '"role":"conductor","repo":"o/app","registered":"R2","paused":{"reset_local":"later"}'
  echo '{"role":"lane"}' >"$XDG_STATE_HOME/hopper/wake/none.json"
  echo '{"block":7,"role":"lane"}' >"$XDG_STATE_HOME/hopper/wake/seven.json"
  echo '[]' >"$XDG_STATE_HOME/hopper/wake/list.json"
  echo idle >panes/c1
  echo working >panes/c3
  echo 'done' >panes/lane
  echo screen >panes/lane2
  printf 'x\n  esc to interrupt\n' >panes/lane2.screen
  machine
  rm panes/c1 panes/c3
  machine
  rm bin/rex
  machine
}

case_reviews() {
  desk_setup
  checkout_of app https://github.com/O/App.git
  checkout_of long git@github.com:o/a-very-long-repository-name-that-does-not-fit-in-a-review-id-at-all.git
  mkdir -p plain
  local id n
  repo_folder o/app
  train_state o/app 20261211-1 '{"id":"20261211-1","status":"open","phase":"ci","review_id":"train-1"}'
  claim o/app 1 '"a"' null T1
  claim o/app 1234567890 '"b"' null T2
  claim o/a-very-long-repository-name-that-does-not-fit-in-a-review-id-at-all 7 '"c"' null T3
  for id in hopper-app-1 hopper-app-1-1 hopper-app-1-2 hopper-app-1-21 hopper-app-1-02 hopper-app-11-2 hopper-app-1-x hopper-app-1-1234567890 \
    hopper-web-1-2 train-1 hopper-app-1234567890; do
    reviews "[[\"$id\",\"app\",\"T\",3,\"SHIP\",\"round\"]]"
    machine
  done
  for n in '' -2 -12; do
    for id in hopper-a-very-long-repository-name-that-does-not-fit-in-a-review-7 hopper-a-very-long-repository-name-that-does-not-fit-in-a-revi-7 \
      hopper-a-very-long-repository-name-that-does-not-fit-in-a-rev-7; do
      reviews "[[\"$id$n\",\"long\",\"T\",3,\"SHIP\",\"round\"]]"
      machine
    done
  done
  # The newest; of two that started at the same time, the last one. One without a time is the oldest.
  reviews '[["hopper-app-1","app","T2",1,"SHIP","round"],["hopper-app-1-2","app","T2",2,"HOLD","round"],["hopper-app-1-3","app",null,3,"HOLD","round"],
    ["hopper-app-1-4","plain","T9",4,"HOLD","round"],["hopper-app-1-5","gone","T9",5,"HOLD","round"],["hopper-app-1-6",null,"T9",6,"HOLD","round"]]'
  machine
  echo 1 >rex-pair.code
  machine
  for n in 49 50 51; do
    reviews "$(jq -nc --argjson n "$n" '[range($n) | ["hopper-app-\(. + 100)", "app", "T", 1, "SHIP", "round"]]')"
    machine
  done
  for n in '[]' '{}' 'null' 'nope' '' '[1,{"run":1,"item":{}},{"run":"hopper-app-1","item":[]},{"run":"hopper-app-1","item":{}}]'; do
    printf '%s\n' "$n" >reviews.json
    machine
  done
  rm "$TRAINS/o/app/runs/20261211-1/state.json"
  train_state o/app 20261211-2 '{"id":"20261211-9","status":"open"}'
  reviews '[]'
  machine
  local says="hopper: couldn't put together the state of this machine; check $TRAINS and $XDG_STATE_HOME/hopper/lanes."
  differs stderr "$says" "hopper: can't read the state of the open train in $TRAINS/o/app/runs/20261211-9/state.json.
$says" 'it names the file now'
}

case_damaged() {
  desk_setup
  echo '{}' >"$DESK.x"
  events_log 3
  mkdir -p "$DESK"
  local text
  for text in 2 3 4 0 00 08 x '' '2 3' $'2\n\n' 1234567890123456789; do
    printf '%s\n' "$text" >"$DESK/cursor"
    machine
  done
  rm "$DESK/cursor"
  mkdir "$DESK/cursor"
  machine
  rm "$XDG_STATE_HOME/hopper/events.jsonl"
  mkdir "$XDG_STATE_HOME/hopper/events.jsonl"
  machine
  echo '{"next":3,"notes":[{"n":2,"at":"T","text":"a\u0007b","more":1}],"more":2}' >"$DESK/notes.json"
  machine
  mkdir -p "$XDG_STATE_HOME/hopper"
  echo 'not a folder' >"$XDG_STATE_HOME/hopper/wake"
  machine
}
