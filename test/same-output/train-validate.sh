# shellcheck shell=bash
# hopper train validate, for scripts/same-output: every rule broken once, every part with another
# type, and odd files.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train validate"

EXAMPLE="$SAME_ROOT/test/fixtures/train/conductor.json"

edited() { # JQ-EDIT: the example, changed
  jq "$1" "$EXAMPLE" >c.json
}
check_all() { # JQ-EDITS on stdin, one per line
  local edit
  while IFS= read -r edit; do
    edited "$edit"
    hopper_run train validate c.json
    hopper_run train validate c.json --json
  done
}
PLAIN='numbers in the settings must be plain whole numbers of at most 9 digits, like 3'
bytes() { printf '%b' "$1" >c.json; } # TEXT

case_arguments() {
  hopper_run train validate "$EXAMPLE"
  hopper_run train validate "$EXAMPLE" --json
  hopper_run train validate --json "$EXAMPLE" --json
  hopper_run train validate
  hopper_run train validate nope.json
  hopper_run train validate .
  hopper_run train validate --nope
  hopper_run train validate -
  hopper_run train validate a b
  hopper_run train validate a --nope b
  hopper_run train validate '' "$EXAMPLE"
  hopper_run train validate --help
  hopper_run train validate a b -h
  hopper_run train
  hopper_run train nope
  ln -s "$EXAMPLE" link.json
  hopper_run train validate link.json
}

case_default_file() {
  git init -q "a repo"
  mkdir -p "a repo/.hopper" "a repo/sub"
  cd "a repo/sub" || return
  hopper_run train validate
  edited '.version = 2'
  mv c.json ../.hopper/conductor.json
  hopper_run train validate
  hopper_run train validate ''
  hopper_run train validate '' --json
}

case_every_rule() {
  check_all <<'EDITS'
.version = 2
.version = "1"
.version = null
.colour = 1 | .b = 2 | ."a\nb" = 3 | ."\n" = 4 | ."q\"é" = 5 | .Z = 6 | ."" = 7
del(.ci, .version, .exclusions, .lanes)
.why = 5
.lanes.count = 0
.lanes.count = 20
.lanes.count = 21
.lanes.count = "5"
.lanes.count = null
.lanes.reviewer = "Codex!"
.lanes.reviewer = ""
.lanes.reviewer = "codex\n"
.lanes.reviewer = "codex\n\n"
.lanes.reviewer = "codex\nagy"
.lanes.reviewer = 5
.lanes.fallback = []
.lanes.fallback = "agy"
.lanes.fallback = ["agy", 5]
.lanes.fallback = null
.lanes = {extra: 1}
.trains.cars_per_train = 0 | .trains.per_day = 51 | .trains.every_hours = 0 | .trains.review = "yes" | .trains.bump_after_failed = 6
.trains.every_hours = 4 | .trains.review = false | .trains.bump_after_failed = 5
.trains.every_hours = -1
.trains.every_hours = "3"
.trains = {review: null, x: 1}
.windows.timezone = ""
.windows.timezone = 5
.windows.timezone = "Mars/Olympus"
.windows.timezone = "America"
.windows.timezone = "../../etc/passwd"
.windows.timezone = "/etc/passwd"
.windows.timezone = "America/New_York\n"
.windows.timezone = "UTC"
.windows.timezone = "Etc/GMT+5"
.windows.timezone = "Mars/Olympus" | .version = 3
.windows = {}
.windows.open = []
.windows.open = {}
.windows.open = [5, [], {}, {days: ["mon"], from: "08:00", to: "09:00", why: {}, x: 1}]
.windows.open[0].days = []
.windows.open[0].days = "mon"
.windows.open[0].days = ["monday"]
.windows.open[0].days = ["mon", null]
.windows.open[0].days = ["Mon"]
.windows.open[0].from = "20:00"
.windows.open[0].from = "8:00"
.windows.open[0].from = "24:00"
.windows.open[0].from = 8
.windows.open[0].to = "24:00"
.windows.open[0].to = "24:00\n"
.windows.open[0].to = "20:00\n"
.windows.open[0].to = "8pm"
.windows.blackouts = []
.windows.blackouts = null
.windows.blackouts = {}
.windows.blackouts = [5, {}, {from: "2027-04-08T07:00"}, {from: "2027-04-08T07:00", to: "2027-04-08T07:00", x: 1}]
.windows.blackouts[0].from = "April 8"
.windows.blackouts[0].from = "2027-13-08T07:00"
.windows.blackouts[0].from = "2027-02-31T07:00"
.windows.blackouts[0].to = "2027-04-01T00:00"
.windows.blackouts[0].to = 5
.windows.blackouts[0].why = false
.tests = []
.tests = ["make check"]
.tests = [[]]
.tests = [["make", ""]]
.tests = [["make", 5]]
.ci.required = []
.ci.required = [""]
.ci.required = "test"
.ci.timeout_minutes = 0
.ci.timeout_minutes = 240
.ci = {x: 1}
.deploy.command = "bin/deploy"
.deploy.command = []
.deploy.command = ["{sha}"]
.deploy.command = ["-f", "--x", "a{sha}b"]
.deploy.command = ["bin/deploy", "-f", "{sha}{sha}"]
.deploy.command = ["bin/deploy", "{ref}"]
.deploy.command = ["bin/deploy", "{sha"]
.deploy.command = ["bin/deploy", "sha}"]
.deploy.command = ["{{sha}}"]
.deploy.command = ["{s{sha}ha}"]
.deploy.rollback = "x" | .deploy.on_merge = "../x.sh" | .deploy.timeout_minutes = 181
.deploy.rollback = ["-f", "{sha}"] | .deploy.on_merge = "a.yaml" | .deploy.timeout_minutes = 180
.deploy.on_merge = "deploy.yml\n"
.deploy.on_merge = null
.deploy.verify = []
.deploy.verify = {}
.deploy.verify.x = 1
.deploy.verify.version_url = "http://x"
.deploy.verify.version_url = "https://"
.deploy.verify.version_url = "https://a b"
.deploy.verify.version_url = "https://a\u00a0b"
.deploy.verify.version_url = "https://a\u0085b"
.deploy.verify.version_url = "https://a\u000bb"
.deploy.verify.version_url = "https://a\u3000b"
.deploy.verify.version_url = "https://a\u200bb"
.deploy.verify.version_url = "https://a\n"
.deploy.verify.health_url = 5
.deploy.verify.pages = []
.deploy.verify.pages = ["ftp://x"]
.deploy.verify.grace_minutes = 181
.deploy = {none: true}
.deploy = {none: false}
.deploy = {none: null, command: ["x"]}
.deploy = {none: true, verify: 5, timeout_minutes: 0, command: [], x: 1}
.deploy = {}
.post_deploy = []
.post_deploy = [["git", ""]]
.post_deploy = null
.env = {}
.env = {x: 1}
.env = {path_prepend: ["~/bin", "/opt/x y", "/"], set: {A: "", _B1: "a=b", KEY_FILE: "é"}}
.env = {path_prepend: "~/bin", set: ["A=1"]}
.env = {path_prepend: ["bin"]}
.env = {path_prepend: ["~"]}
.env = {path_prepend: ["~x/bin"]}
.env = {path_prepend: ["/a:/b"]}
.env = {path_prepend: ["/a\n"]}
.env = {path_prepend: ["/a\u007f"]}
.env = {path_prepend: [5]}
.env = {set: {lower: "hunter2", "A=B": "x", "FOO\n": "x", "é\u007f": "x", "": "x", PATH: "x", HOME: "/x"}}
.env = {set: {API_KEY: "x", TOKEN: "x", TOKENS: "x", DB_PASSWORD: "x", MY_SECRET_X: "x", PASSWD: "x", CREDENTIALS: "x", KEY: "x", KEYS: "x"}}
.env = {set: {HOPPER_X: "1", GH_HOST: "x", GIT_DIR: "x", XDG_X: "x", BASH_ENV: "x", BASHFUL: "x", LD_X: "x", DYLD_X: "x", ENV: "x", ENVS: "x", SHELLOPTS: "x", IFS: "x", UID: "0", EUID: "0", PPID: "0"}}
.env = {set: {HOPPER_TOKEN: 1, z: 2, B: "a\nb", A: null, C: "\u001f"}}
.exclusions = {}
.exclusions = {paths: "x", labels: [1], markers: [""], dependabot_major: "yes", migrations: 5, x: 1}
.exclusions.migrations = {}
.exclusions.migrations = {paths: [5], forbid: "x", x: 1}
.exclusions.dependabot_major = false
.guard = {}
.guard.block = []
.guard.block = [""]
.guard = {block: null, x: 1}
.notify = {}
.notify = {push: "yes", email_fallback: null, x: 1}
.notify = {email_fallback: 1, push: 0}
EDITS
}

case_other_types() {
  local part value
  for part in lanes trains windows tests ci deploy post_deploy env exclusions guard notify; do
    for value in null false 0 '""' '[]' '{}' '"x"'; do echo ".$part = $value"; done
  done | check_all
}

case_not_an_object() {
  local text
  for text in '' ' ' '{nope' '[1]' '5' '"x"' 'true' 'null' 'false' '{"version": 1' '[' '\0357\0273\0277[]' \
    '\0357\0273\0277{"version":2}' "{'version':1}" '{"a":1,}' '{"lanes":1,"lanes":{"count":0}}' '{"a\0303":1}'; do
    bytes "$text"
    hopper_run train validate c.json
    hopper_run train validate c.json --json
  done
}

case_two_values() {
  local why="two values in one file, or anything after one, are a damaged file; jq checked each, or only the first"
  jq . "$EXAMPLE" >c.json
  jq . "$EXAMPLE" >>c.json
  hopper_run train validate c.json
  differs_like stdout '*not a time zone this machine knows*' 'the settings are not valid JSON' "$why"
  bytes '{"version":2} junk'
  hopper_run train validate c.json
}

case_not_a_number() {
  edited .
  sed -i.bak 's/"why": .*docs.*/"why": NaN,/' c.json && rm c.json.bak
  hopper_run train validate c.json
  differs stdout ok 'the settings are not valid JSON' "NaN isn't JSON"
  differs code 0 1 "NaN isn't JSON"
}

case_numbers_that_are_not_json() {
  local n says why="JSON has no such number; jq takes it"
  edited '.trains.every_hours = 777'
  mv c.json all.json
  for n in .5 03 3. +3 Infinity; do
    sed "s/777/$n/" all.json >c.json
    hopper_run train validate c.json
    says="$PLAIN (see line 13)"
    [ "$n" != Infinity ] || says='the settings are not valid JSON'
    differs stdout ok "$says" "$why"
    differs code 0 1 "$why"
  done
}

case_numbers_that_are_not_plain() {
  local n why="jq and bash read such a number in different ways, so it is refused (owner, 2026-12-13)"
  edited '.trains.every_hours = 777'
  mv c.json all.json
  for n in 3.0 3e0 0.25 1234567890; do
    sed "s/777/$n/" all.json >c.json
    hopper_run train validate c.json
    differs stdout ok "$PLAIN (see line 13)" "$why"
    differs code 0 1 "$why"
  done
  sed 's/777/3/; s/"count": 5/"count": 2.5/' all.json >c.json
  hopper_run train validate c.json
  differs stdout 'lanes.count must be a whole number from 1 to 20' \
    "lanes.count must be a whole number from 1 to 20"$'\n'"$PLAIN (see line 5)" "$why"
}

case_control_characters_in_commands() {
  local c why="the shell runs a command's words line by line, so a failing test could pass (owner, 2026-12-13)"
  for c in '\n' '\t' '\u0000' '\u007f'; do
    sed "s/\"check\"/\"a\\${c}b\"/" "$EXAMPLE" >c.json
    hopper_run train validate c.json
    differs stdout ok "tests: a word of a command can't have a newline, a tab or another control character" "$why"
    differs code 0 1 "$why"
  done
}

case_nested_too_deep() {
  local deep why="jq reads only so many levels, and each version another number of them, so there is a limit"
  deep="$(printf '[%.0s' {1..16})$(printf ']%.0s' {1..16})"
  edited '.why = 777'
  mv c.json all.json
  sed "s/777/$deep/" all.json >c.json
  hopper_run train validate c.json
  differs stdout ok 'the settings are nested too deep; use at most 16 levels' "$why"
  differs code 0 1 "$why"
  sed "s/777/${deep:1:30}/" all.json >c.json
  hopper_run train validate c.json
}

case_half_a_surrogate_pair() {
  local half
  for half in '\ud83d' '\uD83D x' '\ud83d\u0041' '\ude00' '\ud83d\ude00' '\\ud83d'; do
    jq --arg half "$half" '.why = "HALF"' "$EXAMPLE" | while IFS= read -r line; do
      printf '%s\n' "${line/HALF/$half}"
    done >c.json
    hopper_run train validate c.json
  done
}

case_control_characters() {
  local c
  for c in '\t' '\n' '\001' '\177'; do
    bytes "{\"why\": \"a${c}b\"}"
    hopper_run train validate c.json
  done
  bytes '{"version": 2}\f'
  hopper_run train validate c.json
}

case_nul_byte() {
  local why="a NUL byte is never in JSON; bash dropped it, with a warning of its own"
  bytes '{"version":\00002}'
  hopper_run train validate c.json
  differs_like stdout '*version must be 1*' 'the settings are not valid JSON' "$why"
  differs_like stderr '*ignored null byte in input*' '' "$why"
}

case_days_in_a_list() {
  edited '.windows.open[0].days = [["mon", "tue"]]'
  hopper_run train validate c.json
  local why="a list of days inside the list: jq took it for a part of the week, but such a window never opened"
  differs stdout ok 'windows.open[0].days must be a non-empty list of mon, tue, wed, thu, fri, sat, sun' "$why"
  differs code 0 1 "$why"
}

case_not_a_zone() {
  if [ ! -f /usr/share/zoneinfo/leapseconds ]; then
    hopper_run train validate "$EXAMPLE"
    return
  fi
  edited '.windows.timezone = "leapseconds"'
  hopper_run train validate c.json
  local why="a file beside the zones that isn't one; the date command took it for UTC"
  differs stdout ok 'windows.timezone is not a time zone this machine knows: leapseconds' "$why"
  differs code 0 1 "$why"
  edited '.windows.timezone = "\n"'
  hopper_run train validate c.json
  differs stdout ok $'windows.timezone is not a time zone this machine knows: \n' "a line end is no zone; the shell lost it, and took the empty name for UTC"
  differs code 0 1 "a line end is no zone"
}

case_leap_seconds() {
  if [ ! -f /usr/share/zoneinfo/right/UTC ]; then
    hopper_run train validate "$EXAMPLE"
    return
  fi
  edited '.windows.timezone = "right/UTC"'
  hopper_run train validate c.json
  local why="Go and the date command tell different times in a zone with leap seconds, so it is refused"
  differs stdout ok 'windows.timezone must be a time zone without leap seconds, such as UTC: right/UTC' "$why"
  differs code 0 1 "$why"
}

case_unreadable() {
  edited .
  chmod 000 c.json
  hopper_run train validate c.json
  differs_like stderr '*Permission denied*' "hopper: can't read c.json" "without cat's own message before ours"
}
