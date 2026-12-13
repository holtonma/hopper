# shellcheck shell=bash
# hopper train window, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train window"

EXAMPLE="$SAME_ROOT/test/fixtures/train/conductor.json"

edited() { # JQ-EDIT: the example, changed
  jq "$1" "$EXAMPLE" >c.json
}
at_each() { # EPOCHS...
  local at
  for at in "$@"; do hopper_run train window c.json --at "$at"; done
}

case_arguments() {
  hopper_run train window
  hopper_run train window "$EXAMPLE"
  hopper_run train window --at 5
  hopper_run train window "$EXAMPLE" --at
  hopper_run train window "$EXAMPLE" --at ''
  hopper_run train window "$EXAMPLE" --at soon
  hopper_run train window "$EXAMPLE" --at -5
  hopper_run train window "$EXAMPLE" --at 1.5
  hopper_run train window "$EXAMPLE" --at $'5\n'
  hopper_run train window "$EXAMPLE" "$EXAMPLE" --at 5
  hopper_run train window '' "$EXAMPLE" --at 5
  hopper_run train window "$EXAMPLE" --nope --at 5
  hopper_run train window "$EXAMPLE" --at 5 --at 1799247600
  hopper_run train window nope.json --at 5
  hopper_run train window . --at 5
  hopper_run train window --help
  edited '.version = 3'
  at_each 5
  printf '{' >c.json
  at_each 5
  edited .
  chmod 000 c.json
  at_each 5
}

case_each_day_and_edge() {
  edited .
  # From Monday 2027-01-04 in New York: before 08:00, at it, before 20:00 and at it.
  local day
  for day in 0 1 2 3 4 5 6; do
    at_each $((1799067599 + day * 86400)) $((1799067600 + day * 86400)) \
      $((1799110799 + day * 86400)) $((1799110800 + day * 86400))
  done
}

case_clock_changes() {
  edited '.windows.open = [{"days": ["sun"], "from": "01:30", "to": "03:00"}]'
  # 2027-03-14: 01:59 EST is followed by 03:00 EDT. 2027-11-07: 01:59 EDT is followed by 01:00 EST.
  at_each 1805005740 1805005799 1805007599 1805007600 1805009400 \
    1825565340 1825565400 1825567199 1825567200 1825568999 1825569000 1825574399 1825574400
}

case_blackouts() {
  edited '.windows.blackouts += [{"from": "2027-04-10T00:00", "to": "2027-05-01T00:00"},
    {"from": "2027-06-01T00:00", "to": "2027-06-02T00:00", "why": false},
    {"from": "2027-07-01T00:00", "to": "2027-07-02T00:00", "why": {"a": [1, "é"]}},
    {"from": "2027-08-01T00:00", "to": "2027-08-02T00:00", "why": ""}]'
  # The first one from its start to its end, the one that overlaps it, then one of each reason.
  at_each 1807181999 1807182000 1807279200 1807487999 1807488000 1809143999 1809144000 1811865600 1814457600 1817136000
}

case_other_zones() {
  local zone
  for zone in UTC Asia/Kolkata Pacific/Chatham Etc/GMT+5 EST5EDT 'Europe/London\n'; do
    edited ".windows.timezone = \"$zone\""
    at_each 0 1799247600 1811865600 007
  done
  edited '.windows.open = [{"days": ["wed"], "from": "00:00", "to": "24:00"}]'
  at_each 1799211599 1799211600 1799297999 1799298000 4102444800 253402300800 99999999999
}

case_too_large() {
  edited .
  at_each 99999999999999999999999
  differs_like stderr "*hopper: couldn't work out the deploy window." "hopper: couldn't work out the deploy window." \
    "without the date command's own message before ours"
}
