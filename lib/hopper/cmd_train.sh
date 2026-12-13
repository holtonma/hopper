# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Release trains, the safety floor: settings (validate, window), the
# registry of enabled repos and the kill switch (enable, disable, stop, start), and the gate
# (check). The guard is in guard.sh. Nothing here merges or deploys. See docs/conductor.md.

SETTINGS_PATH=.hopper/conductor.json

# jq: the block text of a command (a list of words): the words before the first one with a
# placeholder, without trailing flags (so -f sha={sha} leaves no dangling -f), joined.
JQ_CUT='
  def cut_words:
    . as $w
    | ([range(0; length) | select($w[.] | contains("{"))] | first) as $i
    | (if $i == null then $w else $w[:$i] end)
    | until(length == 0 or (.[length - 1] | startswith("-") | not); .[:length - 1])
    | join(" ");
'

# The texts the guard reserves for train depart, one per line: the deploy and rollback
# commands (cut at {sha}), then every guard.block.
block_strings() { # SETTINGS-JSON
  jq -r "$JQ_CUT"'
    [((.deploy.command // empty) | cut_words), ((.deploy.rollback // empty) | cut_words), (.guard.block // [])[]]
    | map(select(. != "")) | .[]' <<<"$1"
}

# 0 when the repo has nowhere to deploy ("deploy": {"none": true}): its trains end once the merge's
# checks on the default branch are green.
merge_only() { # SETTINGS-JSON
  jq -e '.deploy.none == true' >/dev/null 2>&1 <<<"$1"
}

trains_dir() { printf '%s/hopper/trains' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# The registry folder of owner/repo; names are lower-cased, as GitHub ignores case.
repo_dir() { printf '%s/%s' "$(trains_dir)" "$(lower "$1")"; } # owner/repo

cmd_train() {
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  case "$sub" in
    guard) cmd_train_guard "$@" ;;
    validate) cmd_train_validate "$@" ;;
    window) cmd_train_window "$@" ;;
    enable | disable | stop | start)
      need_basics
      cmd_train_switch "$sub" "$@"
      ;;
    check)
      need_basics
      cmd_train_check "$@"
      ;;
    next | assemble | depart | abandon | bump | worktree)
      need_basics
      "cmd_train_$sub" "$@"
      ;;
    status | report | budget | statusline)
      command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
      "cmd_train_$sub" "$@"
      ;;
    settings)
      need_basics
      cmd_train_settings "$@"
      ;;
    '' | --help | -h) cmd_help train ;;
    *) usage_error "unknown train command: $sub (see hopper train --help)" ;;
  esac
}

# ---- settings --------------------------------------------------------------------------

# Every problem with the settings JSON on stdin, one per line; nothing when it is valid.
settings_errors_json() {
  jq -r "$JQ_CUT"'
    def isint: type == "number" and . == floor;
    def nonempty: type == "string" and length > 0;
    def strs: type == "array" and all(.[]; type == "string" and length > 0);
    def argv: type == "array" and length > 0 and all(.[]; type == "string" and length > 0);
    def slug: type == "string" and test("^[a-z0-9-]+$");
    def hhmm: type == "string" and test("^([01][0-9]|2[0-3]):[0-5][0-9]$");
    def stamp: type == "string"
      and test("^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3]):[0-5][0-9]$");
    def https: type == "string" and test("^https://[^\\s]+$");
    def obj($where; $allowed; $required):
      if type != "object" then ["\($where) must be an object"]
      else ((keys - $allowed) | map("\($where): unknown key \"\(.)\""))
        + ($required - keys | map("\($where): missing \"\(.)\""))
      end;
    def int_in($where; $lo; $hi):
      if isint and . >= $lo and . <= $hi then [] else ["\($where) must be a whole number from \($lo) to \($hi)"] end;
    def check($cond; $msg): if $cond then [] else [$msg] end;
    def days: ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
    def plain: type == "string" and all(explode[]; . >= 32 and . != 127);
    def repo_path: plain and all(split("/")[]; . != "" and . != "." and . != "..") and . != "";
    # What is wrong with a name in env.set, or nothing. Never shows the value.
    def env_name_problem:
      if (plain and test("^[A-Z_][A-Z0-9_]*$")) | not then "\(tojson) must be a name like ANDROID_HOME (A-Z, 0-9, _)"
      elif . == "PATH" then "PATH can'"'"'t be set; use env.path_prepend"
      elif test("(^|_)(KEY|TOKEN)$|SECRET|PASSWORD|PASSWD|CREDENTIAL")
        then "\(.) looks like a secret, and this file is committed; keep it out"
      elif test("^(HOPPER_|GH_|GIT_|XDG_|BASH|LD_|DYLD_)|^(HOME|ENV|SHELLOPTS|IFS|UID|EUID|PPID)$")
        then "\(.) is reserved"
      else empty end;
    # Placeholders in a command: only {sha}, with words before it.
    def placeholders($where):
      (if any(.[]; test("[{}]") and (gsub("\\{sha\\}"; "") | test("[{}]")))
       then ["\($where): the only placeholder is {sha}"] else [] end)
      + (if any(.[]; contains("{")) and (cut_words == "")
         then ["\($where) needs words before its {sha}"] else [] end);

    if type != "object" then ["the settings must be a JSON object"]
    else
      obj("settings"; ["version", "lanes", "trains", "windows", "tests", "ci", "deploy",
        "post_deploy", "env", "exclusions", "guard", "notify", "why"];
        ["version", "lanes", "trains", "windows", "tests", "ci", "deploy", "exclusions"])
      + (if has("version") then check(.version == 1; "version must be 1") else [] end)
      + (if has("lanes") then (.lanes as $l
          | ($l | obj("lanes"; ["count", "reviewer", "fallback"]; ["count", "reviewer"]))
          + if ($l | type) == "object" then
              (if $l | has("count") then $l.count | int_in("lanes.count"; 1; 20) else [] end)
              + (if $l | has("reviewer") then check($l.reviewer | slug; "lanes.reviewer must be a reviewer name (a-z, 0-9, -)") else [] end)
              + (if $l | has("fallback") then check(($l.fallback | type) == "array" and all($l.fallback[]; slug);
                  "lanes.fallback must be a list of reviewer names") else [] end)
            else [] end) else [] end)
      + (if has("trains") then (.trains as $t
          | ($t | obj("trains"; ["cars_per_train", "every_hours", "per_day", "review", "bump_after_failed", "merge_rules"];
              ["cars_per_train", "every_hours", "per_day"]))
          + if ($t | type) == "object" then
              (if $t | has("cars_per_train") then $t.cars_per_train | int_in("trains.cars_per_train"; 1; 20) else [] end)
              + (if $t | has("review") then check(($t.review | type) == "boolean"; "trains.review must be true or false") else [] end)
              + (if $t | has("bump_after_failed") then $t.bump_after_failed | int_in("trains.bump_after_failed"; 1; 5) else [] end)
              + (if $t | has("per_day") then $t.per_day | int_in("trains.per_day"; 1; 50) else [] end)
              + (if $t | has("every_hours") then check(($t.every_hours | type) == "number" and $t.every_hours > 0;
                  "trains.every_hours must be a number above 0") else [] end)
              + (if $t | has("merge_rules") then
                  if ($t.merge_rules | type) != "object" then ["trains.merge_rules must be an object of paths and rules, like {\"CHANGELOG.md\": \"union\"}"]
                  else [$t.merge_rules | to_entries[]
                      | (select(.key | repo_path | not) | "trains.merge_rules: \(.key | tojson) must be the path of one file in the repo, like docs/CHANGELOG.md"),
                        (select(.value != "union" and .value != "rails-schema") | "trains.merge_rules: the rule of \(.key | tojson) must be union or rails-schema")]
                    + check($t.merge_rules == {} or $t.review != false;
                        "trains.merge_rules needs trains.review: only the train'"'"'s review reads what the rules merged")
                  end else [] end)
            else [] end) else [] end)
      + (if has("windows") then (.windows as $w
          | ($w | obj("windows"; ["timezone", "open", "blackouts"]; ["timezone", "open"]))
          + if ($w | type) == "object" then
              (if $w | has("timezone") then check($w.timezone | nonempty; "windows.timezone must be a time zone name") else [] end)
              + (if $w | has("open") then
                  if ($w.open | type) != "array" or ($w.open | length) == 0 then ["windows.open must be a non-empty list"]
                  else [$w.open | to_entries[] | .key as $i | .value as $o | "windows.open[\($i)]" as $at
                    | ($o | obj($at; ["days", "from", "to", "why"]; ["days", "from", "to"]))
                      + if ($o | type) == "object" then
                          (if $o | has("days") then check(($o.days | type) == "array" and ($o.days | length) > 0
                              and all($o.days[]; . as $d | days | index($d) != null);
                              "\($at).days must be a non-empty list of mon, tue, wed, thu, fri, sat, sun") else [] end)
                          + (if ($o | has("from")) and ($o | has("to")) then
                              if ($o.from | hhmm) and (($o.to | hhmm) or $o.to == "24:00") then check($o.from < $o.to;
                                "\($at): from must be before to (split an overnight window in two)")
                              else ["\($at): from and to must be HH:MM"] end
                            else [] end)
                        else [] end
                    | .[]] end
                else [] end)
              + (if $w | has("blackouts") then
                  if ($w.blackouts | type) != "array" then ["windows.blackouts must be a list"]
                  else [$w.blackouts | to_entries[] | .key as $i | .value as $b | "windows.blackouts[\($i)]" as $at
                    | ($b | obj($at; ["from", "to", "why"]; ["from", "to"]))
                      + if ($b | type) == "object" and ($b | has("from")) and ($b | has("to")) then
                          if ($b.from | stamp) and ($b.to | stamp) then check($b.from < $b.to; "\($at): from must be before to")
                          else ["\($at): from and to must be YYYY-MM-DDTHH:MM"] end
                        else [] end
                    | .[]] end
                else [] end)
            else [] end) else [] end)
      + (if has("tests") then check((.tests | type) == "array" and (.tests | length) > 0 and all(.tests[]; argv);
          "tests must be a non-empty list of commands, each a list of words like [\"make\", \"check\"]") else [] end)
      + (if has("ci") then (.ci as $c | ($c | obj("ci"; ["required", "timeout_minutes"]; ["required"]))
          + if ($c | type) == "object" then
              (if $c | has("required") then
                check(($c.required | strs) and ($c.required | length) > 0; "ci.required must be a non-empty list of check names")
              else [] end)
              + (if $c | has("timeout_minutes") then $c.timeout_minutes | int_in("ci.timeout_minutes"; 1; 240) else [] end)
            else [] end) else [] end)
      + (if has("deploy") then (.deploy as $d
          | ["command", "verify", "on_merge", "rollback", "timeout_minutes"] as $real
          | (($d | type) == "object" and $d.none == true) as $none
          | ($d | obj("deploy"; $real + ["none"]; if $none then [] else ["command", "verify"] end))
          + (if $none then [$real[] as $k | select($d | has($k))
               | "deploy.none can'"'"'t be combined with deploy.\($k); remove deploy.\($k) (or deploy.none, when the repo has somewhere to deploy)"]
             elif ($d | type) == "object" and ($d | has("none"))
             then ["deploy.none must be true; leave it out for a repo that deploys"] else [] end)
          + if ($d | type) == "object" then
              (if $d | has("command") then
                if $d.command | argv then $d.command | placeholders("deploy.command")
                else ["deploy.command must be a list of words like [\"bin/deploy\"]"] end
              else [] end)
              + (if $d | has("rollback") then
                  if $d.rollback | argv then $d.rollback | placeholders("deploy.rollback")
                  else ["deploy.rollback must be a list of words, with {sha} for the commit to go back to"] end
                else [] end)
              + (if $d | has("on_merge") then check(($d.on_merge | type) == "string" and ($d.on_merge | test("^[A-Za-z0-9._-]+\\.ya?ml$"));
                  "deploy.on_merge must be a workflow file name like deploy.yml") else [] end)
              + (if $d | has("timeout_minutes") then $d.timeout_minutes | int_in("deploy.timeout_minutes"; 1; 180) else [] end)
              + (if $d | has("verify") then ($d.verify as $v
                  | ($v | obj("deploy.verify"; ["version_url", "health_url", "pages", "grace_minutes"]; ["version_url", "health_url"]))
                  + if ($v | type) == "object" then
                      (if $v | has("version_url") then check($v.version_url | https; "deploy.verify.version_url must be an https:// URL") else [] end)
                      + (if $v | has("health_url") then check($v.health_url | https; "deploy.verify.health_url must be an https:// URL") else [] end)
                      + (if $v | has("pages") then check(($v.pages | type) == "array" and all($v.pages[]; https);
                          "deploy.verify.pages must be a list of https:// URLs") else [] end)
                      + (if $v | has("grace_minutes") then $v.grace_minutes | int_in("deploy.verify.grace_minutes"; 1; 180) else [] end)
                    else [] end) else [] end)
            else [] end) else [] end)
      + (if has("post_deploy") then check((.post_deploy | type) == "array" and all(.post_deploy[]; argv);
          "post_deploy must be a list of commands, each a list of words") else [] end)
      + (if has("env") then (.env as $e
          | ($e | obj("env"; ["path_prepend", "set"]; []))
          + if ($e | type) == "object" then
              (if $e | has("path_prepend") then check(($e.path_prepend | type) == "array"
                  and all($e.path_prepend[]; plain and test("^(/|~/)") and (contains(":") | not));
                  "env.path_prepend must be a list of folders, each starting with / or ~/, without a :") else [] end)
              + (if $e | has("set") then
                  if ($e.set | type) != "object" then ["env.set must be an object of names and values"]
                  else [$e.set | to_entries[] | (.key | env_name_problem | "env.set: \(.)"),
                    (select(.value | plain | not) | "env.set: the value of \(.key | tojson) must be one line of text")] end
                else [] end)
            else [] end) else [] end)
      + (if has("exclusions") then (.exclusions as $x
          | ($x | obj("exclusions"; ["paths", "labels", "markers", "migrations", "dependabot_major"]; []))
          + if ($x | type) == "object" then
              (if $x | has("paths") then check($x.paths | strs; "exclusions.paths must be a list of path patterns") else [] end)
              + (if $x | has("labels") then check($x.labels | strs; "exclusions.labels must be a list of label names") else [] end)
              + (if $x | has("markers") then check($x.markers | strs; "exclusions.markers must be a list of words") else [] end)
              + (if $x | has("dependabot_major") then check(($x.dependabot_major | type) == "boolean";
                  "exclusions.dependabot_major must be true or false") else [] end)
              + (if $x | has("migrations") then ($x.migrations as $m
                  | ($m | obj("exclusions.migrations"; ["paths", "forbid"]; ["paths"]))
                  + if ($m | type) == "object" then
                      (if $m | has("paths") then check($m.paths | strs; "exclusions.migrations.paths must be a list of path patterns") else [] end)
                      + (if $m | has("forbid") then check($m.forbid | strs; "exclusions.migrations.forbid must be a list of words") else [] end)
                    else [] end) else [] end)
            else [] end) else [] end)
      + (if has("guard") then (.guard as $g | ($g | obj("guard"; ["block"]; []))
          + if ($g | type) == "object" and ($g | has("block")) then
              check($g.block | strs; "guard.block must be a list of command texts")
            else [] end) else [] end)
      + (if has("notify") then (.notify as $n | ($n | obj("notify"; ["push", "email_fallback"]; []))
          + if ($n | type) == "object" then
              [($n | to_entries[] | select(.key == "push" or .key == "email_fallback")
                | select((.value | type) != "boolean") | "notify.\(.key) must be true or false")]
            else [] end) else [] end)
    end
    | .[]'
}

# 0 when TZ names a zone this machine knows. The regex keeps it a plain zone name, so a
# path like ../../etc/passwd never reaches the file test.
valid_timezone() { # TZ
  [[ "$1" =~ ^[A-Za-z_]+(/[A-Za-z0-9_+-]+)*$ ]] && [ -f "/usr/share/zoneinfo/$1" ]
}

# Every problem with the settings JSON in $1, one per line; nothing when valid.
settings_errors() { # JSON
  local errs tz
  if ! jq -e . >/dev/null 2>&1 <<<"$1"; then
    printf 'the settings are not valid JSON\n'
    return 0
  fi
  errs="$(settings_errors_json <<<"$1")" || errs="the settings couldn't be checked"
  [ -z "$errs" ] || printf '%s\n' "$errs"
  tz="$(jq -r '.windows.timezone? // empty | strings' <<<"$1" 2>/dev/null)" || tz=""
  if [ -n "$tz" ] && ! valid_timezone "$tz"; then
    printf 'windows.timezone is not a time zone this machine knows: %s\n' "$tz"
  fi
}

cmd_train_validate() {
  local file="" json=false text errs
  while [ $# -gt 0 ]; do
    case "$1" in
      --json)
        json=true
        shift
        ;;
      -*) usage_error "unknown option for train validate: $1" ;;
      *)
        [ -z "$file" ] || usage_error "train validate takes one file."
        file="$1"
        shift
        ;;
    esac
  done
  if [ -z "$file" ]; then
    local top
    top="$(git rev-parse --show-toplevel 2>/dev/null)" || usage_error "not in a git checkout; give the settings file: hopper train validate FILE"
    file="$top/$SETTINGS_PATH"
  fi
  [ -f "$file" ] || die "no settings file at $file. Write one; see docs/conductor.md."
  text="$(cat "$file")" || die "can't read $file"
  errs="$(settings_errors "$text")"
  if [ "$json" = true ]; then
    jq -n --arg e "$errs" '{ok: ($e == ""), errors: ($e | split("\n") | map(select(. != "")))}'
  elif [ -z "$errs" ]; then
    say "ok"
  else
    printf '%s\n' "$errs"
  fi
  [ -z "$errs" ] || exit 1
}

# ---- settings, as committed -------------------------------------------------------------
# The validated settings from the default branch on GitHub, for rex-pair's lanes.
cmd_train_settings() {
  local repo="" json=false branch errs
  while [ $# -gt 0 ]; do
    case "$1" in
      --json) json=true ;;
      -*) usage_error "unknown option for train settings: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train settings takes one owner/repo."
        repo="$1"
        ;;
    esac
    shift
  done
  if [ -z "$repo" ]; then
    resolve_current_repo || usage_error "not in a GitHub repo; give it: hopper train settings OWNER/REPO"
    repo="$CURRENT_REPO"
  fi
  valid_repo "$repo" || usage_error "train settings takes owner/repo: $repo"
  branch="$(gh_default_branch "$repo")" && [ -n "$branch" ] ||
    die "can't read $repo's default branch. Check the repo name and gh auth status."
  fetch_settings "$repo" "$branch"
  case "$SETTINGS_FETCH" in
    missing) die "$repo has no $SETTINGS_PATH on $branch. Write one; see docs/conductor.md." ;;
    failed) die "can't read $SETTINGS_PATH from $repo. Check gh auth status and try again." ;;
  esac
  errs="$(settings_errors "$SETTINGS_TEXT")"
  if [ -n "$errs" ]; then
    printf '%s\n' "$errs" >&2
    die "the settings on $repo's $branch aren't valid; fix them and commit."
  fi
  if [ "$json" = true ]; then
    jq --arg repo "$repo" --arg branch "$branch" '{repo: $repo, branch: $branch, settings: .}' <<<"$SETTINGS_TEXT"
  else
    jq -r --arg repo "$repo" --arg branch "$branch" '
      "\($repo) (\($branch)): valid; lanes \(.lanes.count), reviewer \(.lanes.reviewer)"
      + (if (.lanes.fallback // []) | length > 0 then ", fallback \(.lanes.fallback | join(", "))" else "" end)
    ' <<<"$SETTINGS_TEXT"
  fi
}

# ---- deploy window ---------------------------------------------------------------------

# date for an epoch: GNU takes -d @S, BSD takes -r S.
date_at() { # EPOCH TZ FORMAT
  LC_ALL=C TZ="$2" date -d "@$1" "+$3" 2>/dev/null || LC_ALL=C TZ="$2" date -r "$1" "+$3"
}

# "open" or "closed: <reason>" for SETTINGS-JSON at EPOCH (valid settings only).
window_state() { # SETTINGS-JSON EPOCH
  local tz parts
  tz="$(jq -r '.windows.timezone' <<<"$1")" || return 1
  parts="$(date_at "$2" "$tz" '%a %H:%M %Y-%m-%dT%H:%M')" || return 1
  jq -r --arg dow "$(lower "${parts%% *}")" --arg hm "$(cut -d' ' -f2 <<<"$parts")" \
    --arg stamp "${parts##* }" --arg tz "$tz" '
    .windows as $w
    | ([$w.blackouts // [] | .[] | select(.from <= $stamp and $stamp < .to)] | .[0]) as $b
    | if $b != null then
        "closed: blackout\(if $b.why then " (\($b.why))" else "" end) until \($b.to) \($tz)"
      elif any($w.open[]; (.days | index($dow)) != null and .from <= $hm and $hm < .to) then "open"
      else "closed: outside the deploy windows (\($dow) \($hm) \($tz))"
      end' <<<"$1"
}

# window_state's text as {open, reason}.
window_json() { # STATE
  jq -nc --arg w "$1" '{open: ($w == "open"), reason: (if $w == "open" then null else ($w | sub("^closed: "; "")) end)}'
}

cmd_train_window() {
  local file="" at="" text errs
  while [ $# -gt 0 ]; do
    case "$1" in
      --at)
        [ $# -ge 2 ] || usage_error "--at needs a time in epoch seconds."
        at="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for train window: $1" ;;
      *)
        [ -z "$file" ] || usage_error "train window takes one file."
        file="$1"
        shift
        ;;
    esac
  done
  [ -n "$file" ] && [ -n "$at" ] || usage_error "usage: hopper train window FILE --at EPOCH"
  [[ "$at" =~ ^[0-9]+$ ]] || usage_error "--at takes epoch seconds: $at"
  text="$(cat "$file" 2>/dev/null)" || die "can't read $file"
  errs="$(settings_errors "$text")"
  [ -z "$errs" ] || die "the settings in $file aren't valid; run hopper train validate $file"
  window_state "$text" "$at" || die "couldn't work out the deploy window."
}

# ---- registry and kill switch ----------------------------------------------------------

# The committed settings of REPO at BRANCH into SETTINGS_TEXT; SETTINGS_FETCH is ok,
# missing or failed.
SETTINGS_TEXT=""
SETTINGS_FETCH=""
fetch_settings() { # owner/repo BRANCH
  local out
  SETTINGS_TEXT=""
  if out="$(gh_settings_file "$1" "$2" 2>&1)"; then
    SETTINGS_TEXT="$out"
    SETTINGS_FETCH=ok
  elif printf '%s' "$out" | grep -q 'HTTP 404'; then
    SETTINGS_FETCH=missing
  else
    SETTINGS_FETCH=failed
  fi
}

# Write REPO's block strings: deploy.command joined by spaces, then every guard.block.
write_block() { # owner/repo SETTINGS-JSON
  local d
  d="$(repo_dir "$1")"
  mkdir -p "$d" || die "can't create $d"
  block_strings "$2" | publish "$d/block" || die "can't write $d/block"
}

cmd_train_switch() { # enable|disable|stop|start ARGS...
  local what="$1" repo="" all=false reason="" d f
  shift
  while [ $# -gt 0 ]; do
    case "$1" in
      --all)
        all=true
        shift
        ;;
      --reason)
        [ $# -ge 2 ] || usage_error "--reason needs text."
        reason="$2"
        shift 2
        ;;
      -*) usage_error "unknown option for train $what: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train $what takes one owner/repo."
        valid_repo "$1" || usage_error "train $what takes owner/repo: $1"
        repo="$1"
        shift
        ;;
    esac
  done
  case "$what" in
    enable | disable)
      [ "$all" = false ] && [ -z "$reason" ] && [ -n "$repo" ] || usage_error "usage: hopper train $what OWNER/REPO"
      ;;
    stop) [ -n "$repo" ] || [ "$all" = true ] || usage_error "usage: hopper train stop (OWNER/REPO | --all) [--reason TEXT]" ;;
    start)
      if [ -n "$reason" ] || { [ -z "$repo" ] && [ "$all" = false ]; }; then
        usage_error "usage: hopper train start (OWNER/REPO | --all)"
      fi
      ;;
  esac
  { [ -n "$repo" ] && [ "$all" = true ]; } && usage_error "use either OWNER/REPO or --all."
  if [ "$all" = true ]; then f="$(trains_dir)/stop-all"; else f="$(repo_dir "$repo")/stop"; fi
  case "$what" in
    enable)
      local def errs
      def="$(gh_default_branch "$repo")" && [ -n "$def" ] ||
        die "can't read $repo's default branch. Check the repo and gh auth status."
      fetch_settings "$repo" "$def"
      case "$SETTINGS_FETCH" in
        missing) die "$repo has no $SETTINGS_PATH on $def. Commit one first; see docs/conductor.md." ;;
        failed) die "couldn't read $SETTINGS_PATH from $repo. Check your network and gh auth status." ;;
      esac
      errs="$(settings_errors "$SETTINGS_TEXT")"
      [ -z "$errs" ] || die "$repo's $SETTINGS_PATH on $def isn't valid: $(printf '%s' "$errs" | paste -sd ';' -)"
      # block first: the guard must never see an enabled repo without its block list.
      write_block "$repo" "$SETTINGS_TEXT"
      d="$(repo_dir "$repo")"
      printf '%s\n' "$def" | publish "$d/enabled" || die "can't write $d/enabled"
      say "enabled $repo (default branch $def)"
      # Where its trains will be built, so a wrong checkout is noticed now.
      local co why
      if co="$(find_checkout "$repo" 2>/dev/null)"; then
        say "checkout: $co"
        say "release folder: $co-train"
        why="$(release_folder_problem "$(lower "$repo")" "$co")"
        [ -z "$why" ] || printf 'hopper: %s\n' "$why" >&2
      else
        say "no local checkout found: clone $repo, or set checkout.$repo=<dir> in $(config_file), before its first train."
      fi
      ;;
    disable)
      d="$(repo_dir "$repo")"
      [ -f "$d/enabled" ] || nothing "$repo isn't enabled."
      rm -f "$d/enabled" "$d/block" || die "can't remove $d/enabled"
      say "disabled $repo"
      ;;
    stop)
      mkdir -p "$(dirname "$f")" || die "can't create $(dirname "$f")"
      printf '%s\n%s\n' "${reason:-stopped}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | publish "$f" ||
        die "can't write $f"
      # depart records its own stop, with the train; everyone else's is recorded here.
      [ "${STOP_EVENT:-true}" = false ] ||
        events_append stopped "$(lower "$repo")" "" "departures stopped for ${repo:-all repos}: ${reason:-stopped}"
      say "stopped ${repo:-all repos}${reason:+: $reason}"
      ;;
    start)
      [ -f "$f" ] || nothing "${repo:-all repos} wasn't stopped."
      rm -f "$f" || die "can't remove $f"
      events_append started "$(lower "$repo")" "" "departures may resume for ${repo:-all repos}" "" false
      say "started ${repo:-all repos} (departures may resume)"
      ;;
  esac
}

# '{"reason": ..., "since": ..., "scope": "repo"|"all"}' or null.
stop_json() { # owner/repo
  local f scope
  for scope in all repo; do
    if [ "$scope" = all ]; then f="$(trains_dir)/stop-all"; else f="$(repo_dir "$1")/stop"; fi
    if [ -f "$f" ]; then
      jq -Rn --arg scope "$scope" '[inputs] | {scope: $scope, reason: (.[0] // "stopped"), since: (.[1] // null)}' <"$f"
      return 0
    fi
  done
  printf 'null\n'
}

# ---- check -----------------------------------------------------------------------------
# Built-in exclusions: a car can't change its own rules, hooks, or the CI it is graded on.
BUILTIN_EXCLUSIONS='.hopper/*
.claude/*
.github/workflows/*
.github/CODEOWNERS
CODEOWNERS
docs/CODEOWNERS'

# 0 when PATH matches one of the patterns (one per line); * crosses folders.
path_matches() { # PATH PATTERNS
  local pat
  while IFS= read -r pat; do
    [ -n "$pat" ] || continue
    # shellcheck disable=SC2254 # the pattern is a glob on purpose
    case "$1" in $pat) return 0 ;; esac
  done <<<"$2"
  return 1
}

# The highest-numbered KIND-N.status.json in DIR, or nothing.
latest_status() { # DIR round|diff
  local f n best=0 out=""
  for f in "$1/$2"-*.status.json; do
    [ -f "$f" ] || continue
    n="${f##*/"$2"-}"
    n="${n%.status.json}"
    case "$n" in '' | *[!0-9]*) continue ;; esac
    if [ "$n" -gt "$best" ]; then
      best="$n"
      out="$f"
    fi
  done
  [ -n "$out" ] && printf '%s' "$out"
}

# Why run DIR doesn't show a whole-PR SHIP at HEAD, or nothing when it does.
run_problem() { # DIR owner/repo HEAD DEFAULT CHECKOUT
  local dir="$1" repo="$2" head="$3" def="$4" co="$5" round diff r d url base mb
  round="$(latest_status "$dir" round)" || {
    printf 'no plan review'; return
  }
  r="$(jq -c '{outcome, verdict, plan_sha}' "$round" 2>/dev/null)" || {
    printf 'unreadable plan review status'; return
  }
  [ "$(jq -r '"\(.outcome) \(.verdict)"' <<<"$r")" = "ok SHIP" ] || {
    printf 'plan review is %s' "$(jq -r '.verdict // .outcome' <<<"$r")"
    return
  }
  diff="$(latest_status "$dir" diff)" || {
    printf 'no diff audit'; return
  }
  d="$(jq -c '{outcome, verdict, plan_sha, head, dirty, base_commit}' "$diff" 2>/dev/null)" ||
    {
      printf 'unreadable diff audit status'; return
    }
  [ "$(jq -r '"\(.outcome) \(.verdict)"' <<<"$d")" = "ok SHIP" ] || {
    printf 'diff audit is %s' "$(jq -r '.verdict // .outcome' <<<"$d")"
    return
  }
  [ "$(jq -r .plan_sha <<<"$d")" = "$(jq -r .plan_sha <<<"$r")" ] || {
    printf 'the plan changed after its review'
    return
  }
  [ "$(jq -r .dirty <<<"$d")" = false ] || {
    printf 'diff audit ran on uncommitted changes'; return
  }
  [ "$(jq -r .head <<<"$d")" = "$head" ] || {
    printf 'diff audit was of %s, PR head is %s' "$(jq -r '.head // "?" | .[:7]' <<<"$d")" "${head:0:7}"
    return
  }
  # Same repo, when the run's folder (often a removed worktree) is still there.
  local rdir
  rdir="$(jq -r '.repo // empty' "$dir/run.json" 2>/dev/null)" || rdir=""
  if [ -n "$rdir" ] && [ -d "$rdir" ]; then
    url="$(git -C "$rdir" config --get remote.origin.url 2>/dev/null)" || url=""
    [ "$(lower "$(origin_repo "$url" || true)")" = "$(lower "$repo")" ] || {
      printf 'review ran in a checkout of another repo'
      return
    }
  fi
  [ -n "$co" ] || {
    printf 'no local checkout of %s' "$repo"; return
  }
  base="$(jq -r '.base_commit // empty' <<<"$d")"
  [ -n "$base" ] || {
    printf 'diff audit has no base commit'; return
  }
  mb="$(git -C "$co" merge-base "$head" "refs/remotes/origin/$def" 2>/dev/null)" ||
    {
      printf "can't find the PR's base in %s; fetch it" "$co"; return
    }
  git -C "$co" merge-base --is-ancestor "$base" "$mb" 2>/dev/null || {
    printf "diff audit started at %s, after the PR's base" "${base:0:7}"
    return
  }
}

# "ok RUN" or a reason: the review records for item N of REPO at HEAD.
review_verdict() { # owner/repo N HEAD DEFAULT CHECKOUT
  local plans k id dir why first=""
  plans="${REX_PAIR_PLANS:-$HOME/.claude/plans}/rex-pair-reviews"
  for k in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
    id="$(review_id "$1" "$2" "$k")" || return 1
    for dir in "$plans"/*/runs/"$id"; do
      [ -d "$dir" ] || continue
      why="$(run_problem "$dir" "$1" "$3" "$4" "$5")"
      if [ -z "$why" ]; then
        printf 'ok %s' "$id"
        return 0
      fi
      [ -n "$first" ] || first="$why ($id)"
    done
  done
  printf '%s' "${first:-no rex-pair review found for $(review_id "$1" "$2")}"
}

# jq: the runs that say how a commit of the default branch did, from a list of rollup contexts:
# not those of a pull request or a schedule, and for each check and workflow only the newest
# workflow run (a new dispatch replaces an old cancelled run). Each is {name, state}:
#   green; running; red: it ran, and failed;
#   notrun: it says nothing about the code. GitHub reports a job that got no runner, or hit a
#   spending limit, as a failure with no steps.
JQ_BRANCH_CHECKS='
  def branch_checks:
    [.[]? | if .__typename == "CheckRun" then
        {name, steps: (.steps.totalCount // 0), status: (.status // "COMPLETED"), result: (.conclusion // "PENDING"),
         actions: (.checkSuite.app.slug == "github-actions"), event: (.checkSuite.workflowRun.event // ""),
         workflow: (.checkSuite.workflowRun.workflow.databaseId // 0), run: (.checkSuite.workflowRun.databaseId // 0)}
      else {name: .context, steps: 0, result: (.state // "PENDING"),
         status: (if .state == "PENDING" or .state == "EXPECTED" then .state else "COMPLETED" end),
         actions: false, event: "", workflow: -1, run: 0} end
      | select(.event as $e | ["pull_request", "pull_request_target", "schedule"] | index($e) | not)]
    | group_by([.name, .workflow])
    | map((map(.run) | max) as $newest | .[] | select(.run == $newest)
        | . as $c
        | {name, result, status, state: (
            if .status != "COMPLETED" or .result == "PENDING" or .result == "EXPECTED" then "running"
            elif .result == "SUCCESS" then "green"
            elif (["FAILURE", "TIMED_OUT", "ERROR"] | index($c.result)) and ((.actions and .steps == 0) | not) then "red"
            else "notrun" end)});
'

# Would a merge-only train wait for nothing? Sets BRANCH_CHECKS_PROBLEM when a required check was
# never seen on a push to the default branch, by its latest commits. It takes the whole history, or
# 5 commits of the branch itself (not those of merged PRs), to say so; with less it is only a note.
BRANCH_CHECKS_PROBLEM=""
branch_checks_problem() { # owner/repo DEFAULT SETTINGS
  local page nodes="[]" after="" out="" more=true missing pages=0 oid full
  local unread="hopper: couldn't read the checks on $1's $2, so not checked whether its required checks run there."
  BRANCH_CHECKS_PROBLEM=""
  while [ "$more" = true ] && [ "$pages" -lt 3 ]; do
    pages=$((pages + 1))
    if ! page="$(gh_branch_checks "$1" "$after" 2>/dev/null)" ||
      ! nodes="$(printf '%s\n%s\n' "$nodes" "$page" | jq -cse '.[0] + .[1].nodes' 2>/dev/null)"; then
      printf '%s\n' "$unread" >&2
      return 0
    fi
    while :; do
      out="$(jq -c --argjson req "$(jq -c .ci.required <<<"$3")" "$JQ_BRANCH_CHECKS"'
      (map({key: .oid, value: .}) | from_entries) as $by
      | map(.statusCheckRollup.contexts.nodes // [] | branch_checks | .[]) as $runs
      | {missing: ($req - [$runs[] | select(.result != "SKIPPED") | .name]),
         running: any($runs[]; .state == "running"),
         own: ([.[0].oid // empty | recurse($by[.].parents.nodes[0].oid // empty; $by[.] != null)] | length)}' <<<"$nodes")" ||
        return 0
      [ "$(jq '.missing | length' <<<"$out")" -gt 0 ] || return 0
      # It may be among the checks that the page left out of a commit with more than 100.
      oid="$(jq -r 'map(select(.statusCheckRollup != null and .statusCheckRollup.contexts.pageInfo.hasNextPage != false))
      | .[0].oid // empty' <<<"$nodes")"
      [ -n "$oid" ] || break
      if ! full="$(gh_commit_checks "$1" "$oid" 2>/dev/null)" ||
        ! nodes="$(printf '%s\n%s\n' "$nodes" "$full" | jq -cse --arg oid "$oid" '.[1] as $f | .[0]
        | map(if .oid == $oid then .statusCheckRollup.contexts = {pageInfo: {hasNextPage: false}, nodes: $f} else . end)')"; then
        printf '%s\n' "$unread" >&2
        return 0
      fi
    done
    more="$(jq -r .pageInfo.hasNextPage <<<"$page")"
    after="$(jq -r .pageInfo.endCursor <<<"$page")"
  done
  # A check can still appear on a commit whose others are running.
  [ "$(jq -r .running <<<"$out")" = false ] || return 0
  missing="$(jq -r '.missing | join(", ")' <<<"$out")"
  if [ "$more" != true ] || [ "$(jq -r .own <<<"$out")" -ge 5 ]; then
    BRANCH_CHECKS_PROBLEM="CI: no run of $missing was found on pushes to $2, so a merge-only train would wait for nothing; run it on pushes to $2, or correct ci.required"
  else
    printf "hopper: no run of %s was found on the latest pushes to %s's %s; a merge-only train waits for it there.\n" "$missing" "$1" "$2" >&2
  fi
}

cmd_train_check() {
  local repo="" json=false
  while [ $# -gt 0 ]; do
    case "$1" in
      --json)
        json=true
        shift
        ;;
      -*) usage_error "unknown option for train check: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train check takes one owner/repo."
        valid_repo "$1" || usage_error "train check takes owner/repo: $1"
        repo="$1"
        shift
        ;;
    esac
  done
  if [ -z "$repo" ]; then
    resolve_current_repo || usage_error "not in a GitHub checkout; use hopper train check owner/repo"
    repo="$CURRENT_REPO"
  fi

  train_gate "$repo"
  if [ "$json" = true ]; then
    printf '%s\n' "$GATE_JSON"
  else
    jq -r '
      (if .ok then "\(.repo): ok to depart; \(.ready) of \(.cars | length) cars ready"
       else "\(.repo): not ok to depart: \(.problems | join("; "))" end),
      (.cars[] | "\(if .ready then "ready     " else "not ready " end) \(.pr)"
        + (if .item != null and .item != (.pr | ascii_downcase) then " (closes \(.item))" else "" end)
        + "  \(.title)"
        + (if .ready then "" else ": \(.reasons | join("; "))" end))' <<<"$GATE_JSON"
  fi
  if [ "$(jq -r .ok <<<"$GATE_JSON")" != true ]; then exit 1; fi
  [ "$(jq -r .ready <<<"$GATE_JSON")" -gt 0 ] || exit 3
}

# The departure gate for REPO, in the main shell. Sets:
#   GATE_JSON      what train check --json prints
#   GATE_CARS      every car with all its data (number, head_branch, files, item_number,
#                  review, reasons, ready, and exclusions: the reasons that are exclusions)
#   GATE_HARD      the problems other than the window, as a JSON list: stopped, not enabled,
#                  settings missing or invalid
#   GATE_DEF       the default branch;  GATE_CO  the main checkout ("" when there is none)
#   GATE_SETTINGS  the committed settings when valid, else ""
# and caches the result for train status and the status line (enabled repos only).
# shellcheck disable=SC2034 # read by cmd_depart.sh
GATE_JSON=""
# shellcheck disable=SC2034
GATE_CARS="[]"
# shellcheck disable=SC2034
GATE_HARD="[]"
# shellcheck disable=SC2034
GATE_DEF=""
# shellcheck disable=SC2034
GATE_CO=""
GATE_SETTINGS=""
# shellcheck disable=SC2034 # the GATE_ variables are read by cmd_depart.sh
train_gate() { # owner/repo
  local repo="$1"
  local cars def prs problems="[]" errs="" stopped window='{"open": false, "reason": "settings not read"}'
  cars="$(gh_cars "$repo")" || die "can't read $repo's pull requests. Check the repo and gh auth status."
  def="$(jq -r '.data.repository.defaultBranchRef.name // empty' <<<"$cars")"
  [ -n "$def" ] || die "can't read $repo's default branch."
  prs="$(jq -c --arg def "$def" '[.data.repository.pullRequests.nodes[] | select(.baseRefName == $def)]' <<<"$cars")" ||
    die "can't read $repo's pull requests."

  addp() { problems="$(jq -c --arg p "$1" '. + [$p]' <<<"$problems")"; }

  # Settings, from GitHub at the default branch.
  fetch_settings "$repo" "$def"
  case "$SETTINGS_FETCH" in
    missing) errs="no $SETTINGS_PATH on $def" ;;
    failed) errs="couldn't read $SETTINGS_PATH from GitHub" ;;
    ok) errs="$(settings_errors "$SETTINGS_TEXT")" ;;
  esac
  [ -z "$errs" ] || addp "settings: $(printf '%s' "$errs" | paste -sd ';' -)"

  local d
  d="$(repo_dir "$repo")"
  if [ -f "$d/enabled" ]; then
    # Refresh the guard's strings only from valid settings, and never down to nothing.
    if [ -z "$errs" ]; then
      local newblock
      newblock="$(block_strings "$SETTINGS_TEXT")"
      if [ -n "$newblock" ] || [ ! -s "$d/block" ]; then write_block "$repo" "$SETTINGS_TEXT"; fi
    fi
  else
    addp "not enabled: the owner runs hopper train enable $repo"
  fi

  stopped="$(stop_json "$repo")"
  [ "$stopped" = null ] || addp "stopped: $(jq -r '.reason' <<<"$stopped")"

  if [ -z "$errs" ]; then
    local w
    w="$(window_state "$SETTINGS_TEXT" "$(date +%s)")" || w="closed: couldn't work out the deploy window"
    window="$(window_json "$w")"
    [ "$w" = open ] || addp "window ${w}"
    if merge_only "$SETTINGS_TEXT"; then
      branch_checks_problem "$repo" "$def" "$SETTINGS_TEXT"
      [ -z "$BRANCH_CHECKS_PROBLEM" ] || addp "$BRANCH_CHECKS_PROBLEM"
    fi
  fi

  # The board: which PRs are cars.
  load_project
  local board
  board="$(pj '[.items[] | {ref: (.ref | ascii_downcase), kind, status: (.status // "Todo")}]')"

  local settings="${SETTINGS_TEXT:-null}"
  [ -z "$errs" ] || settings=null
  local base_cars
  base_cars="$(jq -c --arg repo "$repo" --argjson board "$board" --argjson s "$settings" '
    def ci_bad: ["FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"];
    def ctxs: [.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[]?
      | if .__typename == "CheckRun"
        then {name, result: (if (.status // "COMPLETED") != "COMPLETED" then "PENDING" else (.conclusion // "PENDING") end)}
        else {name: .context, result: (.state // "PENDING")} end];
    def major($t): ($t | capture("from v?(?<a>[0-9]+)[^ ]* to v?(?<b>[0-9]+)")? // null) as $m
      | if $m == null then true else $m.a != $m.b end;
    ($repo | ascii_downcase) as $r
    | [.[] as $pr
      | ("\($r)#\($pr.number)") as $me
      | ($board | map(select(.ref == $me)) | .[0]) as $self
      | [$pr.closingIssuesReferences.nodes[]?
         | {ref: ("\(.repository.nameWithOwner)#\(.number)" | ascii_downcase), body: (.body // "")}
         | . as $c | select($board | any(.ref == $c.ref))] as $closes
      | (if $self != null then {item: $self.ref, status: $self.status, n: $pr.number}
         elif ($closes | length) == 1 then
           ($board | map(select(.ref == $closes[0].ref)) | .[0]) as $it
           | {item: $it.ref, status: $it.status, n: ($it.ref | split("#")[1] | tonumber)}
         elif ($closes | length) > 1 then {item: null, status: null, n: null, several: true}
         else null end) as $link
      | select($link != null)
      | (($pr.author.login // "") | test("^(app/)?dependabot(\\[bot\\])?$")) as $bot
      | ($pr | ctxs) as $cx
      | (if $s == null then [] else
           [($s.exclusions.labels // [])[] as $l | select([$pr.labels.nodes[]?.name] | index($l)) | "label \($l)"]
           + [($s.exclusions.markers // [])[] as $mk
              | select([$pr.body // "", $closes[].body] | any(ascii_downcase | contains($mk | ascii_downcase)))
              | "marker \($mk)"]
           + (if $bot and ($s.exclusions.dependabot_major != false) and major($pr.title)
              then ["Dependabot major version bump (or a title hopper cannot read)"] else [] end)
         end) as $excluded
      | {
          pr: "\($repo)#\($pr.number)", number: $pr.number, url: $pr.url, title: $pr.title,
          head: $pr.headRefOid, head_branch: $pr.headRefName,
          kind: (if $bot then "dependabot" elif $self != null then "pr" else "issue" end),
          item: $link.item, item_number: $link.n,
          files: [$pr.files.nodes[]? | {path, change: .changeType}],
          bodies: ([$pr.body // ""] + [$closes[].body]),
          reasons: (
            (if $link.several then ["closes several hopper issues"] else [] end)
            + (if $link.status != null and ($link.status | ascii_downcase) != "in review"
               then ["hopper item is \($link.status), not In review"] else [] end)
            + (if $pr.isDraft then ["draft"] else [] end)
            + (if $pr.isCrossRepository then ["from a fork"] else [] end)
            + (if $pr.mergeable == "CONFLICTING" then ["conflicts with the default branch"]
               elif $pr.mergeable == "MERGEABLE" then []
               else ["GitHub is still checking whether it merges"] end)
            + (if ($pr.files.totalCount // 0) > 100 then ["too many files to check (over 100)"] else [] end)
            + (if $s == null then ["settings missing or invalid; CI and exclusions not checked"] else
                (([$cx[] | select(.result as $x | ci_bad | index($x)) | "CI: \(.name) \(.result | ascii_downcase)"])
                + [$s.ci.required[] as $req
                   | [$cx[] | select(.name == $req)] as $m
                   | if ($m | length) == 0 then "CI: \($req) has not run"
                     elif all($m[]; .result == "SUCCESS") then empty
                     else "CI: \($req) is \($m | map(.result | ascii_downcase) | unique | join("/"))" end]
                | unique)
                + $excluded
              end)
          ),
          exclusions: $excluded
        }]' <<<"$prs")" || die "couldn't work out the cars."

  # Per-car checks that need files, git or other API calls.
  local co="" fetch_env=() full="[]" car n head reasons extra excl path renamed exclude mig forbid diff why
  if co="$(find_checkout "$repo" 2>/dev/null)"; then
    no_prompt_env "$co"
    local heads
    heads="$(jq -r '.[].head_branch' <<<"$base_cars" | sort -u)"
    # shellcheck disable=SC2086 # branch names, one per word
    env "${fetch_env[@]}" git -C "$co" fetch -q origin "$def" $heads >/dev/null 2>&1 ||
      printf "hopper: couldn't fetch from %s; using what %s already has.\n" "$repo" "$co" >&2
  else
    co=""
  fi
  exclude="$BUILTIN_EXCLUSIONS"
  mig=""
  forbid=""
  local rules="{}" conflict="conflicts with the default branch"
  if [ "$settings" != null ]; then
    rules="$(jq -c '.trains.merge_rules // {}' <<<"$settings")"
    exclude="$exclude
$(jq -r '(.exclusions.paths // [])[]' <<<"$settings")"
    mig="$(jq -r '(.exclusions.migrations.paths // [])[]' <<<"$settings")"
    forbid="$(jq -r '(.exclusions.migrations.forbid // [])[]' <<<"$settings")"
  fi
  adde() { extra="$(jq -c --arg p "$1" '. + [$p]' <<<"$extra")"; }
  addx() { # a reason that is an exclusion: only the owner can merge the car
    adde "$1"
    excl="$(jq -c --arg p "$1" '. + [$p]' <<<"$excl")"
  }
  while IFS= read -r car; do
    [ -n "$car" ] || continue
    n="$(jq -r .number <<<"$car")"
    head="$(jq -r .head <<<"$car")"
    extra="[]"
    excl="[]"
    # Paths, with renames matched on the old name too.
    renamed=""
    if jq -e 'any(.files[]; .change == "RENAMED")' >/dev/null <<<"$car"; then
      renamed="$(gh_pr_renames "$repo" "$n")" || adde "couldn't read the renamed files"
    fi
    while IFS= read -r path; do
      [ -n "$path" ] || continue
      if path_matches "$path" "$exclude"; then addx "touches $path"; fi
    done < <(
      jq -r '.files[].path' <<<"$car"
      printf '%s\n' "$renamed"
    )
    # Migrations: only added files, with no forbidden words in their added lines.
    if [ -n "$mig" ]; then
      local mfiles="" ch
      while IFS=$'\t' read -r path ch; do
        [ -n "$path" ] || continue
        path_matches "$path" "$mig" || continue
        if [ "$ch" != ADDED ]; then
          addx "changes an existing migration $path"
        else
          mfiles="$mfiles$path"$'\n'
        fi
      done < <(jq -r '.files[] | "\(.path)\t\(.change)"' <<<"$car")
      while IFS= read -r path; do
        [ -n "$path" ] && path_matches "$path" "$mig" && addx "migration $path was renamed"
      done <<<"$renamed"
      if [ -n "$mfiles" ] && [ -n "$forbid" ]; then
        if diff="$(gh_pr_diff "$repo" "$n")"; then
          why="$(migration_problems "$diff" "$mfiles" "$forbid")"
          while IFS= read -r path; do [ -z "$path" ] || addx "$path"; done <<<"$why"
        else
          adde "couldn't read the diff to check migrations"
        fi
      fi
    fi
    # The review records.
    local review="null" item_n
    item_n="$(jq -r '.item_number // empty' <<<"$car")"
    if [ -n "$item_n" ]; then
      why="$(review_verdict "$repo" "$item_n" "$head" "$def" "$co")"
      case "$why" in
        ok\ *) review="\"${why#ok }\"" ;;
        *) adde "review: $why" ;;
      esac
    fi
    # GitHub doesn't know the repo's merge rules: try them.
    if [ "$rules" != "{}" ] && [ -n "$co" ] &&
      jq -e --arg c "$conflict" '.reasons | index($c) != null' >/dev/null <<<"$car" &&
      rules_solve "$co" "refs/remotes/origin/$def" "$head" "$rules"; then
      car="$(jq -c --arg c "$conflict" '.reasons -= [$c]' <<<"$car")"
    fi
    reasons="$(jq -c --argjson e "$extra" '.reasons + $e' <<<"$car")"
    full="$(jq -c --argjson c "$car" --argjson r "$reasons" --argjson rv "$review" \
      --argjson x "$excl" \
      '. + [$c | del(.bodies) | . + {review: $rv, reasons: $r, exclusions: (.exclusions + $x), ready: ($r | length == 0)}]' <<<"$full")"
  done < <(jq -c '.[]' <<<"$base_cars")

  GATE_JSON="$(jq -n --arg repo "$repo" --arg def "$def" --argjson problems "$problems" \
    --arg errs "$errs" --argjson stopped "$stopped" --argjson window "$window" --argjson cars "$full" '
    {repo: $repo, default_branch: $def, ok: ($problems | length == 0), problems: $problems,
     settings_errors: ($errs | split("\n") | map(select(. != ""))), stopped: $stopped,
     window: $window,
     cars: [$cars[] | del(.files, .head_branch, .item_number, .number, .exclusions)],
     ready: ($cars | map(select(.ready)) | length)}')"
  GATE_CARS="$full"
  GATE_HARD="$(jq -c '[.[] | select(startswith("window ") | not)]' <<<"$problems")"
  GATE_DEF="$def"
  GATE_CO="$co"
  GATE_SETTINGS=""
  [ -n "$errs" ] || GATE_SETTINGS="$SETTINGS_TEXT"
  if [ -d "$d" ]; then
    # A quiet event when the ready count changed since the last check; here, because train next
    # and depart check too. With no last check, zero isn't news.
    local was ready
    was="$(jq -r '.ready | numbers' "$d/last-check.json" 2>/dev/null)" || was=""
    ready="$(jq -r .ready <<<"$GATE_JSON")"
    if jq -c --arg t "$(date +%s)" '. + {checked_at: ($t | tonumber)}' <<<"$GATE_JSON" |
      publish "$d/last-check.json" 2>/dev/null && [ "$ready" != "${was:-0}" ]; then
      events_append ready "$(lower "$repo")" "" "$ready car$([ "$ready" = 1 ] || printf s) ready" "" false
    fi
    if [ -n "$GATE_SETTINGS" ]; then
      printf '%s\n' "$GATE_SETTINGS" | publish "$d/settings.json" 2>/dev/null || true
    fi
  fi
}

# The migration files (one per line in FILES) whose added lines contain a forbidden word,
# as reasons, one per line.
migration_problems() { # DIFF FILES FORBID
  jq -rn --arg diff "$1" --arg files "$2" --arg forbid "$3" '
    ($files | split("\n") | map(select(. != ""))) as $fs
    | ($forbid | split("\n") | map(select(. != "") | ascii_downcase)) as $fb
    | reduce ($diff | split("\n")[]) as $l ({file: null, hits: []};
        .file as $f
        | if ($l | startswith("+++ b/")) then .file = ($l | ltrimstr("+++ b/"))
        elif ($l | startswith("+++ ")) then .file = null
        elif $f != null and ($fs | index([$f])) != null and ($l | startswith("+")) then
          ($l | ascii_downcase) as $low
          | .hits += [$fb[] | select(. as $w | $low | contains($w)) | "migration \($f) adds \(.)"]
        else . end)
    | .hits | unique | .[]'
}
