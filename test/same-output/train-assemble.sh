# shellcheck shell=bash
# hopper train assemble, for scripts/same-output (#343). Each case ends with settle: the random mark of an assembly
# goes into its merge messages, so the commits of the release branches differ between any two runs, and settle
# writes them down by number instead.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="train assemble"
# shellcheck source=assemble.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/assemble.bash"

case_arguments() {
  yard
  now
  hopper_run train assemble --x o/app
  hopper_run train assemble o/app o/web
  hopper_run train assemble app
  hopper_run train assemble --skip
  hopper_run train assemble --skip x o/app
  hopper_run train assemble o/other
  # No ready car, and one that --skip leaves out.
  hopper_run train assemble o/app
  car_on 300 app/a.rb
  assemble --skip 1,300 o/app
  settle
}

case_refused() {
  yard
  car_on 300 app/a.rb
  settings '.trains.cars_per_train = "x"'
  assemble o/app
  settle
}

case_two_cars() {
  yard
  car_on 300 app/a.rb
  car_on 310 app/b.rb
  assemble o/app
  # The train is open and up to date: it stays.
  assemble o/app
  settle
}

case_conflicts() {
  yard
  car_on 300 app/a.rb car
  car_on 310 app/b.rb one
  car_on 320 app/b.rb two
  on_main app/a.rb main
  assemble o/app
  settle
}

case_every_car_bumped() {
  yard
  car_on 300 app/a.rb car
  on_main app/a.rb main
  assemble o/app
  settle
}

case_parked() {
  yard
  car_on 300 app/auth/x.rb
  car_on 310 app/b.rb
  assemble o/app
  settle
}

case_flaky() {
  # shellcheck disable=SC2016 # for the tests' shell
  yard '[["sh", "-c", "[ -n \"$HOPPER_RETRY_TESTS\" ] || { printf \"t/a\\tslow\\n\" >\"$HOPPER_FAILED_TESTS\"; exit 1; }"]]'
  car_on 300 app/a.rb
  assemble o/app
  settle
}

case_broken_base() {
  yard '[["false"]]'
  car_on 300 app/a.rb
  local base logs="state/hopper/trains/o/app/test-logs" text
  base="$(git -C seed rev-parse --short=7 main)"
  assemble o/app
  settle
  text="hopper: the tests' last lines on main without any car:
  \$ false
hopper: no train for o/app: the tests fail on main at $base without any car, so no car was bumped for it; fix main, or run hopper train assemble o/app again if that was a fluke."
  differs stderr "$text" "hopper: the whole log of the tests that failed is kept in $HOME/$logs/$(today)-1-MARK-1.log.
hopper: the whole log of the tests that failed is kept in $HOME/$logs/$(today)-1-MARK-2.log.
$text" "the whole log of a failed run of the tests is kept, and stderr says where (#343)"
  differs_file "$logs/$(today)-1-MARK-1.log" - '$ false*' "the log of the run with the car (#343)"
  differs_file "$logs/$(today)-1-MARK-2.log" - '$ false*' "the log of the run without any car (#343)"
}

# The tests fail with car 310 and say which: it is bumped.
case_failing_tests() {
  # shellcheck disable=SC2016 # for the tests' shell
  yard '[["sh", "-c", "[ ! -e app/b.rb ] || { echo it broke; [ -z \"$HOPPER_FAILED_TESTS\" ] || printf \"t/one\\tbreaks\\n\" >\"$HOPPER_FAILED_TESTS\"; exit 1; }"]]'
  car_on 300 app/a.rb
  car_on 310 app/b.rb
  local log
  log="state/hopper/trains/o/app/test-logs/$(today)-1-MARK-1.log"
  assemble o/app
  settle
  bump_texts
  differs stderr '' "hopper: the whole log of the tests that failed is kept in $HOME/$log." \
    "stderr says where the whole log of the failed tests is (#343)"
  differs_file bump-1.txt "*again. The tests' last lines:*" "*again.
The tests that failed:
- t/one: breaks
The tests' last lines:*
The whole log is kept on the conductor's machine as test-logs/${log##*/} in the repo's trains folder." \
    "the bump's comment names the tests that failed and the kept log (#343)"
  differs_file "$log" - '$ sh -c*it broke*it broke*' "the whole log of the failed tests is kept (#343)"
}

case_by_rule() {
  yard
  settings '.tests = [["true"]] | .trains.merge_rules = {"db/schema.rb": "rails-schema"}'
  on_main db/schema.rb 'ActiveRecord::Schema[7.1].define(version: 2026_01_01_000000) do
end'
  car_on 300 db/schema.rb 'ActiveRecord::Schema[7.1].define(version: 2026_01_02_000000) do
end'
  car_on 310 db/schema.rb 'ActiveRecord::Schema[7.1].define(version: 2026_01_03_000000) do
end'
  assemble o/app
  settle
}

case_number_taken() {
  yard
  car_on 300 app/a.rb
  git -C seed push -q "$HOME/origin/app.git" "main:refs/heads/release/$(day_in America/New_York)-1"
  assemble o/app
  settle
}
