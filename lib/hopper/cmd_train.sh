# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. Release trains: what assemble and depart (cmd_depart.sh) still need in shell until #100,
# and the kill switch for when the Go program can't run. The guard is in cli/internal/guard, and the gate and
# every other train command but assemble, depart, followups, abandon, bump, worktree and note in cli/internal/train.
# Nothing here merges or deploys. See docs/conductor.md.

# shellcheck source=go.sh
. "${BASH_SOURCE[0]%/*}/go.sh"

# shellcheck disable=SC2034 # used by cmd_depart.sh
SETTINGS_PATH=.hopper/conductor.json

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
    stop) cmd_train_stop "$@" ;; # only when the Go program couldn't do it; needs neither gh nor jq
    assemble | depart | followups | abandon | bump | worktree)
      need_basics
      "cmd_train_$sub" "$@"
      ;;
    note)
      command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
      cmd_train_note "$@"
      ;;
    '' | --help | -h) cmd_help train ;;
    *) usage_error "unknown train command: $sub (see hopper train --help)" ;;
  esac
}

# ---- settings --------------------------------------------------------------------------

# Every problem with the settings in FILE, one per line; nothing when valid. A file, because a shell
# variable drops NUL bytes, and the settings would pass without them. The rules are in
# cli/internal/settings, once, so this gate and `hopper train validate` can't disagree. Nothing
# means valid, so when the program can't run, that is a problem too. Depart still reads the settings with jq.
# The rules refuse all that jq or bash would read in another way (test/fixtures/train/odd-settings.json has the
# cases), and jq has a last look here all the same.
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

# ---- registry and kill switch ----------------------------------------------------------

# Read the committed settings of REPO at BRANCH, and check them. SETTINGS_FETCH is ok, missing or
# failed. When ok, SETTINGS_ERRORS has their problems, and SETTINGS_TEXT the settings if there are none.
SETTINGS_TEXT=""
SETTINGS_ERRORS=""
SETTINGS_FETCH=""
# shellcheck disable=SC2034 # read by cmd_depart.sh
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

# Stop departures of REPO, or of all when it is empty. For depart, which records the event itself.
write_stop() { # owner/repo REASON
  local d f
  if [ -n "$1" ]; then d="$(repo_dir "$1")" f=stop; else d="$(trains_dir)" f=stop-all; fi
  mkdir -p "$d" 2>/dev/null || die "can't create $d"
  { printf '%s\n%s\n' "${2:-stopped}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" | publish "$d/$f"; } 2>/dev/null ||
    die "can't write $d/$f"
}

# write_stop, and its event. CODE is why, for the event; manual without one.
stop_departures() { # owner/repo REASON [CODE]
  write_stop "$1" "$2"
  events_append stopped "$(lower "$1")" "" "departures stopped for ${1:-all repos}: ${2:-stopped}" "" "" \
    "$(event_reason "${3:-manual}")"
}

# hopper train stop when the Go program isn't built or breaks off (cli_stop in go.sh): the kill switch
# always works, and writes its file before the event can start a build. Otherwise
# cli/internal/train/registry.go does it, in the same words; test/unit/cli_build.bats compares the two.
cmd_train_stop() { # ARGS...
  local repo="" all=false reason=""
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
      -*) usage_error "unknown option for train stop: $1" ;;
      *)
        [ -z "$repo" ] || usage_error "train stop takes one owner/repo."
        valid_repo "$1" || usage_error "train stop takes owner/repo: $1"
        repo="$1"
        shift
        ;;
    esac
  done
  [ -n "$repo" ] || [ "$all" = true ] || usage_error "usage: hopper train stop (OWNER/REPO | --all) [--reason TEXT]"
  { [ -n "$repo" ] && [ "$all" = true ]; } && usage_error "use either OWNER/REPO or --all."
  stop_departures "$repo" "$reason"
  say "stopped ${repo:-all repos}${reason:+: $reason}"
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
# means that nobody looked. The Go program has the rules, for the gate and for this.
run_problem() { # DIR owner/repo HEAD DEFAULT CHECKOUT
  cli_answer train-review-problem "$@"
}

# jq: the runs that say how a commit of the default branch did, from a list of rollup contexts:
# not those of a pull request or a schedule, and for each check and workflow only the newest
# workflow run (a new dispatch replaces an old cancelled run). Each is {name, state}:
#   green; running; red: it ran, and failed;
#   notrun: it says nothing about the code. GitHub reports a job that got no runner, or hit a
#   spending limit, as a failure with no steps.
# With them, run (the workflow run, 0 for none) and actions (is it a GitHub Actions job).
# shellcheck disable=SC2034 # used by cmd_depart.sh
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

# The departure gate for REPO, in the main shell, for assemble, depart and a redeploy. The Go program has it
# (cli/internal/train/gate.go), for train check and train next too; this only takes over what it found:
#   GATE_JSON       what train check --json prints, without the warnings
#   GATE_CARS       every car with all its data (number, head_branch, files, item_number,
#                   review, reasons, ready, and exclusions: the reasons that are exclusions)
#   GATE_HARD       the problems other than the window, as a JSON list: stopped, not enabled,
#                   settings missing or invalid, perl missing when the settings need it
#   GATE_DEF        the default branch;  GATE_CO  the main checkout ("" when there is none)
#   GATE_SETTINGS   the committed settings when valid, else ""
#   GATE_SEND_BACK  the cars whose CI failed or that conflict, for bump_send_back
#   GATE_EXCLUDED   the items that only the owner can merge, for park_excluded
#   PROJECT         the board it read
# Goes with them in #100.
GATE_JSON=""
GATE_CARS="[]"
GATE_HARD="[]"
GATE_DEF=""
GATE_CO=""
GATE_SETTINGS=""
GATE_SEND_BACK="[]"
GATE_EXCLUDED="[]"
# shellcheck disable=SC2034 # read by cmd_depart.sh and items.sh
train_gate() { # owner/repo
  local out
  out="$(cli_answer train-gate "$1")" || exit 1 # stderr says why
  jq -es 'length == 1 and (.[0] | (.gate | type) == "object" and (.board.project_id | type) == "string"
    and .board.project_id != "" and all(.cars, .hard, .send_back, .excluded; type == "array"))' >/dev/null 2>&1 <<<"$out" ||
    die "couldn't read what the gate found for $1; run hopper train check $1."
  if ! { GATE_JSON="$(jq .gate <<<"$out")" && GATE_CARS="$(jq -c .cars <<<"$out")" && GATE_HARD="$(jq -c .hard <<<"$out")" &&
    GATE_DEF="$(jq -r .default_branch <<<"$out")" && GATE_CO="$(jq -r .checkout <<<"$out")" &&
    GATE_SETTINGS="$(jq -r .settings <<<"$out")" && GATE_SEND_BACK="$(jq -c .send_back <<<"$out")" &&
    GATE_EXCLUDED="$(jq -c .excluded <<<"$out")" && PROJECT="$(jq -c .board <<<"$out")"; }; then
    die "couldn't read what the gate found for $1; run hopper train check $1."
  fi
}
