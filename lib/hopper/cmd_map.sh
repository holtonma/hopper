# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. hopper map starts the live map: the Go server in map/, built here when
# needed. hopper map --json is what it draws: one snapshot of every repo's hopper and trains,
# from one board read, the local train state and the lane records. It changes nothing but, with
# --board-max-age, its own copy of the board. The format is in docs/map.md. hopper map --lan serves
# the map to other devices too, to whoever has the private link (--link, --new-token).
# hopper map install keeps it running without a terminal.

MAP_NEXT_MAX=5 # items listed in hopper.next
MAP_PORT=7811
MAP_LABEL=com.github.holtonma.hopper.map
MAP_LOG_MAX=1048576 # bytes
# What the always-on map gets from the shell that installs it, or it could show another board,
# or use another login of gh.
MAP_ENV="XDG_STATE_HOME XDG_CONFIG_HOME GH_CONFIG_DIR HOPPER_OWNER HOPPER_PROJECT"

# The arguments of --port must be a port.
map_check_port() { # ARGS...
  [ $# -ge 2 ] || usage_error "--port needs a number."
  [[ "$2" =~ ^[1-9][0-9]{0,4}$ ]] && [ "$2" -le 65535 ] || usage_error "--port takes a number from 1 to 65535: $2"
}

cmd_map() {
  local repo="" json=false age="" port="" browser=true mode="" repos r all at
  case "${1:-}" in
    install)
      shift
      map_install "$@"
      return
      ;;
    uninstall)
      shift
      map_uninstall "$@"
      return
      ;;
  esac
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
      --board-max-age)
        [ $# -ge 2 ] || usage_error "--board-max-age needs a number of seconds."
        [[ "$2" =~ ^(0|[1-9][0-9]{0,5})$ ]] || usage_error "--board-max-age takes seconds, like 60: $2"
        age="$2"
        shift 2
        ;;
      --port)
        map_check_port "$@"
        port="$2"
        shift 2
        ;;
      --no-open)
        browser=false
        shift
        ;;
      --lan | --link | --new-token)
        [ -z "$mode" ] || [ "$mode" = "$1" ] || usage_error "$mode and $1 don't go together."
        mode="$1"
        shift
        ;;
      *) usage_error "unknown option for map: $1 (see hopper map --help)" ;;
    esac
  done
  if [ "$json" = false ]; then
    [ -z "$repo$age" ] || usage_error "--repo and --board-max-age go with --json."
    [ "$mode" != --link ] || [ "$browser" = true ] || usage_error "--no-open doesn't go with --link."
    case "$mode" in
      --new-token)
        [ -z "$port" ] && [ "$browser" = true ] || usage_error "--new-token takes no other option."
        map_new_token
        say "The map has a new private link; the old one and every device that used it are shut out."
        say "To print the new link: hopper map --link (with the map's --port, if it has one)."
        return
        ;;
      --link) map_link "${port:-$MAP_PORT}" ;;
      --lan) map_serve "${port:-$MAP_PORT}" false lan ;;
    esac
    map_serve "${port:-$MAP_PORT}" "$browser"
  fi
  [ -z "$port$mode" ] && [ "$browser" = true ] ||
    usage_error "--port, --no-open, --lan, --link and --new-token don't go with --json."
  MAP_BOARD=null
  if [ -n "$age" ]; then map_load_board "$age"; else load_project; fi
  repos="$(map_repos "$repo")" || die "couldn't list the repos on the board."
  # Before the train state is read: what an event of an earlier second says is in the snapshot.
  at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  # The Go program reads the trains' state. When it can't be built, it has said why.
  [ -z "$repos" ] || cli_ready || exit 1
  all="$(
    while IFS= read -r r; do
      [ -n "$r" ] || continue
      map_repo_json "$r" || exit
    done <<<"$repos"
  )" || exit
  jq -s --arg t "$at" --argjson board "$MAP_BOARD" '
    {v: 2, generated_at: $t} + (if $board == null then {} else {board: $board} end) + {repos: .}' <<<"$all"
}

# The map's own folder: the built server, its copy of the board and the token of its private link.
map_dir() { printf '%s/hopper/map' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# ---- The board, kept for a while -------------------------------------------------------
# The server asks for a snapshot after events and once a minute, and each board read costs API
# budget that the lanes and conductors share. board.json holds {owner, project, tried_at, read_at, error,
# board}. GitHub is asked again only when the last try is more than SECS old. A failed read
# counts as a try and keeps the last good board, so a GitHub that fails isn't asked more often.
MAP_BOARD=null # {read_at, error} of the board in use, for the snapshot

# load_project, from board.json when its last try is at most SECS old.
map_load_board() { # SECS
  local f now saved out board err=""
  load_project_config
  f="$(map_dir)/board.json"
  now="$(date +%s)"
  saved="$(jq -ce --arg owner "$CFG_OWNER" --arg project "$CFG_PROJECT" '
    select(type == "object" and .owner == $owner and .project == $project and (.tried_at | type) == "number")
    | select((.board == null and (.error | type) == "string")
             or ((.board.items | type) == "array" and (.read_at | type) == "number"))' "$f" 2>/dev/null)" ||
    saved=null
  if ! jq -e --argjson now "$now" --argjson age "$1" \
    '. != null and $now - .tried_at >= 0 and $now - .tried_at <= $age' <<<"$saved" >/dev/null; then
    # In a subshell, since load_project dies. Its notes come first; the board is the last line.
    if out="$(
      load_project 2>&1
      printf '\n%s' "$PROJECT"
    )"; then
      board="${out##*$'\n'}"
      out="${out%$'\n'*}"
      [ -z "$out" ] || printf '%s\n' "$out" >&2
    else
      board="$(jq -c '.board?' <<<"$saved")"
      err="${out##*$'\n'}"
      err="${err#hopper: }"
      [ -n "$err" ] || err="can't read the board. Check: hopper doctor"
    fi
    saved="$(jq -c --arg owner "$CFG_OWNER" --arg project "$CFG_PROJECT" --arg err "$err" --argjson now "$now" \
      --argjson read "$(jq '.read_at?' <<<"$saved")" '
      {owner: $owner, project: $project, tried_at: $now,
       read_at: (if $err == "" then $now else $read end),
       error: (if $err == "" then null else $err end), board: .}' <<<"$board")" ||
      die "couldn't put the board together. Check: hopper doctor"
    (umask 077 && mkdir -p "$(map_dir)" && publish "$f" <<<"$saved") 2>/dev/null ||
      printf "hopper: couldn't save the board in %s, so every snapshot reads it from GitHub.\n" "$f" >&2
  fi
  PROJECT="$(jq -c '.board' <<<"$saved")"
  [ "$PROJECT" != null ] || die "$(jq -r '.error' <<<"$saved")"
  MAP_BOARD="$(jq -c '{read_at: (.read_at | todate), error}' <<<"$saved")"
}

# ---- The live map ----------------------------------------------------------------------

# Something on this machine answers on PORT.
map_port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; } # PORT

# Become the map's server. With "lan", for other devices too, which need the private link.
map_serve() { # PORT BROWSER [lan]
  local url="http://127.0.0.1:$1/" opener="" lan=()
  map_rotate_log # first: a start that fails is tried again and again by launchd
  load_project_config
  if map_port_open "$1"; then
    if map_agent_holds "$1"; then
      if grep -q '<string>--lan</string>' "$(agent_file "$MAP_LABEL")"; then
        url="the link that hopper map --link --port $1 prints"
      fi
      die "the map that hopper map install set up is already running on port $1: open $url. To change its options, run hopper map install again; to stop it, hopper map uninstall."
    fi
    [ -z "${3:-}" ] ||
      die "port $1 is in use. If that is the map, stop it first; if not, pick another with hopper map --lan --port N."
    die "port $1 is in use. If that is the map, open $url; if not, pick another with hopper map --port N."
  fi
  map_build
  if [ -n "${3:-}" ]; then
    [ -e "$(map_token_file)" ] || map_new_token
    lan=(--lan --token-file "$(map_token_file)" --name "$(map_host)")
    # Output that goes to a file or another program would keep the link.
    [ ! -t 1 ] || lan+=(--show-link)
  fi
  if [ "$2" = true ]; then
    case "$(uname -s)" in Darwin) opener=open ;; *) opener=xdg-open ;; esac
    command -v "$opener" >/dev/null 2>&1 || opener=""
  fi
  if [ -n "$opener" ]; then
    # Once the server answers; $$ is its pid after the exec below.
    (
      for ((i = 0; i < 100; i++)); do
        kill -0 "$$" 2>/dev/null || exit 0
        if map_port_open "$1"; then exec "$opener" "$url"; fi
        sleep 0.1
      done
    ) </dev/null >/dev/null 2>&1 &
  fi
  exec "$(map_dir)/hopper-map" --hopper "$HOPPER_HOME/bin/hopper" --events "$(events_file)" --port "$1" \
    ${lan[@]+"${lan[@]}"}
}

# ---- The private link of --lan ---------------------------------------------------------
# The token is made here, since the server never writes a file. The server reads it on every
# request, so a new one counts at once. It never goes into an argument or a message.

map_token_file() { printf '%s/token' "$(map_dir)"; }

# Put TOKEN in the token file all at once, for this user only. Not with publish: the name of its
# temporary file can be guessed, and a file already there would keep its mode.
map_write_token() ( # TOKEN
  umask 077
  mkdir -p "$(map_dir)" && tmp="$(mktemp "$(map_token_file).XXXXXX")" || exit 1
  if chmod 600 "$tmp" && printf '%s\n' "$1" >"$tmp" && mv -f "$tmp" "$(map_token_file)"; then exit 0; fi
  rm -f "$tmp"
  exit 1
)

# Put 32 random bytes in the token file, as base64url.
map_new_token() {
  local new
  [ ! -d "$(map_token_file)" ] || die "$(map_token_file) is a folder; remove it and run this again."
  new="$(head -c 32 /dev/urandom | base64 | tr '/+' '_-' | tr -d '=\n')"
  [[ "$new" =~ ^[A-Za-z0-9_-]{43}$ ]] || die "couldn't make a token; check that head, base64 and tr work here."
  map_write_token "$new" 2>/dev/null ||
    die "can't write the token in $(map_dir); check that the folder is yours."
}

# This machine's name on the local network, or nothing when it can't be used in a link.
map_host() {
  local name=""
  [ "$(uname -s)" != Darwin ] || name="$(scutil --get LocalHostName 2>/dev/null)"
  [ -n "$name" ] || name="$(uname -n)"
  name="${name%%.*}"
  [[ ! "$name" =~ ^[A-Za-z0-9-]+$ ]] || printf '%s.local' "$name"
}

# Become the server's command that prints the links.
map_link() { # PORT
  [ -e "$(map_token_file)" ] || die "there is no private link yet; start the map with hopper map --lan first."
  map_build
  exec "$(map_dir)/hopper-map" --link --token-file "$(map_token_file)" --name "$(map_host)" --port "$1"
}

# ---- Always on -------------------------------------------------------------------------

map_log() { printf '%s/hopper/map.log' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

# Keep one old copy of a log that got big. Not by renaming it: launchd opened it for this process
# already, for appending, and would go on writing to the renamed one.
map_rotate_log() {
  local log size
  log="$(map_log)"
  [ -f "$log" ] || return 0
  size="$(wc -c <"$log" 2>/dev/null)" && [ "${size:-0}" -gt "$MAP_LOG_MAX" ] || return 0
  { cp "$log" "$log.1" && : >"$log"; } 2>/dev/null ||
    printf "hopper: couldn't shorten %s; check its permissions.\n" "$log" >&2
}

# The agent that hopper map install set up serves on PORT now. Not when it is this very process, which
# then found something else on its port.
map_agent_holds() { # PORT
  local f port pid
  f="$(agent_file "$MAP_LABEL")"
  [ -f "$f" ] && [ "$(uname -s)" = Darwin ] || return 1
  port="$(sed -n 's|.*<string>--port</string><string>\([0-9]*\)</string>.*|\1|p' "$f")"
  [ "${port:-$MAP_PORT}" = "$1" ] || return 1
  pid="$(agent_pid "$MAP_LABEL")"
  [ -n "$pid" ] && [ "$pid" != "$$" ]
}

map_plist() { # PATH WORD...
  local path="$1"
  shift
  agent_plist "$MAP_LABEL" "$path" "$(map_log)" "$MAP_ENV" '<key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>30</integer>' "$@"
}

# For a double-quoted value in a systemd unit.
unit_quote() { printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' -e 's/%/%%/g'; }

# The whole output is a unit file. It names no log file: the journal keeps the output, and limits it.
map_systemd_unit() { # PATH HOPPER WORD...
  local path="$1" hop="$2" name
  shift 2
  cat <<EOF
# Save this as ~/.config/systemd/user/hopper-map.service, then run:
#   systemctl --user daemon-reload
#   systemctl --user enable --now hopper-map.service
# To keep it running while you are logged out: loginctl enable-linger
# Its log: journalctl --user -u hopper-map
[Unit]
Description=hopper map: the live map of hopper's repos and release trains

[Service]
ExecStart="$(unit_quote "$hop")" $*
Restart=on-failure
RestartSec=30
Environment="PATH=$(unit_quote "$path")"
EOF
  for name in $MAP_ENV; do
    [ -z "${!name:-}" ] || printf 'Environment="%s=%s"\n' "$name" "$(unit_quote "${!name}")"
  done
  printf '\n[Install]\nWantedBy=default.target\n'
}

map_install() { # [--lan] [--port N] [--dry-run]
  local hop="$HOPPER_HOME/bin/hopper" port="" network=false dry=false t f path words=() tools=() i
  while [ $# -gt 0 ]; do
    case "$1" in
      --lan) network=true ;;
      --dry-run) dry=true ;;
      --port)
        map_check_port "$@"
        port="$2"
        shift
        ;;
      *) usage_error "unknown option for map install: $1 (see hopper map --help)" ;;
    esac
    shift
  done
  for t in jq gh go; do # go: after an update, the agent builds the server again
    f="$(command -v "$t")" || die "$t isn't on PATH; the always-on map needs it, so install it first."
    tools+=("$f")
  done
  path="$(agent_path "$hop" "${tools[@]}")" || exit
  words=(map --no-open)
  [ "$network" = false ] || words+=(--lan)
  [ -z "$port" ] || words+=(--port "$port")
  if [ "$(uname -s)" != Darwin ]; then
    map_systemd_unit "$path" "$hop" "${words[@]}"
    return
  fi
  if [ "$dry" = true ]; then
    map_plist "$path" "$hop" "${words[@]}"
    return
  fi
  load_project_config
  port="${port:-$MAP_PORT}"
  if map_port_open "$port" && ! map_agent_holds "$port"; then
    die "port $port is in use. If that is a map you started, stop it first; if not, pick another with hopper map install --port N."
  fi
  cli_ready || exit 1
  map_build
  [ "$network" = false ] || [ -e "$(map_token_file)" ] || map_new_token
  f="$(map_plist "$path" "$hop" "${words[@]}" | agent_install "$MAP_LABEL" "$(map_log)")" || exit
  say "installed $f: the map starts when you log in, and again when it stops (log: $(map_log))."
  for ((i = 0; i < 100; i++)); do
    if map_port_open "$port"; then break; fi
    sleep 0.1
  done
  [ "$i" -lt 100 ] ||
    die "the map doesn't answer on port $port yet; the end of $(map_log) may say why. launchd tries again every 30 seconds."
  if [ "$network" = true ]; then
    say "It is on your network, port $port, for devices with the private link. To print the link: hopper map --link --port $port"
  else
    say "It is at http://127.0.0.1:$port/"
  fi
}

map_uninstall() {
  [ $# -eq 0 ] || usage_error "usage: hopper map uninstall"
  [ "$(uname -s)" = Darwin ] ||
    nothing "hopper didn't install the systemd unit, so remove it yourself: systemctl --user disable --now hopper-map.service, then delete ~/.config/systemd/user/hopper-map.service."
  agent_uninstall "$MAP_LABEL" map
}

# The server must be built: there is none, it is of another checkout, or something in map/ is
# newer (a folder is, after a file in it was deleted).
map_outdated() {
  local bin
  bin="$(map_dir)/hopper-map"
  [ -x "$bin" ] && [ "$(cat "$bin.src" 2>/dev/null)" = "$HOPPER_HOME" ] || return 0
  [ -n "$(find "$HOPPER_HOME/map" -newer "$bin" 2>/dev/null | head -n 1)" ]
}

map_build() {
  local bin new
  map_outdated || return 0
  command -v go >/dev/null 2>&1 ||
    die "the map needs Go: install it (brew install go, or https://go.dev/dl) and run hopper map again."
  bin="$(map_dir)/hopper-map"
  new="$bin.new.$$"
  (umask 077 && mkdir -p "$(map_dir)" && : >"$new.start") || die "can't write in $(map_dir)."
  printf 'hopper: building the map. The first time, Go may also download the version it needs.\n' >&2
  if ! go build -C "$HOPPER_HOME/map" -trimpath -buildvcs=false -o "$new" .; then
    rm -f "$new" "$new.start"
    die "couldn't build the map (see above); fix that and run hopper map again."
  fi
  # Dated from the build's start, so an edit made during it counts as newer. The checkout's
  # name is gone while the server changes: cut off in between, the next run builds again.
  if ! { touch -r "$new.start" "$new" && rm -f "$new.start" "$bin.src" && mv -f "$new" "$bin" &&
    printf '%s\n' "$HOPPER_HOME" >"$bin.src"; }; then
    die "couldn't put the map's server in $bin."
  fi
}

# ---- The snapshot ----------------------------------------------------------------------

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
  local r d st id train="null" busy check settings next lanes
  r="$(lower "$1")"
  d="$(repo_dir "$r")"
  st="$(repo_status_json "$r" 2>/dev/null)" && [ -n "$st" ] ||
    die "can't read the train state of $1 in $d; look for a damaged state.json under its runs folder."
  id="$(jq -r '.open_train.id // empty' <<<"$st")"
  if [ -n "$id" ]; then
    train="$(state_read "$r" "$id" | jq -ce '
      {since: (.phase_at // .stops[.phase // ""] // (if .phase == "assembled" then .created else null end)),
       cars: [(.cars // [])[] | {number, title, item, url}]}' 2>/dev/null)" ||
      die "can't read the cars of train $id of $1 in $(state_file "$r" "$id")."
  fi
  busy="$(train_busy_json "$r")" && [ -n "$busy" ] || busy="[]"
  check="$(json_object "$d/last-check.json")"
  settings="$(json_object "$d/settings.json")"
  next="$(lane_order "$1" '[]' | jq -c --argjson n "$MAP_NEXT_MAX" '[.[:$n][] | {ref, title, why, url}]')" &&
    [ -n "$next" ] || die "couldn't order the items of $1."
  lanes="$(lane_records "$1")" && [ -n "$lanes" ] || die "couldn't read the lane records of $1."
  pj "$LANE_JQ"'
    (.items | map({key: (.ref | ascii_downcase), value: .ref}) | from_entries) as $refs
    | [.items[] | select(.archived | not) | select(isdone | not)
       | select((.repo | ascii_downcase) == ($repo | ascii_downcase))] as $active
    | [$active[] | statusname] as $statuses
    | ($lanes | map({key: (.ref | ascii_downcase), value: .}) | from_entries) as $records
    | def in_status($s): $statuses | map(select(. == $s)) | length;
      [lane_todo($repo)] as $todo
    | [$todo[] | lane_hold] as $holds
    | [.items[] | select(.archived | not) | select(statusname == "waiting")
       | select((.repo | ascii_downcase) == ($repo | ascii_downcase))
       | {ref, title, for: waiting_for, url}] as $waiting
    | def held($l): $holds | map(select(. == $l)) | length;
      def title: .title | if type == "string" and . != "" then . else null end;
      def item: .item | if . == null then null else $refs[ascii_downcase] // . end;
      def car: {pr: (.pr | split("#")[1] | tonumber), title: title, item: item, url};
      (if $st.enabled then $check[0].cars // [] else [] end) as $platform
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
          needs_you: in_status("needs you"), waiting: in_status("waiting"),
          waiting_items: $waiting,
          todo: {takeable: ($holds | map(select(. == null)) | length),
                 held: {"needs-owner": held("needs-owner"), "owner-task": held("owner-task"),
                        "store-release": held("store-release"), wontfix: held("wontfix")}},
          next: $next
        },
        lanes: ([$active[] | select(statusname == "in progress")
                 | .ref as $ref | $records[$ref | ascii_downcase] // empty | .ref = $ref]
                | sort_by([.claimed_at, (.ref | split("#")[1] | tonumber)])),
        platform: {
          checked_at: (if $st.enabled and $st.checked_at != null then $st.checked_at | todate else null end),
          ready: [$platform[] | select(.ready) | car],
          parked: [$platform[] | select(.ready | not) | car + {reasons}]
        },
        train: ($st.open_train | if . == null then null else {
            id, phase, since: $train.since, working: (.id as $id | any($busy[]; .doing == "depart" and .train == $id)),
            cars: [$train.cars[] | {pr: .number, title: title, item: item, url}], release_pr} end),
        assembling: (if $st.enabled and $st.open_train == null
                     then [$busy[] | select(.doing == "assemble") | {id: .train, since, testing}][0] else null end),
        last_train: ($st.last_train | if . == null then null else {id, status, when, merge_only, cars, cause} end),
        merge_only: ($settings.deploy.none? == true),
        destination: ($settings.deploy.verify.version_url? // null
          | if . == null then null
            else {host: ([capture("^https://(?<h>[^/?#]+)").h][0]), version_url: ., commit: null} end)
      }
  ' --arg repo "$1" --argjson st "$st" --argjson train "$train" --argjson busy "$busy" --slurpfile check <(printf '%s\n' "$check") \
    --argjson settings "$settings" --argjson next "$next" --argjson lanes "$lanes" ||
    die "couldn't put together the map of $1 from its train state in $d."
}
