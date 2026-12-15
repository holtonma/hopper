# shellcheck shell=bash
# The board and the helpers of the cases for commands that change it (#96).

# shellcheck disable=SC2034 # read by the case files
ITEMS='[
  {"id": "I1", "ref": "o/app#1", "priority": "P1", "status": "Todo", "queue": 2},
  {"id": "I2", "ref": "O/App#2", "priority": "P0", "status": "In Progress", "queue": 1},
  {"id": "I3", "ref": "o/app#3", "status": "Needs you", "blocked_by": [{"ref": "o/app#1"}, {"ref": "o/web#9"}]},
  {"id": "I4", "ref": "o/app#4", "priority": "P3", "status": "Done", "state": "CLOSED"},
  {"id": "P5", "ref": "o/app#5", "kind": "pr", "priority": "P2", "queue": 4.5},
  {"id": "I6", "ref": "o/app#6", "archived": true, "status": "In review"},
  {"id": "I7", "ref": "o/app#7", "blocked_by": [{"ref": "o/app#1"}, {"ref": "o/app#4", "state": "CLOSED"}]},
  {"id": "I9", "ref": "o/web#9", "status": "Todo", "queue": 7, "blocked_by": [{"ref": "o/app#7"}]}]'

board() { # [ITEMS] [FIELDS]
  use_mock_gh
  write_config owner=o project=1
  answer issue-view '{"state": "OPEN", "comments": []}'
  answer pr-view '{"state": "OPEN", "comments": []}'
  answer HopperItemId '{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue","id":"C_new"}}}}'
  answer HopperAdd '{"data":{"addProjectV2ItemById":{"item":{"id":"I_new","fieldValueByName":null}}}}'
  answer HopperLaneItems '{"data":{"nodes":[]}}'
  with_project "${1:-$ITEMS}" "${2:-$STD_FIELDS}"
}

# The same board, with a Status field that has no options, and without the other fields.
bare_board() {
  board "$ITEMS" '[{"id": "F_ST", "name": "Status", "dataType": "SINGLE_SELECT", "options": []}]'
}

# The same board, with no fields but the title.
no_fields() {
  board "$ITEMS" '[{"id": "F_T", "name": "Title", "dataType": "TITLE"}]'
}

# A record of which lane has o/app#N.
record() { # N LANE-JSON
  mkdir -p "$XDG_STATE_HOME/hopper/lanes/o/app"
  printf '{"lane": %s, "ref": "o/app#%s", "claimed_at": "2026-12-12T15:04:05Z"}\n' "$2" "$1" \
    >"$XDG_STATE_HOME/hopper/lanes/o/app/$1.json"
}

# Run hopper while a live process holds the lock FOLDER, after one that died had it, and with a wait
# that isn't a number.
locked() { # FOLDER ARGS...
  local dir="$XDG_STATE_HOME/hopper/$1"
  shift
  mkdir -p "$dir"
  : >"$dir/pid.$$"
  export HOPPER_LANE_LOCK_WAIT=0
  hopper_run "$@"
  unset HOPPER_LANE_LOCK_WAIT
  dead_pid
  mv "$dir/pid.$$" "$dir/pid.$DEAD_PID"
  hopper_run "$@"
  export HOPPER_LANE_LOCK_WAIT=x
  hopper_run "$@"
  unset HOPPER_LANE_LOCK_WAIT
}

# Run hopper with a file where its state folder should be. FOLDER is what it can't make in there.
no_state() { # FOLDER ARGS...
  local state="$XDG_STATE_HOME" folder="$HOME/a-file/hopper$1"
  shift
  : >"$HOME/a-file"
  XDG_STATE_HOME="$HOME/a-file"
  hopper_run "$@"
  XDG_STATE_HOME="$state"
  differs_like stderr "mkdir: *
hopper: can't create $folder" "hopper: can't create $folder" "mkdir's own words came before hopper's"
}

# Run hopper with each of these routes of the mock gh failing in turn. ROUTE.2 is its second call.
failing() { # ROUTES ARGS...
  local route routes="$1"
  shift
  for route in $routes; do
    rm -f "${MOCK_GH_DIR:?}"/.count.*
    answer_exit "$route" 1 "gh: no $route"
    hopper_run "$@"
    rm "${MOCK_GH_DIR:?}/${route:?}.exit" "${MOCK_GH_DIR:?}/${route:?}.err"
  done
}
