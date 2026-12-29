# shellcheck shell=bash
# What the cases of train assemble and train depart share: an enabled o/app, its cars on branches of their own, an
# assembly, and settle. Sourced by them, inside scripts/same-output.
# shellcheck disable=SC2154 # the rest is in gate.bash

# shellcheck source=gate.bash
. "$SAME_ROOT/test/same-output/gate.bash"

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
