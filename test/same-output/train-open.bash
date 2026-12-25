# shellcheck shell=bash
# What the cases of train abandon, bump and followups share: o/app's trains folder, its board, and one train of it.
# Sourced by them, inside scripts/same-output.

# shellcheck source=trains.bash
. "$SAME_ROOT/test/same-output/trains.bash"
# shellcheck source=changes.bash
. "$SAME_ROOT/test/same-output/changes.bash"

ID=20270106-1

# Train ID of o/app, open at review with cars 301 and 302, as JQ-EDIT changes it. Its release folder isn't there.
open_train() { # [JQ-EDIT]
  train_state o/app "$ID" "$(jq -c --arg id "$ID" --arg wt "$HOME/nowhere" ".id = \$id | .worktree = \$wt | ${1:-.}" <<<'{
    "repo": "o/app", "status": "open", "phase": "review", "default_branch": "main", "created": "2027-01-06T10:00:00Z",
    "release": {"pr": 900, "url": "https://github.com/o/app/pull/900", "branch": "release/x"},
    "settings": {"notify": {"push": false}},
    "cars": [{"number": 301, "pr": "o/app#301", "item": "o/app#3"}, {"number": 302, "pr": "o/app#302", "item": "o/app#4"}],
    "bumped": []}')"
}
