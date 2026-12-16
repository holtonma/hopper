#!/usr/bin/env bats
# The deploy window is worked out twice until #99 and #100 have moved what uses the shell's
# window_state: the gate, train next and depart. hopper train window and train status use the Go one.
# This keeps the two the same (#93).

load '../helpers'

EXAMPLE="$REPO_ROOT/test/fixtures/train/conductor.json"

setup() { use_temp_home; }

@test "window: the gate's window_state and hopper train window always agree (#93)" {
  local edit at times both=0 shell
  while IFS='|' read -r times edit; do
    jq "$edit" "$EXAMPLE" >"$BATS_TEST_TMPDIR/c.json"
    for at in $times; do
      # shellcheck disable=SC2016 # for the inner shell to expand
      shell="$(bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"; window_state "$(cat "$2")" "$3"' \
        _ "$REPO_ROOT" "$BATS_TEST_TMPDIR/c.json" "$at")"
      [ -n "$shell" ]
      run "$HOPPER" train window "$BATS_TEST_TMPDIR/c.json" --at "$at"
      assert_success
      assert_output "$shell"
      both=$((both + 1))
    done
  done <<'CASES'
1799067599 1799067600 1799110799 1799110800 1799154000 1799240400 1799326800 1799413200 1799499600 1799586000|.
1807181999 1807182000 1807487999 1807488000|.
1805005740 1805005800 1805007599 1805007600 1825565340 1825565400 1825569000 1825572600 1825574400|.windows.open = [{"days": ["sun"], "from": "01:30", "to": "03:00"}]
1799211599 1799211600 1799297999 1799298000|.windows.open = [{"days": ["wed"], "from": "00:00", "to": "24:00"}]
1799247600 1799258400|.windows.timezone = "Asia/Kolkata" | .windows.blackouts = [{"from": "2027-01-06T20:00", "to": "2027-01-06T23:00", "why": ["x"]}]
CASES
  assert_equal "$both" 29
}
