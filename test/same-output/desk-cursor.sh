# shellcheck shell=bash
# hopper desk cursor, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="desk cursor"
# shellcheck source=desk.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/desk.bash"

case_save_and_print() {
  local n
  hopper_run desk cursor
  hopper_run desk cursor 0
  hopper_run desk cursor 1
  events_log 3
  for n in 1 3 4 '' ' 1' 00 08 -1 1.0 x 123456789012345678 1234567890123456789; do
    hopper_run desk cursor "$n"
    hopper_run desk cursor
  done
  hopper_run desk cursor 1 2
  hopper_run desk cursor 1 --help
  hopper_run desk cursor --help
  hopper_run desk cursor --json
}

case_damaged() {
  local text
  events_log 3
  mkdir -p "$DESK"
  for text in '' junk '1 2' 01 1234567890123456789 $'2\n\n'; do
    printf '%s\n' "$text" >"$DESK/cursor"
    hopper_run desk cursor
  done
  printf 2 >"$DESK/cursor"
  hopper_run desk cursor
  rm "$DESK/cursor"
  mkdir "$DESK/cursor"
  hopper_run desk cursor
}

case_folders() {
  mkdir -p "$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run desk cursor 0
  rmdir "$XDG_STATE_HOME/hopper/events.jsonl"
  events_log 3
  echo x >"$DESK"
  hopper_run desk cursor
  hopper_run desk cursor 1
  rm "$DESK"
  mkdir -p "$DESK"
  chmod 500 "$DESK"
  hopper_run desk cursor 1
  differs_like stderr "*Permission denied*hopper: can't write $DESK/cursor" "hopper: can't write $DESK/cursor" "bash's own words"
}
