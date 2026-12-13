# shellcheck shell=bash
# hopper train settings, for scripts/same-output, and the shell commands that check a repo's
# settings with the same rules: train enable and train check.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train settings"

EXAMPLE="$SAME_ROOT/test/fixtures/train/conductor.json"
ALL_WEEK='.windows.open = [{"days": ["mon","tue","wed","thu","fri","sat","sun"], "from": "00:00", "to": "24:00"}]'

github() { # JQ-EDIT: GitHub has the example, changed
  use_mock_gh
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":{"name":"main"}}}}'
  answer api-rest "$(jq "$1" "$EXAMPLE")"
}

case_valid() {
  github .
  hopper_run train settings o/app
  hopper_run train settings O/App --json
  hopper_run train settings
  hopper_run train settings --json
  github 'del(.lanes.fallback) | .lanes.count = 5.0'
  hopper_run train settings o/app
  hopper_run train settings o/app --json
  github '.lanes.fallback = [] | .why = {"a": [], "b": {}, "c": [[1, null], "é\u007f\"<"]}'
  hopper_run train settings o/app
  hopper_run train settings o/app --json
  github '.lanes.fallback = ["a", "b"]'
  hopper_run train settings o/app
}

case_arguments() {
  github .
  hopper_run train settings app
  hopper_run train settings 'o/app#1'
  hopper_run train settings a/b/c
  hopper_run train settings o/app o/web
  hopper_run train settings --nope
  hopper_run train settings '' o/app
  hopper_run train settings --help
  answer_exit repo-view 1 'not a repo'
  hopper_run train settings
  answer_exit repo-view 0
  answer repo-view ''
  hopper_run train settings
}

case_github_fails() {
  github .
  answer_exit api-rest 1 'gh: Not Found (HTTP 404)'
  hopper_run train settings o/app
  answer_exit api-rest 1 'connection reset'
  hopper_run train settings o/app --json
  answer HopperDefaultBranch '{"data":{"repository":{"defaultBranchRef":null}}}'
  hopper_run train settings o/app
  answer_exit HopperDefaultBranch 1 'gh: not logged in'
  hopper_run train settings o/app
}

case_invalid() {
  github '.version = 2 | .lanes.count = 50 | .windows.timezone = "Mars/Olympus"'
  hopper_run train settings o/app
  hopper_run train settings o/app --json
  answer api-rest 'nope'
  hopper_run train settings o/app
  answer api-rest ''
  hopper_run train settings o/app
}

case_numbers_in_another_notation() {
  github .
  answer api-rest "$(jq -c 'del(.trains.every_hours)' "$EXAMPLE" | sed 's/"trains":{/"trains":{"every_hours":3e0,/')"
  hopper_run train settings o/app
  hopper_run train settings o/app --json
  local all
  all="$(jq -n --argjson s "$(jq '.trains = {every_hours: 777} + .trains' "$EXAMPLE" | jq 'del(.x)')" \
    '{repo: "o/app", branch: "main", settings: ($s | .trains = {every_hours: 777, cars_per_train: 5, per_day: 10})}')"
  differs_like stdout '*"every_hours": 3*' "${all/777/3e0}" "a number is printed as it was written; jq's notation depends on its version"
}

# The gate says when it checked, in seconds: give both versions the same time.
fixed_time() {
  mkdir bin
  REAL_DATE="$(command -v date)"
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\n[ "$*" != +%%s ] || { echo 1799247600; exit; }\nexec "%s" "$@"\n' "$REAL_DATE" >bin/date
  chmod +x bin/date
  export PATH="$PWD/bin:$PATH"
}

case_enable() {
  github .
  hopper_run train enable o/app
  github '.version = 2 | .lanes.count = 50'
  hopper_run train enable o/web
  answer api-rest 'nope'
  hopper_run train enable o/web
  github '.deploy = {none: true} | del(.guard)'
  hopper_run train enable o/web
}

case_enable_nul_byte() {
  github .
  printf '%s\n\0' "$(jq -c . "$EXAMPLE")" >"$MOCK_GH_DIR/api-rest.raw"
  hopper_run train enable o/app
  local why="a NUL byte is never in JSON; bash dropped it, with a warning of its own"
  differs_like stdout 'enabled o/app*' '' "$why"
  differs_like stderr '*ignored null byte in input*' \
    "hopper: o/app's .hopper/conductor.json on main isn't valid: the settings are not valid JSON" "$why"
  differs code 0 1 "$why"
  rm -rf "${XDG_STATE_HOME:?}" # the old version enabled the repo, and the files are compared too
}

case_check() {
  fixed_time
  write_config owner=o project=1
  github "$ALL_WEEK"
  answer HopperCars '{"data":{"repository":{"defaultBranchRef":{"name":"main"},"pullRequests":{"nodes":[]}}}}'
  with_project '[]'
  hopper_run train enable o/app
  hopper_run train check o/app --json
  hopper_run train check o/app
  github "$ALL_WEEK"' | .guard.block = ["fly deploy"] | .windows.blackouts = [{"from": "2000-01-01T00:00", "to": "2099-01-01T00:00"}]'
  hopper_run train check o/app --json
  github '.version = 2 | .notify.push = 1'
  hopper_run train check o/app --json
  hopper_run train check o/app
  answer api-rest 'nope'
  hopper_run train check o/app --json
  answer_exit api-rest 1 'HTTP 404'
  hopper_run train check o/app --json
}
