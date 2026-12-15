# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Release trains, the safety floor: the registry of enabled repos and the
# kill switch (enable, disable, stop, start), and the gate (check). The guard is in
# cli/internal/guard, and train validate, window and settings are in cli/internal/train. Nothing
# here merges or deploys. See docs/conductor.md.

# shellcheck source=go.sh
. "${BASH_SOURCE[0]%/*}/go.sh"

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

# Why this machine can't watch failed CI for a deploy (deploy.rerun_failed_ci), or nothing. Looked for
# on hopper's own PATH, not the settings' env: gh_until runs it in hopper's process.
perl_problem() { # SETTINGS-JSON
  jq -e '.deploy.rerun_failed_ci == true' >/dev/null 2>&1 <<<"$1" || return 0
  command -v perl >/dev/null 2>&1 ||
    printf 'perl is missing, and deploy.rerun_failed_ci needs it; install perl (apt install perl), or turn the setting off'
}

trains_dir() { printf '%s/hopper/trains' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# The registry folder of owner/repo; names are lower-cased, as GitHub ignores case.
repo_dir() { printf '%s/%s' "$(trains_dir)" "$(lower "$1")"; } # owner/repo

cmd_train() {
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  case "$sub" in
    enable | disable | stop | start)
      need_basics
      cmd_train_switch "$sub" "$@"
      ;;
    check)
      need_basics
      cmd_train_check "$@"
      ;;
    next | assemble | depart | followups | abandon | bump | worktree)
      need_basics
      "cmd_train_$sub" "$@"
      ;;
    status | report | budget | statusline)
      command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
      "cmd_train_$sub" "$@"
      ;;
    '' | --help | -h) cmd_help train ;;
    *) usage_error "unknown train command: $sub (see hopper train --help)" ;;
  esac
}

# ---- settings --------------------------------------------------------------------------

# Every problem with the settings in FILE, one per line; nothing when valid. A file, because a shell
# variable drops NUL bytes, and the settings would pass without them. The rules are in
# cli/internal/settings, once, so this gate and `hopper train validate` can't disagree. Nothing
# means valid, so when the program can't run, that is a problem too. block_strings, the window and the
# gate still read the settings with jq. The rules refuse all that jq or bash would read in another way
# (test/fixtures/train/odd-settings.json has the cases), and jq has a last look here all the same.
settings_errors() { # FILE
  local CLI="" errs
  if cli_ready && errs="$("$CLI" train-settings-errors <"$1")"; then
    [ -n "$errs" ] || jq -e . >/dev/null 2>&1 <"$1" || errs="the settings are not valid JSON"
    [ -z "$errs" ] || printf '%s\n' "$errs"
  else
    printf "the settings couldn't be checked\n"
  fi
}

# ---- deploy window ---------------------------------------------------------------------

# date for an epoch: GNU takes -d @S, BSD takes -r S.
date_at() { # EPOCH TZ FORMAT
  LC_ALL=C TZ="$2" date -d "@$1" "+$3" 2>/dev/null || LC_ALL=C TZ="$2" date -r "$1" "+$3"
}

# "open" or "closed: <reason>" for SETTINGS-JSON at EPOCH (valid settings only). The same as
# Settings.Window in cli/, until what uses it has moved (#99, #100): train status, the status line
# and the map must never wait for a build. test/unit/train_window.bats compares the two.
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

# ---- registry and kill switch ----------------------------------------------------------

# Read the committed settings of REPO at BRANCH, and check them. SETTINGS_FETCH is ok, missing or
# failed. When ok, SETTINGS_ERRORS has their problems, and SETTINGS_TEXT the settings if there are none.
SETTINGS_TEXT=""
SETTINGS_ERRORS=""
SETTINGS_FETCH=""
fetch_settings() { # owner/repo BRANCH
  local raw said
  SETTINGS_TEXT=""
  SETTINGS_ERRORS=""
  SETTINGS_FETCH=failed
  raw="$(mktemp "${TMPDIR:-/tmp}/hopper-settings.XXXXXX")" || return 0
  if said="$(gh_settings_file "$1" "$2" 2>&1 >"$raw")"; then
    SETTINGS_FETCH=ok
    SETTINGS_ERRORS="$(settings_errors "$raw")"
    [ -n "$SETTINGS_ERRORS" ] || SETTINGS_TEXT="$(cat "$raw")"
  elif grep -q 'HTTP 404' <<<"$said"; then
    SETTINGS_FETCH=missing
  fi
  rm -f "$raw"
}

# Write REPO's block strings: deploy.command joined by spaces, then every guard.block.
write_block() { # owner/repo SETTINGS-JSON
  local d strings
  d="$(repo_dir "$1")"
  # On its own line: in a pipe, a failure here would publish an empty list.
  strings="$(block_strings "$2")" || die "can't read the deploy commands in $1's settings; check them with hopper train validate."
  mkdir -p "$d" || die "can't create $d"
  printf '%s' "${strings:+$strings$'\n'}" | publish "$d/block" || die "can't write $d/block"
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
      errs="$SETTINGS_ERRORS"
      [ -z "$errs" ] || die "$repo's $SETTINGS_PATH on $def isn't valid: $(printf '%s' "$errs" | paste -sd ';' -)"
      # block first: the guard must never see an enabled repo without its block list.
      write_block "$repo" "$SETTINGS_TEXT"
      d="$(repo_dir "$repo")"
      printf '%s\n' "$def" | publish "$d/enabled" || die "can't write $d/enabled"
      say "enabled $repo (default branch $def)"
      # Where its trains will be built, so a wrong checkout is noticed now.
      local why
      look_for_checkout "$repo"
      case $? in
        0)
          say "checkout: $CHECKOUT"
          say "release folder: $CHECKOUT-train"
          why="$(release_folder_problem "$(lower "$repo")" "$CHECKOUT")"
          [ -z "$why" ] || printf 'hopper: %s\n' "$why" >&2
          ;;
        1) say "no local checkout found: clone $repo, or set checkout.$repo=<dir> in $(config_file), before its first train." ;;
        *) say "couldn't look for the local checkout: fix what hopper where $repo says, before its first train." ;;
      esac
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
      # depart records its own stop, with the train; everyone else's is recorded here. STOP_CODE is
      # why, when hopper itself stops them.
      [ "${STOP_EVENT:-true}" = false ] ||
        events_append stopped "$(lower "$repo")" "" "departures stopped for ${repo:-all repos}: ${reason:-stopped}" "" "" \
          "$(event_reason "${STOP_CODE:-manual}")"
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

# Why run DIR doesn't show a whole-PR SHIP at HEAD, or nothing when it does. Nothing and a failure
# means that nobody looked.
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
  # In one jq: two reads that both fail would look the same.
  [ "$(printf '%s\n' "$d" "$r" | jq -n '(input | .plan_sha) as $d | (input | .plan_sha) as $r
    | ($d | type) == "string" and $d != "" and $d == $r')" = true ] || {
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
  local rdir=""
  if [ -e "$dir/run.json" ]; then
    # jq has no complaint about an empty file, so one object is asked for.
    rdir="$(jq -rs 'if length == 1 and (.[0] | type) == "object" then .[0].repo // empty
      else error("not a run record") end' "$dir/run.json" 2>/dev/null)" || {
      printf 'unreadable review run record'; return
    }
  fi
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
      why="$(run_problem "$dir" "$1" "$3" "$4" "$5")" || [ -n "$why" ] || why="couldn't check the review"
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
# With them, run (the workflow run, 0 for none) and actions (is it a GitHub Actions job).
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
        | {name, result, status, run, actions, state: (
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

# What GitHub's own protection of BRANCH, the backstop behind the guard, lacks: a JSON list with one
# sentence when it doesn't require every check in ci.required, else an empty one. Only a warning: it
# never stops a train. gh's own words are dropped, as a repo without rulesets can answer with an error.
protection_warnings() { # owner/repo BRANCH SETTINGS
  local rules classic unread=false
  rules="$(gh_rule_checks "$1" "$2" 2>/dev/null)" || { rules="" unread=true; }
  classic="$(gh_protection_checks "$1" "$2" 2>/dev/null)" || { classic="" unread=true; }
  jq -c --arg b "$2" --arg has "$rules"$'\n'"$classic" --argjson unread "$unread" '
    (.ci.required - ($has | split("\n"))) as $missing
    | ($missing | join(", ")) as $m
    | if $missing == [] then []
      elif $unread then ["couldn'"'"'t read all of GitHub'"'"'s rules for \($b), so not checked whether it requires \($m)"]
      else ["GitHub doesn'"'"'t require \($m) on \($b), so a PR can be merged without \(if ($missing | length) > 1 then "them" else "it" end); add \(if ($missing | length) > 1 then "them" else "it" end) to the branch protection of \($b)"]
      end' <<<"$3"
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
  local warnings="[]"
  [ -z "$GATE_SETTINGS" ] || warnings="$(protection_warnings "$repo" "$GATE_DEF" "$GATE_SETTINGS")" || warnings="[]"
  GATE_JSON="$(jq --argjson w "$warnings" '. + {warnings: $w}' <<<"$GATE_JSON")"
  if [ "$json" = true ]; then
    printf '%s\n' "$GATE_JSON"
  else
    jq -r '
      (if .ok then "\(.repo): ok to depart; \(.ready) of \(.cars | length) cars ready"
       else "\(.repo): not ok to depart: \(.problems | join("; "))" end),
      (.warnings[] | "warning: \(.)"),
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
#                  settings missing or invalid, perl missing when the settings need it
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
    ok) errs="$SETTINGS_ERRORS" ;;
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
    local w perl
    perl="$(perl_problem "$SETTINGS_TEXT")"
    [ -z "$perl" ] || addp "$perl"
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
  # All on stdin: a big board is too long for an argument.
  base_cars="$(printf '%s\n' "$prs" "$board" "$settings" | jq -cn --arg repo "$repo" '
    input as $prs | input as $board | input as $s |
    def ci_bad: ["FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"];
    def ctxs: [.commits.nodes[0].commit.statusCheckRollup.contexts.nodes[]?
      | if .__typename == "CheckRun"
        then {name, result: (if (.status // "COMPLETED") != "COMPLETED" then "PENDING" else (.conclusion // "PENDING") end)}
        else {name: .context, result: (.state // "PENDING")} end];
    def major($t): ($t | capture("from v?(?<a>[0-9]+)[^ ]* to v?(?<b>[0-9]+)")? // null) as $m
      | if $m == null then true else $m.a != $m.b end;
    ($repo | ascii_downcase) as $r
    | [$prs[] as $pr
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
          file_count: ($pr.files.totalCount // 0),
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
        }]')" || die "couldn't work out the cars."

  # Per-car checks that need files, git or other API calls.
  local co="" looked fetch_env=() full="" line car n head extra excl path renames renamed exclude mig forbid diff why
  # A program that can't be built is only a problem here, and nothing on stderr: without settings,
  # nothing before this has needed it.
  looked=3
  if (cli_ready) 2>/dev/null; then
    look_for_checkout "$repo"
    looked=$?
    co="$CHECKOUT"
  fi
  # stderr has the reason, which can name folders of this machine; problems can end up on GitHub.
  case "$looked" in
    2) addp "couldn't look for the local checkout; hopper where $repo says why" ;;
    3) addp "can't look for the local checkout: hopper's Go program can't run; hopper where $repo says why" ;;
  esac
  if [ -n "$co" ]; then
    no_prompt_env "$co"
    local heads
    heads="$(jq -r '.[].head_branch' <<<"$base_cars" | sort -u)"
    # shellcheck disable=SC2086 # branch names, one per word
    env "${fetch_env[@]}" git -C "$co" fetch -q origin "$def" $heads >/dev/null 2>&1 ||
      printf "hopper: couldn't fetch from %s; using what %s already has.\n" "$repo" "$co" >&2
  fi
  exclude="$BUILTIN_EXCLUSIONS"
  mig=""
  forbid=""
  local rules="{}" conflict="conflicts with the default branch"
  if [ "$settings" != null ]; then
    # A list that can't be read isn't an empty one.
    local unread="couldn't read the exclusions in $repo's settings; run hopper train check $repo again."
    rules="$(jq -c '.trains.merge_rules // {}' <<<"$settings")" ||
      die "couldn't read the merge rules in $repo's settings; run hopper train check $repo again."
    exclude="$exclude
$(jq -r '(.exclusions.paths // [])[]' <<<"$settings")" || die "$unread"
    mig="$(jq -r '(.exclusions.migrations.paths // [])[]' <<<"$settings")" || die "$unread"
    forbid="$(jq -r '(.exclusions.migrations.forbid // [])[]' <<<"$settings")" || die "$unread"
  fi
  adde() { extra="$(jq -c --arg p "$1" '. + [$p]' <<<"$extra")"; }
  addx() { # a reason that is an exclusion: only the owner can merge the car
    adde "$1"
    excl="$(jq -c --arg p "$1" '. + [$p]' <<<"$excl")"
  }
  # Whatever can't be read or checked is a reason of its own: it must never look like "no problems".
  local paths changes rc
  while IFS= read -r car; do
    [ -n "$car" ] || continue
    extra="[]"
    excl="[]"
    n="$(jq -r .number <<<"$car")" || adde "couldn't read its number"
    head="$(jq -r .head <<<"$car")" || adde "couldn't read its head"
    # Paths, with renames matched on the old name too. The car keeps the old names: a renamed
    # file is its own under both. The lists go to jq on stdin: they can be too long for an argument.
    # A PR with over 100 files can't be a car, so its renames aren't read.
    renamed=""
    rc=0
    jq -e '.file_count <= 100 and any(.files[]; .change == "RENAMED")' >/dev/null <<<"$car" || rc=$?
    if [ "$rc" -gt 1 ]; then # 1 is the answer no
      adde "couldn't read the renamed files"
    elif [ "$rc" -eq 0 ]; then
      if renames="$(gh_pr_renames "$repo" "$n")" && path="$(jq -r .previous <<<"$renames" 2>/dev/null)" &&
        line="$(printf '%s\n' "$car" "$renames" | jq -cn '
          input as $car | [inputs] as $r
          | ($r | map({key: .path, value: .previous}) | from_entries) as $old
          | $car | .files |= map(if ($old[.path] // "") != "" then .previous = $old[.path] else . end)' 2>/dev/null)" &&
        [ -n "$line" ]; then
        renamed="$path"
        car="$line"
        # Without its old name, a file could hide an exclusion, and a finding about it has no car.
        if line="$(printf '%s\n' "$extra" "$car" | jq -cn '
          input as $e | input as $c | $e + [$c.files[] | select(.change == "RENAMED" and .previous == null)
            | "couldn\u0027t read the old name of \(.path)"]')"; then
          extra="$line"
        else
          adde "couldn't read the renamed files"
        fi
      else
        adde "couldn't read the renamed files"
      fi
    fi
    paths="$(jq -r '.files[].path' <<<"$car")" || adde "couldn't read its file names"
    while IFS= read -r path; do
      [ -n "$path" ] || continue
      if path_matches "$path" "$exclude"; then addx "touches $path"; fi
    done <<<"$paths"$'\n'"$renamed"
    # Migrations: only added files, with no forbidden words in their added lines.
    if [ -n "$mig" ]; then
      local mfiles="" ch
      changes="$(jq -r '.files[] | "\(.path)\t\(.change)"' <<<"$car")" || adde "couldn't check the migrations"
      while IFS=$'\t' read -r path ch; do
        [ -n "$path" ] || continue
        path_matches "$path" "$mig" || continue
        if [ "$ch" != ADDED ]; then
          addx "changes an existing migration $path"
        else
          mfiles="$mfiles$path"$'\n'
        fi
      done <<<"$changes"
      while IFS= read -r path; do
        [ -n "$path" ] && path_matches "$path" "$mig" && addx "migration $path was renamed"
      done <<<"$renamed"
      if [ -n "$mfiles" ] && [ -n "$forbid" ]; then
        if ! diff="$(gh_pr_diff "$repo" "$n")"; then
          adde "couldn't read the diff to check migrations"
        elif ! why="$(migration_problems "$diff" "$mfiles" "$forbid")"; then
          adde "couldn't check the migrations"
        else
          while IFS= read -r path; do [ -z "$path" ] || addx "$path"; done <<<"$why"
        fi
      fi
    fi
    # The review records.
    local review="null" item_n
    item_n="$(jq -r '.item_number // empty' <<<"$car")" || adde "couldn't read which item it is for"
    if [ -n "$item_n" ]; then
      why="$(review_verdict "$repo" "$item_n" "$head" "$def" "$co")"
      case "$why" in
        ok\ *) review="\"${why#ok }\"" ;;
        "no local checkout of "*)
          [ "$looked" -lt 2 ] || why="couldn't look for the local checkout"
          adde "review: $why"
          ;;
        *) adde "review: $why" ;;
      esac
    fi
    # GitHub doesn't know the repo's merge rules: try them.
    if [ "$rules" != "{}" ] && [ -n "$co" ] &&
      jq -e --arg c "$conflict" '.reasons | index($c) != null' >/dev/null <<<"$car" &&
      rules_solve "$co" "refs/remotes/origin/$def" "$head" "$rules"; then
      car="$(jq -c --arg c "$conflict" '.reasons -= [$c]' <<<"$car")"
    fi
    # A train passes each of its cars to jq as one argument, which Linux keeps under 128 KB, so a
    # bigger car isn't ready.
    if line="$(printf '%s\n' "$car" "$extra" "$excl" "$review" | jq -cn '
      (input | del(.bodies)) as $c | input as $e | input as $x | input as $rv
      | ($c.reasons + $e + (if ($c | tojson | utf8bytelength) > 100000
          then ["its file names are too long to check (over 100 KB)"] else [] end)) as $r
      | $c + {review: $rv, reasons: $r, exclusions: ($c.exclusions + $x), ready: ($r | length == 0)}')" &&
      [ -n "$line" ]; then
      full="$full$line"$'\n'
    else
      printf "hopper: couldn't check %s#%s, so it is left out; run hopper train check %s again.\n" "$repo" "$n" "$repo" >&2
    fi
  done < <(jq -c '.[]' <<<"$base_cars")
  full="$(jq -sc . <<<"$full")" || die "couldn't work out the cars."

  GATE_JSON="$(jq --arg repo "$repo" --arg def "$def" --argjson problems "$problems" \
    --arg errs "$errs" --argjson stopped "$stopped" --argjson window "$window" '
    . as $cars
    | {repo: $repo, default_branch: $def, ok: ($problems | length == 0), problems: $problems,
     settings_errors: ($errs | split("\n") | map(select(. != ""))), stopped: $stopped,
     window: $window,
     cars: [$cars[] | del(.files, .file_count, .head_branch, .item_number, .number, .exclusions)],
     ready: ($cars | map(select(.ready)) | length)}' <<<"$full")"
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
# as reasons, one per line. Fails when it couldn't look. The diff goes to jq on stdin: Linux keeps
# one argument under 128 KB.
migration_problems() { # DIFF FILES FORBID
  jq -Rrn --arg files "$2" --arg forbid "$3" '
    ($files | split("\n") | map(select(. != ""))) as $fs
    | ($forbid | split("\n") | map(select(. != "") | ascii_downcase)) as $fb
    | reduce inputs as $l ({file: null, hits: []};
        .file as $f
        | if ($l | startswith("+++ b/")) then .file = ($l | ltrimstr("+++ b/"))
        elif ($l | startswith("+++ ")) then .file = null
        elif $f != null and ($fs | index([$f])) != null and ($l | startswith("+")) then
          ($l | ascii_downcase) as $low
          | .hits += [$fb[] | select(. as $w | $low | contains($w)) | "migration \($f) adds \(.)"]
        else . end)
    | .hits | unique | .[]' <<<"$1"
}
