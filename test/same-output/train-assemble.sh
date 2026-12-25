# shellcheck shell=bash
# hopper train assemble, for scripts/same-output (#343). Each case ends with settle: the random mark of an assembly
# goes into its merge messages, so the commits of the release branches differ between any two runs, and settle
# writes them down by number instead.
# shellcheck disable=SC2034,SC2154 # read by scripts/same-output; the rest is in gate.bash
COMMAND="train assemble"
# shellcheck source=gate.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/gate.bash"

# An enabled o/app whose tests are COMMANDS (JSON), with GitHub's answers for an assembly.
yard() { # [COMMANDS]
  gate
  settings ".tests = ${1:-[[\"true\"]]}"
  answer HopperReleasePrs '{"data": {"repository": {"pullRequests": {"pageInfo": {"hasNextPage": false, "endCursor": null}, "nodes": []}}}}'
  answer HopperPullState '{"number": 900, "state": "OPEN"}'
  # The release PR's text comes on stdin, and is kept with the rest.
  # shellcheck disable=SC2016 # for the mock's shell
  printf '%s\n' 'cat >>"$HOME/pr-bodies"' 'echo https://github.com/o/app/pull/900' >"$MOCK_GH_DIR/pr-create.sh"
}

# PR NUMBER, for issue NUMBER + 1, on a branch of its own that writes TEXT to FILE.
car_on() { # NUMBER FILE [TEXT]
  local branch="car-$1" head
  git -C seed switch -q -c "$branch" main
  mkdir -p "seed/$(dirname "$2")"
  printf '%s\n' "${3:-$1}" >"seed/$2"
  git -C seed add -A
  git -C seed commit -q -m "car $1"
  git -C seed push -q "$HOME/origin/app.git" "$branch"
  head="$(git -C seed rev-parse HEAD)"
  git -C seed switch -q main
  car "$1" ".headRefOid = \"$head\" | .headRefName = \"$branch\" | .files.nodes[0].path = \"$2\" |
    .commits.nodes[0].commit.oid = \"$head\""
  review "hopper-app-$(($1 + 1))" "$head"
}

# A commit on main that writes TEXT to FILE.
on_main() { # FILE TEXT
  mkdir -p "seed/$(dirname "$1")"
  printf '%s\n' "$2" >"seed/$1"
  git -C seed add -A
  git -C seed commit -q -m "main: $1"
  git -C seed push -q "$HOME/origin/app.git" main
}

# What GitHub says now, with main where it is.
now() {
  github
  answer HopperBranchHead "{\"data\": {\"repository\": {\"ref\": {\"target\": {\"oid\": \"$(git -C seed rev-parse main)\"}}}}}"
}

assemble() { # ARGS...
  now
  hopper_run train assemble "$@"
}

# Number the commits of the release branches, write each down, put its number in its place in every file, and take
# away the git folders, whose objects differ. The mark goes too, also from the names of the kept logs.
settle() {
  local top commit n=0 edits=() marks m f
  top="$(dirname "$HOME")"
  marks="$(find "$TRAINS" -name '*.log' -path '*/test-logs/*' 2>/dev/null | sed -nE 's/.*-([0-9a-f]{16})-[0-9]+\.log$/\1/p')"
  if [ -d origin/app.git ]; then
    for commit in $(git -C origin/app.git rev-list --topo-order --reverse --branches='release/*' --not main); do
      n=$((n + 1))
      edits+=(-e "s/$commit/COMMIT-$n/g" -e "s/${commit:0:7}/COMMIT-$n/g")
      git -C origin/app.git log -1 --format='COMMIT: %H %T %P%n%B' "$commit" >>"$HOME/release-commits.txt"
    done
    marks="$marks $(git -C origin/app.git log --branches='release/*' --format=%B | sed -n 's/^Assembly: //p')"
  fi
  for m in $(printf '%s\n' "$marks" | tr -s ' ' '\n' | sort -u); do edits+=(-e "s/$m/MARK/g"); done
  no_git
  rm -rf "$HOME/git/app-train"
  [ ${#edits[@]} -gt 0 ] || return 0
  # A file keeps its time: the epochs in it are compared with when it was written.
  local all
  all="$(find "$top" -type f)" # listed first: the temp files below are in that folder too
  while IFS= read -r f; do
    LC_ALL=C sed "${edits[@]}" "$f" >"$top/.settle"
    if ! cmp -s "$top/.settle" "$f"; then
      touch -r "$f" "$top/.stamp" && cat "$top/.settle" >"$f" && touch -r "$top/.stamp" "$f"
    fi
    m="$(printf '%s' "${f##*/}" | LC_ALL=C sed "${edits[@]}")"
    [ "$m" = "${f##*/}" ] || mv "$f" "${f%/*}/$m"
  done <<<"$all"
  rm -f "$top/.settle" "$top/.stamp"
}

# Take each Train bump: comment out of the mock gh's log into bump-N.txt under HOME, so the rest of the log is still
# compared exactly.
bump_texts() {
  awk -v home="$HOME" '
    /^arg=/ || /^--- call/ { if (out) { close(out); out = "" } }
    /^arg=.*Train bump:/ { n++; out = home "/bump-" n ".txt"; sub(/^arg=[^=]*=/, ""); print > out; print "arg=BUMP-" n; next }
    out { print > out; next }
    { print }' "$MOCK_GH_LOG" >"$MOCK_GH_LOG.new"
  mv "$MOCK_GH_LOG.new" "$MOCK_GH_LOG"
}

today() { day_in America/New_York | tr -d -; }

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
