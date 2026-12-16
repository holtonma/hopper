#!/usr/bin/env bats
# hopper report slow: what slowed things down, from the events log. The calculation's own tests are
# in cli/internal/slow.

load '../helpers'

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  LOG="$XDG_STATE_HOME/hopper/events.jsonl"
  mkdir -p "${LOG%/*}"
  cat >"$LOG" <<'EOF'
{"time":"2026-12-01T00:00:00Z","kind":"parked","repo":"o/app","ref":"o/app#3","text":"Lane park: which?","train":null}
{"time":"2026-12-01T05:00:00Z","kind":"claimed","repo":"o/app","ref":"o/app#3","text":"o/app#3 claimed","train":null}
{"time":"2026-12-07T10:00:00Z","kind":"in-review","repo":"o/app","ref":"o/app#1","text":"o/app#1 is In review: https://github.com/o/app/pull/2","train":null}
{"time":"2026-12-07T12:00:00Z","kind":"assembled","repo":"o/app","ref":"o/app#9","text":"train 20261207-1: o/app#2","train":"20261207-1"}
{"time":"2026-12-07T13:00:00Z","kind":"bumped","repo":"o/app","ref":"o/app#1","text":"o/app#2 bumped from train 20261207-1: a finding","train":"20261207-1"}
{"time":"2026-12-07T13:00:01Z","kind":"abandoned","repo":"o/app","ref":"o/app#9","text":"train 20261207-1 abandoned: abandoned by the conductor","train":"20261207-1"}
{"time":"2026-12-08T13:00:00Z","kind":"in-review","repo":"o/app","ref":"o/app#1","text":"o/app#1 is In review: https://github.com/o/app/pull/2","train":null}
EOF
}

@test "report slow: a past week, with the items behind each cause and the week before" {
  local before
  before="$(cat "$LOG")"
  run --separate-stderr "$HOPPER" report slow O/App --from 2026-12-07 --to 2026-12-13 --json
  assert_success
  assert_equal "$(jq -c '[.version, .repo, .from, .to, .biggest]' <<<"$output")" \
    '[1,"o/app","2026-12-07T00:00:00Z","2026-12-14T00:00:00Z",["rework","train","review"]]'
  assert_equal "$(jq -c '.causes[] | select(.cause == "rework") | [.item_hours, .reasons, .items]' <<<"$output")" \
    '[24,[{"reason":"review","item_hours":24,"times":1,"from_text":1}],[{"item":"o/app#1","item_hours":24,"times":1,"reasons":["review"],"open":false}]]'
  assert_equal "$(jq -c '[.trains.abandoned_reasons[].reason, .previous.from, (.previous.causes[] | select(.item_hours > 0) | .cause, .item_hours)]' <<<"$output")" \
    '["review","2026-11-30T00:00:00Z","owner",5]'
  assert_equal "$(cat "$LOG")" "$before"
}

@test "report slow: as text, and with nothing to report" {
  run "$HOPPER" report slow --from 2026-12-07 --to 2026-12-13
  assert_success
  assert_line --partial '1. rework after a bump or revert: 24.0'
  assert_line --partial 'most: o/app#1 24.0'
  run "$HOPPER" report slow --from 2026-11-01 --to 2026-11-02
  assert_failure 3
  assert_output --partial 'no events'
}

@test "report: usage errors and help" {
  run "$HOPPER" report
  assert_failure 2
  assert_output --partial 'usage: hopper report slow'
  run "$HOPPER" report fast
  assert_failure 2
  run "$HOPPER" report slow --days x
  assert_failure 2
  assert_output --partial '--days takes a number'
  run "$HOPPER" report slow --help
  assert_success
  assert_output --partial 'hopper report slow [OWNER/REPO]'
}

@test "report slow: periods in short, and the issues made from a report" {
  use_mock_gh
  answer HopperReportIssues '{"data": {"search": {"nodes": [{"number": 5, "url": "https://github.com/o/app/issues/5",
    "body": "Why\r\nMade from hopper report slow, cause rework, week of 2026-11-30.\r\n", "authorAssociation": "OWNER",
    "repository": {"nameWithOwner": "o/app"}}]}}}'
  run --separate-stderr "$HOPPER" report slow o/app --from 2026-12-07 --to 2026-12-13 --periods 3 --json
  assert_success
  assert_equal "$(jq -c '[.issues, .repos, (.periods[] | [.from[:10], .covered, .events, .item_hours.owner])]' <<<"$output")" \
    '[null,["o/app"],["2026-11-23",false,0,0],["2026-11-30",false,2,5],["2026-12-07",true,5,0]]'
  assert_equal "$(jq -c '.causes[] | select(.cause == "rework") | [.repos, .trains]' <<<"$output")" \
    '[[{"repo":"o/app","item_hours":24}],[{"repo":"o/app","train":"20261207-1","pr":"o/app#9","item_hours":24}]]'
  assert_equal "$(cat "$MOCK_GH_LOG")" ''
  run --separate-stderr "$HOPPER" report slow o/app --from 2026-12-07 --to 2026-12-13 --issues --json
  assert_success
  assert_equal "$(jq -c .issues <<<"$output")" \
    '{"error":null,"open":[{"cause":"rework","number":5,"url":"https://github.com/o/app/issues/5"}]}'
}
