# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. hopper map --json: one snapshot of every repo's hopper and trains, from
# one board read and the local train state. It writes nothing. The format is in docs/map.md.

MAP_NEXT_MAX=5 # items listed in hopper.next

cmd_map() {
  local repo="" json=false repos r all
  while [ $# -gt 0 ]; do
    case "$1" in
      --json)
        json=true
        shift
        ;;
      --repo)
        [ $# -ge 2 ] || usage_error "--repo needs a value."
        valid_repo "$2" || usage_error "--repo takes owner/repo: $2"
        repo="$2"
        shift 2
        ;;
      *) usage_error "unknown option for map: $1 (see hopper map --help)" ;;
    esac
  done
  [ "$json" = true ] || usage_error "hopper map has no live view yet; use hopper map --json."
  load_project
  repos="$(map_repos "$repo")" || die "couldn't list the repos on the board."
  all="$(
    while IFS= read -r r; do
      [ -n "$r" ] || continue
      map_repo_json "$r" || exit
    done <<<"$repos"
  )" || exit
  jq -s --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '{v: 1, generated_at: $t, repos: .}' <<<"$all"
}

# The repos to show, one per line: those with an item on the board and the enabled ones, or
# just ONLY. GitHub ignores case in names; the board's casing wins.
map_repos() { # [ONLY]
  pj '
    ([.items[] | select(.archived | not) | .repo]) as $board
    | ($enabled | split("\n") | map(select(. != ""))) as $on
    | reduce (if $only == "" then $board[], $on[] else $only end) as $r ({}; .[$r | ascii_downcase] //= $r)
    | to_entries | sort_by(.key)[]
    | .key as $k | [$board[] | select(ascii_downcase == $k)][0] // .value
  ' -r --arg only "$1" --arg enabled "$(enabled_repos)"
}

# The JSON object in FILE, or null when it is missing or damaged.
json_object() { # FILE
  jq -ce 'select(type == "object")' "$1" 2>/dev/null || printf 'null\n'
}

# One repo of the map.
map_repo_json() { # owner/repo
  local r d st id cars="[]" check settings next
  r="$(lower "$1")"
  d="$(repo_dir "$r")"
  st="$(repo_status_json "$r" 2>/dev/null)" && [ -n "$st" ] ||
    die "can't read the train state of $1 in $d; look for a damaged state.json under its runs folder."
  id="$(jq -r '.open_train.id // empty' <<<"$st")"
  if [ -n "$id" ]; then
    cars="$(state_read "$r" "$id" | jq -ce '[(.cars // [])[].number]' 2>/dev/null)" ||
      die "can't read the cars of train $id of $1 in $(state_file "$r" "$id")."
  fi
  check="$(json_object "$d/last-check.json")"
  settings="$(json_object "$d/settings.json")"
  next="$(lane_order "$1" '[]' | jq -c --argjson n "$MAP_NEXT_MAX" '[.[:$n][] | {ref, title, why, url}]')" &&
    [ -n "$next" ] || die "couldn't order the items of $1."
  pj "$LANE_JQ"'
    (.items | map({key: (.ref | ascii_downcase), value: .ref}) | from_entries) as $refs
    | [.items[] | select(.archived | not) | select(isdone | not)
       | select((.repo | ascii_downcase) == ($repo | ascii_downcase)) | statusname] as $statuses
    | def in_status($s): $statuses | map(select(. == $s)) | length;
      [lane_todo($repo)] as $todo
    | [$todo[] | lane_hold] as $holds
    | def held($l): $holds | map(select(. == $l)) | length;
      def car: {pr: (.pr | split("#")[1] | tonumber), url};
      (if $st.enabled then $check.cars // [] else [] end) as $platform
    | {
        repo: $repo, enabled: $st.enabled,
        signal: (if $st.enabled | not then "off"
                 elif $st.stopped != null then "stop"
                 elif $st.window != null and $st.window.open and $st.today != null and $st.today < $st.budget
                 then "go" else "wait" end),
        window: (if $st.enabled then $st.window else null end),
        budget: (if $st.enabled and $st.today != null then {today: $st.today, per_day: $st.budget} else null end),
        hopper: {
          queued: ($todo | map(select(.queue != null)) | length),
          in_progress: in_status("in progress"), in_review: in_status("in review"),
          needs_you: in_status("needs you"),
          todo: {takeable: ($holds | map(select(. == null)) | length),
                 held: {"needs-owner": held("needs-owner"), "owner-task": held("owner-task"),
                        "store-release": held("store-release"), wontfix: held("wontfix")}},
          next: $next
        },
        lanes: [],
        platform: {
          checked_at: (if $st.enabled and $st.checked_at != null then $st.checked_at | todate else null end),
          ready: [$platform[] | select(.ready)
                  | car + {item: (.item | if . == null then null else $refs[ascii_downcase] // . end)}],
          parked: [$platform[] | select(.ready | not) | car + {reasons}]
        },
        train: ($st.open_train | if . == null then null else {id, phase, cars: $cars, release_pr} end),
        last_train: ($st.last_train | if . == null then null else {id, status, when} end),
        destination: ($settings.deploy.verify.version_url? // null
          | if . == null then null
            else {host: ([capture("^https://(?<h>[^/?#]+)").h][0]), version_url: ., commit: null} end)
      }
  ' --arg repo "$1" --argjson st "$st" --argjson cars "$cars" --argjson check "$check" \
    --argjson settings "$settings" --argjson next "$next" ||
    die "couldn't put together the map of $1 from its train state in $d."
}
