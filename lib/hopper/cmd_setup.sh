# shellcheck shell=bash disable=SC2016,SC2034 # jq single-quoted; PROJECT is read in items.sh
# Sourced by bin/hopper. Setup: init, doctor, install-skill.

PRIORITY_OPTIONS='[
  {"name": "P0", "color": "RED", "description": "Drop everything"},
  {"name": "P1", "color": "ORANGE", "description": "Next up"},
  {"name": "P2", "color": "YELLOW", "description": "Soon"},
  {"name": "P3", "color": "GRAY", "description": "Someday"}
]'
STATUS_OPTIONS='[
  {"name": "Todo", "color": "GRAY", "description": ""},
  {"name": "In progress", "color": "YELLOW", "description": ""},
  {"name": "Needs you", "color": "RED", "description": "Waiting on a person"},
  {"name": "In review", "color": "BLUE", "description": ""},
  {"name": "Done", "color": "GREEN", "description": ""}
]'

# What init has to do to the loaded project's fields, as a JSON array of
# {field, action: ok|create|add|incompatible, ...}. Existing options keep their IDs, and
# names are compared without case, so GitHub's "In Progress" counts as "In progress".
schema_plan() {
  pj '
    def need($name; $type; $want):
      field($name) as $f
      | if $f == null then {field: $name, action: "create", type: $type, options: $want}
        elif $f.type != $type then {field: $name, action: "incompatible", type: $type, has: $f.type}
        elif $type != "SINGLE_SELECT" then {field: $name, action: "ok"}
        else ($f.options // [] | map(.name | ascii_downcase)) as $have
          | ($want | map(select((.name | ascii_downcase) as $n | $have | index($n) | not))) as $miss
          | if ($miss | length) == 0 then {field: $name, action: "ok"}
            else {field: $name, action: "add", id: $f.id, missing: [$miss[].name],
                  options: (($f.options | map({id, name, color, description: (.description // "")})) + $miss)}
            end
        end;
    [need("Priority"; "SINGLE_SELECT"; $p), need("Status"; "SINGLE_SELECT"; $s),
     need("Queue"; "NUMBER"; null)]
  ' --argjson p "$PRIORITY_OPTIONS" --argjson s "$STATUS_OPTIONS"
}

schema_problems() { # PLAN -> one line per incompatible field
  jq -r '.[] | select(.action == "incompatible")
    | "The \(.field) field is \(.has), but Hopper needs \(.type). Rename or delete it in the project settings, then run hopper init again."' <<<"$1"
}

# ---- init ------------------------------------------------------------------------------
cmd_init() {
  local owner="" title="Hopper" reason ojson number oid plan problems pid line
  while [ $# -gt 0 ]; do
    case "$1" in
      --owner | --title)
        [ $# -ge 2 ] || usage_error "$1 needs a value."
        [ "$1" = --owner ] && owner="$2"
        [ "$1" = --title ] && title="$2"
        shift 2
        ;;
      *) usage_error "unknown option for init: $1 (see hopper init --help)" ;;
    esac
  done
  [ -n "$title" ] || usage_error "--title can't be empty."
  reason="$(check_auth)" || die "$reason"
  [ -n "$owner" ] || owner="$(config_get owner || true)"
  [ -n "$owner" ] || owner="$(gh_viewer_login)" || die "can't tell who you are on GitHub. Pass --owner."
  ojson="$(gh_owner "$owner")" || die "can't find the GitHub user or organization $owner."
  number="$(jq -r --arg t "$title" '[.data.repositoryOwner.projectsV2.nodes[]?
    | select(.title == $t)] | sort_by(.number) | .[0].number // empty' <<<"$ojson")"
  if [ -z "$number" ]; then
    oid="$(jq -r '.data.repositoryOwner.id // empty' <<<"$ojson")"
    [ -n "$oid" ] || die "can't find the GitHub user or organization $owner."
    number="$(gh_create_project "$oid" "$title" | jq -r '.data.createProjectV2.projectV2.number // empty')"
    [ -n "$number" ] || die "couldn't create the project \"$title\" for $owner."
    say "created project \"$title\" (#$number) for $owner"
  else
    say "found project \"$title\" (#$number) of $owner"
  fi
  CFG_OWNER="$owner"
  CFG_PROJECT="$number"
  load_project
  plan="$(schema_plan)"
  problems="$(schema_problems "$plan")"
  [ -z "$problems" ] || die "$problems Nothing was changed."
  pid="$(project_id)"
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    local f action
    f="$(jq -r .field <<<"$line")"
    action="$(jq -r .action <<<"$line")"
    case "$action" in
      create)
        gh_create_field "$pid" "$f" "$(jq -r .type <<<"$line")" "$(jq -c .options <<<"$line")" ||
          die "couldn't create the $f field."
        say "created field $f"
        ;;
      add)
        gh_update_options "$(jq -r .id <<<"$line")" "$(jq -c .options <<<"$line")" ||
          die "couldn't add options to the $f field."
        say "added to $f: $(jq -r '.missing | join(", ")' <<<"$line")"
        ;;
    esac
  done < <(jq -c '.[] | select(.action == "create" or .action == "add")' <<<"$plan")
  config_write_project "$owner" "$number"
  say "ready: $(pj '.url' -r)"
  say "config: $(config_file)"
}

# ---- doctor ----------------------------------------------------------------------------
cmd_doctor() {
  [ $# -eq 0 ] || usage_error "doctor takes no arguments."
  local bad=0 reason pages plan problems
  ok() { printf 'ok       %s\n' "$*"; }
  problem() {
    printf 'problem  %s\n' "$*"
    bad=1
  }
  if command -v gh >/dev/null 2>&1; then ok "gh"; else problem "gh is missing (https://cli.github.com)"; fi
  if command -v jq >/dev/null 2>&1; then ok "jq"; else problem "jq is missing (brew install jq)"; fi
  # The map is optional, so this never fails doctor.
  if ! map_outdated; then
    ok "map (built)"
  elif command -v go >/dev/null 2>&1; then
    ok "map (hopper map builds it)"
  else
    printf 'note     hopper map needs Go (brew install go, or https://go.dev/dl)\n'
  fi
  # Nor does the Go program. Without it, setup, map --json, train status and train stop still work, but
  # lanes get no next item, trains don't depart, and the guard blocks.
  if ! cli_outdated "$HOPPER_HOME"; then
    ok "events and trains (built)"
  elif cli_go "$HOPPER_HOME" >/dev/null; then
    ok "events and trains (built on first use)"
  else
    printf 'note     hopper list, next, queue, brief, name, where, add, set, move, claim, status, done, shipped, hold, lane next, checkout-state, worktree, events, notifications and release trains need Go (brew install go, or https://go.dev/dl)\n'
    printf 'note     the train guard needs Go too: where its hook is installed, it blocks every command until then\n'
  fi
  [ "$bad" -eq 0 ] || return 1
  if reason="$(check_auth)"; then ok "gh auth (project scope)"; else problem "$reason"; fi
  if ! project_configured; then
    problem "no project configured in $(config_file). Run: hopper init"
    return 1
  fi
  load_project_config
  ok "config: $CFG_OWNER project $CFG_PROJECT"
  if ! pages="$(gh_project_pages "$CFG_OWNER" "$CFG_PROJECT" 2>/dev/null)" ||
    ! PROJECT="$(normalize_project <<<"$pages" 2>/dev/null)"; then
    problem "can't read project $CFG_PROJECT of $CFG_OWNER. Run: hopper init"
    return 1
  fi
  ok "project: $(pj '.url' -r) ($(pj '.items | length') items)"
  plan="$(schema_plan)"
  problems="$(schema_problems "$plan")"
  if [ -n "$problems" ]; then
    problem "$problems"
  elif [ "$(jq '[.[] | select(.action != "ok")] | length' <<<"$plan")" != 0 ]; then
    problem "fields need setting up: $(jq -r '[.[] | select(.action != "ok") | .field] | join(", ")' <<<"$plan"). Run: hopper init"
  else
    ok "fields: Priority, Status, Queue"
  fi
  doctor_trains
  [ "$bad" -eq 0 ]
}

# For each repo with release trains: does GitHub itself require its CI checks, and is perl here when its
# settings need it? Never fails doctor.
doctor_trains() {
  local repo def warnings perl
  while IFS= read -r repo; do
    [ -n "$repo" ] || continue
    SETTINGS_TEXT=""
    if def="$(gh_default_branch "$repo" 2>/dev/null)" && [ -n "$def" ]; then fetch_settings "$repo" "$def" 2>/dev/null; fi
    if [ -z "$SETTINGS_TEXT" ] || ! warnings="$(protection_warnings "$repo" "$def" "$SETTINGS_TEXT")"; then
      printf "warning  %s: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check %s\n" "$repo" "$repo"
    elif [ "$warnings" = "[]" ]; then
      printf 'ok       %s: GitHub requires its CI checks on %s\n' "$repo" "$def"
    else
      jq -r --arg r "$repo" '.[] | "warning  \($r): \(.)"' <<<"$warnings"
    fi
    perl="$(perl_problem "${SETTINGS_TEXT:-null}")"
    [ -z "$perl" ] || printf 'warning  %s: %s\n' "$repo" "$perl"
  done < <(enabled_repos)
}

# ---- install-skill ---------------------------------------------------------------------
# Links (or with --copy, copies) skill/hopper into Claude Code's skills folder. Never
# replaces a skill it didn't install.
cmd_install_skill() {
  local copy=false src dest skills cur
  while [ $# -gt 0 ]; do
    case "$1" in
      --copy) copy=true ;;
      *) usage_error "unknown option for install-skill: $1" ;;
    esac
    shift
  done
  src="$HOPPER_HOME/skill/hopper"
  [ -f "$src/SKILL.md" ] || die "the skill isn't in this install: $src/SKILL.md is missing."
  # The hopper plugin's guard finds hopper here when it isn't on the session's PATH.
  config_set bin "$HOPPER_HOME/bin/hopper" ||
    printf "hopper: couldn't record hopper's path in %s; the plugin's guard will look on PATH.\n" "$(config_file)" >&2
  skills="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills"
  dest="$skills/hopper"
  if [ -L "$dest" ]; then
    cur="$(cd -P "$dest" 2>/dev/null && pwd -P)" || cur=""
    if [ "$cur" = "$(cd -P "$src" && pwd -P)" ] && [ "$copy" = false ]; then
      say "already installed: $dest -> $src"
      return 0
    fi
    [ "$cur" = "$(cd -P "$src" && pwd -P)" ] ||
      die "$dest links somewhere else. Remove it first if it's an old Hopper skill."
    rm -f "$dest"
  elif [ -e "$dest" ]; then
    [ -f "$dest/.installed-by-hopper" ] ||
      die "a different skill is already at $dest. Move it away first."
    rm -rf "$dest"
  fi
  mkdir -p "$skills" || die "can't create $skills"
  if [ "$copy" = true ]; then
    if ! cp -R "$src" "$dest" || ! : >"$dest/.installed-by-hopper"; then
      die "couldn't copy the skill to $dest"
    fi
    say "copied the skill to $dest"
  else
    ln -s "$src" "$dest" || die "couldn't link $dest"
    say "linked $dest -> $src"
  fi
}
