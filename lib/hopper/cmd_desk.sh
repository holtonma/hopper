# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by bin/hopper. hopper desk: what the owner's desk needs to start from nothing, after a
# /clear or a restart. `desk brief` puts together where everything stands, on every configured
# machine, and changes nothing. `desk note` and `desk cursor` keep what only the desk knows: its
# notes, and how far in the events log it got. See "The owner's desk" in docs/conductor.md.

DESK_RECENT=3            # trains listed under recent
DESK_NOTE_MAX=500        # characters in a note
DESK_NOTE_LAST=999999999 # the highest number of a note, as --done takes 9 digits
DESK_REVIEWS=50          # rex-pair's newest reviews that are searched; more take too long to ask for
DESK_WAIT_DEFAULT=30     # seconds for another machine's answer
DESK_REX_WAIT_DEFAULT=10 # seconds for each question to rex or rex-pair
# What another machine runs. Its login shell may not be a POSIX one, and a shell that ssh starts
# often has a short PATH.
DESK_REMOTE='sh -c '\''PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$PATH" exec hopper desk machine --json'\'

desk_dir() { printf '%s/hopper/desk' "${XDG_STATE_HOME:-$HOME/.local/state}"; }

cmd_desk() {
  local sub="${1:-}"
  [ $# -eq 0 ] || shift
  command -v jq >/dev/null 2>&1 || die "jq is needed (brew install jq, or apt install jq)."
  case "$sub" in
    brief) cmd_desk_brief "$@" ;;
    note) cmd_desk_note "$@" ;;
    cursor) cmd_desk_cursor "$@" ;;
    machine) # for desk brief on another machine; not in --help
      [ "$*" = --json ] || usage_error "usage: hopper desk machine --json"
      desk_check_rex_wait die # a 2 would tell the other machine that this hopper has no desk command
      desk_tmp
      desk_machine_json || die "couldn't put together the state of this machine; check $(trains_dir) and $(lanes_dir)."
      ;;
    '' | --help | -h) cmd_help desk ;;
    *) usage_error "unknown desk command: $sub (see hopper desk --help)" ;;
  esac
}

# ---- notes -----------------------------------------------------------------------------
# notes.json: {next, notes: [{n, at, text}]}. A number is never used again, so dropping one late
# can't drop another note.

desk_notes_file() { printf '%s/notes.json' "$(desk_dir)"; }

# The notes file as JSON, an empty one when there is none yet, or 1 when it is damaged: also when two
# notes have the same number, or the next number is already in use.
desk_notes_read() {
  local f
  f="$(desk_notes_file)"
  if [ ! -e "$f" ]; then
    printf '{"next":1,"notes":[]}\n'
    return 0
  fi
  jq -cse --argjson last "$DESK_NOTE_LAST" '
    def whole($max): type == "number" and . == floor and . >= 1 and . <= $max;
    select(length == 1) | .[0]
    | select(type == "object" and (.next | whole($last + 1)) and (.notes | type) == "array")
    | select(all(.notes[]; type == "object" and (.n | whole($last)) and (.at | type) == "string"
                           and (.text | type) == "string"))
    | select(([.notes[].n] | length == (unique | length)) and (.next as $next | all(.notes[]; .n < $next)))' "$f" 2>/dev/null
}

cmd_desk_note() {
  local done_n="" text="" have=false
  while [ $# -gt 0 ]; do
    case "$1" in
      --done)
        [ $# -ge 2 ] || usage_error "--done needs the number of a note."
        [[ "$2" =~ ^[1-9][0-9]{0,8}$ ]] || usage_error "--done takes the number of a note: $2"
        done_n="$2"
        shift 2
        ;;
      --)
        shift
        [ $# -eq 1 ] && [ "$have" = false ] || usage_error "desk note takes one text; put it in quotes."
        text="$1"
        have=true
        shift
        ;;
      -*) usage_error "unknown option for desk note: $1 (put -- before a text that starts with -)" ;;
      *)
        [ "$have" = false ] || usage_error "desk note takes one text; put it in quotes."
        text="$1"
        have=true
        shift
        ;;
    esac
  done
  if [ -n "$done_n" ]; then
    [ "$have" = false ] || usage_error "--done goes without a text."
  else
    [ "$have" = true ] || usage_error 'usage: hopper desk note "TEXT" | --done N'
    text="$(jq -rn --arg t "$text" '$t | gsub("\\p{Cc}+"; " ") | sub("^ +"; "") | sub(" +$"; "")')"
    [ -n "$text" ] || usage_error "the note is empty."
    jq -en --arg t "$text" --argjson max "$DESK_NOTE_MAX" '$t | length <= $max' >/dev/null ||
      usage_error "a note has at most $DESK_NOTE_MAX characters; make it shorter."
  fi

  local f notes new n
  f="$(desk_notes_file)"
  mkdir -p "$(desk_dir)" || die "can't create $(desk_dir)"
  DESK_LOCK="$(desk_dir)/.lock"
  trap 'lock_drop "$DESK_LOCK"' EXIT
  trap 'lock_drop "$DESK_LOCK"; exit 130' INT
  trap 'lock_drop "$DESK_LOCK"; exit 143' TERM
  lock_take "$DESK_LOCK" 50 || die "couldn't lock the notes in $(desk_dir); try again."
  notes="$(desk_notes_read)" || die "the notes in $f are damaged; fix the file or move it away."
  if [ -n "$done_n" ]; then
    jq -e --argjson n "$done_n" 'any(.notes[]; .n == $n)' >/dev/null <<<"$notes" ||
      nothing "there is no open note $done_n; hopper desk brief lists them."
    new="$(jq -c --argjson n "$done_n" '.notes |= map(select(.n != $n))' <<<"$notes")"
  else
    n="$(jq -r '.next | floor' <<<"$notes")"
    [ "$n" -le "$DESK_NOTE_LAST" ] || die "the notes in $f have used every number; move the file away to start again."
    new="$(jq -c --arg t "$text" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
      .notes += [{n: .next, at: $at, text: $t}] | .next += 1' <<<"$notes")"
  fi
  { [ -n "$new" ] && publish "$f" <<<"$new"; } || die "can't write $f"
  if [ -n "$done_n" ]; then say "dropped note $done_n"; else say "note $n: $text"; fi
}

# ---- the cursor ------------------------------------------------------------------------

desk_cursor_file() { printf '%s/cursor' "$(desk_dir)"; }

desk_is_cursor() { [[ "$1" =~ ^(0|[1-9][0-9]{0,17})$ ]]; } # N

# The saved cursor. 1: none is saved. 2: the file is damaged.
desk_cursor_read() {
  local f n
  f="$(desk_cursor_file)"
  [ -e "$f" ] || return 1
  n="$(cat "$f" 2>/dev/null)" || return 2
  desk_is_cursor "$n" || return 2
  printf '%s' "$n"
}

# The end of the events log, from the only code that opens it.
desk_log_end() {
  local CLI="" end
  cli_ready && end="$("$CLI" events --end </dev/null)" && desk_is_cursor "$end" || return 1
  printf '%s' "$end"
}

cmd_desk_cursor() {
  local n rc=0 end
  [ $# -le 1 ] || usage_error "usage: hopper desk cursor [N]"
  if [ $# -eq 0 ]; then
    n="$(desk_cursor_read)" || rc=$?
    case "$rc" in
      0) say "$n" ;;
      1) nothing "no cursor is saved yet; hopper desk brief says where to go on from." ;;
      *) die "the cursor in $(desk_cursor_file) is damaged; save one with hopper desk cursor N." ;;
    esac
    return 0
  fi
  desk_is_cursor "$1" || usage_error "desk cursor takes the end that hopper events printed, a number: $1"
  end="$(desk_log_end)" || die "can't read the end of the events log (see above), so the cursor wasn't saved."
  [ "$1" -le "$end" ] || die "the events log ends at $end, so a cursor of $1 would hide events; save $end or less."
  mkdir -p "$(desk_dir)" || die "can't create $(desk_dir)"
  publish "$(desk_cursor_file)" <<<"$1" || die "can't write $(desk_cursor_file)"
  say "saved: go on from event $1"
}

# {saved, end, from}, and error when the log's end or the saved cursor can't be read. With a damaged
# cursor the desk starts at the log's beginning: it may repeat a push, but never lose one.
desk_cursor_json() {
  local saved end err="" rc=0 damaged=""
  saved="$(desk_cursor_read)" || rc=$?
  [ "$rc" -eq 0 ] || saved=null
  [ "$rc" -ne 2 ] || damaged="the saved cursor in $(desk_cursor_file) is damaged, so go on from event 0, the log's beginning, and save a new one with hopper desk cursor N."
  end="$(desk_log_end 2>/dev/null)" || {
    end=null
    err="can't read the events log; run hopper events --end on that machine to see why."
  }
  [ -z "$damaged" ] || err="$damaged${err:+ Also: $err}"
  jq -cn --argjson saved "$saved" --argjson end "$end" --arg err "$err" --arg damaged "$damaged" '
    {saved: $saved, end: $end,
     from: (if $damaged != "" then 0 elif $end == null then $saved elif $saved == null or $saved > $end then $end else $saved end)}
    + (if $err == "" then {} else {error: $err} end)'
}

# ---- this machine ----------------------------------------------------------------------

# One enabled repo: its status, and its last trains that aren't open, newest first. Or {repo, error}.
desk_train_json() { # owner/repo
  local st id one recent="[]"
  if ! st="$(repo_status_json "$1" 2>/dev/null)" || [ -z "$st" ]; then
    jq -cn --arg r "$1" '{repo: $r, error: "its train state on this machine can'\''t be read."}'
    return 0
  fi
  for id in $(train_ids "$1"); do
    one="$(state_read "$1" "$id" | jq -ce --arg id "$id" 'select(type == "object" and .status != "open")
      | {id: $id, status, when: (.shipped_at // .merged_at // .updated), cars: [(.cars // [])[].number],
         merge_only: (.settings.deploy.none? == true), notify: (.settings.notify.push? != false)}' 2>/dev/null)" || continue
    recent="$(jq -c --argjson x "$one" --argjson n "$DESK_RECENT" '[$x] + . | .[:$n]' <<<"$recent")"
  done
  jq -c --argjson recent "$recent" '. + {recent: $recent}' <<<"$st"
}

# The claim records of every repo as a JSON list, with the pane that has the item. A record of
# an older hopper has no block, but its lane's name can be one.
desk_lane_records() {
  local f
  for f in "$(lanes_dir)"/*/*/*.json; do
    [ -f "$f" ] || continue
    jq -c 'select(type == "object" and (.claimed_at | type) == "string" and (.lane | type == "string" or . == null))
      | select((.ref | type) == "string" and (.ref | test("^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+#[1-9][0-9]*$")))
      | {repo: (.ref | split("#")[0]), lane, ref, claimed_at,
         block: (if (.block? | type) == "string" then .block
                 elif (.lane // "" | startswith("block:")) then .lane else null end)}' "$f" 2>/dev/null || true
  done | jq -sc 'sort_by(.claimed_at)'
}

# Ends with REFUSE, usage_error or die, unless HOPPER_DESK_REX_WAIT is whole seconds.
desk_check_rex_wait() { # REFUSE
  local wait="${HOPPER_DESK_REX_WAIT:-$DESK_REX_WAIT_DEFAULT}"
  [[ "$wait" =~ ^[1-9][0-9]{0,3}$ ]] || "$1" "HOPPER_DESK_REX_WAIT takes whole seconds: $wait"
}

# End the child PID, whatever it does with a TERM: after a second it gets a KILL.
desk_end() { # PID
  local i
  kill "$1" 2>/dev/null
  for ((i = 0; i < 20; i++)); do
    kill -0 "$1" 2>/dev/null || return 0
    sleep 0.05
  done
  kill -KILL "$1" 2>/dev/null
  return 0
}

# PROGRAM, from PATH, with ARGS; ended when it takes longer than HOPPER_DESK_REX_WAIT seconds, so
# one that hangs can't hold up the brief. Its output goes through files: a process that it leaves
# behind would keep a pipe open, and the reader waiting.
desk_limited() { # PROGRAM ARGS...
  local path pid end out rc=0
  path="$(type -P "$1")" || return 127
  shift
  out="$(mktemp -d "${DESK_TMP:-${TMPDIR:-/tmp}}/hopper-desk.XXXXXX")" || return 1
  "$path" "$@" </dev/null >"$out/stdout" 2>"$out/stderr" &
  pid=$!
  end=$((SECONDS + ${HOPPER_DESK_REX_WAIT:-$DESK_REX_WAIT_DEFAULT}))
  while kill -0 "$pid" 2>/dev/null; do
    if [ "$SECONDS" -ge "$end" ]; then
      desk_end "$pid"
      rc=124
      break
    fi
    sleep 0.05
  done
  if [ "$rc" -eq 0 ]; then wait "$pid" || rc=$?; else wait "$pid" 2>/dev/null; fi
  cat "$out/stdout"
  cat "$out/stderr" >&2
  rm -rf "$out"
  return "$rc"
}

desk_pane_state() { # BLOCK
  local s scr
  # For the functions of hopper wake, which call rex. This runs in a subshell of its own.
  # shellcheck disable=SC2329 # called by wake_capture and wake_program_state
  rex() { desk_limited rex "$@"; }
  if ! wake_capture "$1"; then
    if wake_not_found "$1"; then printf gone; else printf unknown; fi
    return 0
  fi
  s="$(wake_program_state "$1")"
  case "$s" in
    working) printf working ;;
    idle | "done" | error | failed) printf idle ;;
    ?*) printf waiting ;;
    *) # no report: what the screen shows
      scr="$(wake_read_screen <<<"$WAKE_SCREEN" 2>/dev/null)" || scr=""
      s="$(jq -r 'if .auto then "working" elif .prompt then "idle" else "unknown" end' <<<"$scr" 2>/dev/null)" || s=""
      printf '%s' "${s:-unknown}"
      ;;
  esac
}

# {BLOCK: STATE} for the blocks on stdin, or null without rex.
desk_panes_json() {
  local b
  command -v rex >/dev/null 2>&1 || {
    printf 'null\n'
    return 0
  }
  # All at once: each is one short line, which a pipe keeps whole.
  {
    while IFS= read -r b; do
      [ -z "$b" ] || jq -cn --arg b "$b" --arg s "$(desk_pane_state "$b" </dev/null)" '{($b): $s}' &
    done
    wait
  } | jq -sc 'add // {}'
}

# {full, list}: rex-pair's newest reviews, each with the repo its checkout is of, and whether there
# can be older ones that it left out. 1: there is no rex-pair, or it has no answer.
desk_reviews() {
  local out d origins="{}"
  command -v rex-pair >/dev/null 2>&1 || return 1
  # Only the fields used here: a review's messages can be longer than an argument of jq may be.
  out="$(desk_limited rex-pair status --json --limit "$DESK_REVIEWS" 2>/dev/null |
    jq -ce --argjson limit "$DESK_REVIEWS" 'select(type == "array")
    | {full: (length >= $limit),
       list: map(select(type == "object" and (.run | type) == "string" and (.item | type) == "object")
          | {run, repo, reviewer, item: (.item | {kind, n, outcome, verdict, reviewer, started_at})})}' 2>/dev/null)" || return 1
  while IFS= read -r d; do
    [ -n "$d" ] || continue
    origins="$(jq -c --arg d "$d" \
      --arg r "$(lower "$(origin_repo "$(git -C "$d" config --get remote.origin.url 2>/dev/null)")")" \
      '.[$d] = $r' <<<"$origins")"
  done <<<"$(jq -r '[.list[].repo | strings] | unique[]' <<<"$out")"
  jq -c --argjson o "$origins" '.list |= map(.origin = ($o[.repo | strings] // ""))' <<<"$out"
}

# The runs in REVIEWS that are reviews of the item REF, one per line. review_id says what the first
# one and the K-th one are called.
desk_item_runs() { # REVIEWS owner/repo#N
  local repo="${2%#*}" n="${2##*#}" first run k
  first="$(review_id "$repo" "$n")" || return 0
  while IFS= read -r run; do
    if [ "$run" != "$first" ]; then
      k="${run##*-}"
      [[ "$run" == *"-$n-$k" && "$k" =~ ^[1-9][0-9]{0,8}$ ]] || continue
      [ "$run" = "$(review_id "$repo" "$n" "$k" 2>/dev/null)" ] || continue
    fi
    printf '%s\n' "$run"
  done <<<"$(jq -r --arg repo "$(lower "$repo")" '.list[] | select(.origin == $repo) | .run' <<<"$1")"
}

# {review, review_limit}: the newest of REVIEWS that is one of the IDs on stdin, or null. And of REPO:
# two repos can have the same review ID, as a-b/c and a/b-c do. review_limit is there when none was
# found but older ones weren't searched.
desk_review() { # REVIEWS owner/repo
  jq -Rsc --argjson all "$1" --arg repo "$(lower "$2")" --argjson limit "$DESK_REVIEWS" '
    (split("\n") | map(select(. != ""))) as $ids
    | [$all.list[] | select(.run as $r | $ids | index([$r]) != null) | select(.origin == $repo)]
    | sort_by(.item.started_at // "") | last
    | if . != null then
        {review: {run, kind: .item.kind, n: .item.n, outcome: .item.outcome, verdict: .item.verdict,
                  reviewer: (.item.reviewer // .reviewer)}}
      else {review: null} + (if $all.full then {review_limit: $limit} else {} end) end'
}

# The state of this machine, from its own files, rex and rex-pair: never from GitHub.
desk_machine_json() {
  local cursor notes trains="[]" reg records reviews=null panes r i n ref one
  # Before everything else: an event from now on is read again later, not lost.
  cursor="$(desk_cursor_json)"
  if notes="$(desk_notes_read)"; then
    notes="$(jq -c '{notes: [.notes[] | {n, at, text}]}' <<<"$notes")"
  else
    notes="$(jq -cn --arg f "$(desk_notes_file)" '{notes: [], notes_error: "the notes in \($f) are damaged; fix the file or move it away."}')"
  fi
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    trains="$(jq -c --argjson x "$(desk_train_json "$r")" '. + [$x]' <<<"$trains")"
  done <<<"$(enabled_repos)"
  reg="$(cmd_wake_list --json | jq -c 'map(select(type == "object" and (.block | type) == "string"))
    | map({block, role, repo: ((.repo | strings) // null), registered: ((.registered | strings) // ""),
           paused_until: (if .paused.sent? == true then null else ((.paused.reset_local? | strings) // null) end)})')"
  [ -n "$reg" ] || reg="[]"
  records="$(desk_lane_records)"
  # Lists go to jq on stdin: the notes or the records can be longer than an argument may be.
  panes="$(printf '%s\n' "$reg" "$records" | jq -rs '.[0] as $reg | .[1] as $rec |
    [$rec[].block // empty, ($reg[] | select(.role == "lane" or .role == "conductor") | .block)] | unique[]' | desk_panes_json)"
  if reviews="$(desk_reviews)"; then
    n="$(jq length <<<"$records")"
    for ((i = 0; i < n; i++)); do
      ref="$(jq -r --argjson i "$i" '.[$i].ref' <<<"$records")"
      one="$(desk_item_runs "$reviews" "$ref" | desk_review "$reviews" "${ref%#*}")"
      [ -n "$one" ] || one='{"review":null}'
      records="$(jq -c --argjson i "$i" --argjson x "$one" '.[$i] += $x' <<<"$records")"
    done
    n="$(jq length <<<"$trains")"
    for ((i = 0; i < n; i++)); do
      r="$(jq -r --argjson i "$i" '.[$i].repo' <<<"$trains")"
      ref="$(jq -r --argjson i "$i" '.[$i].open_train.id // empty' <<<"$trains")"
      [ -z "$ref" ] || ref="$(state_read "$r" "$ref" | jq -r '.review_id // empty')"
      one=""
      [ -z "$ref" ] || one="$(desk_review "$reviews" "$r" <<<"$ref")"
      [ -n "$one" ] || one='{"review":null}'
      trains="$(jq -c --argjson i "$i" --argjson x "$one" '.[$i] += $x' <<<"$trains")"
    done
  else
    reviews=null
  fi
  printf '%s\n' "$cursor" "$notes" "$trains" "$reg" "$records" "$panes" |
    jq -cs --argjson pair "$([ "$reviews" = null ] && echo false || echo true)" '
    . as [$cursor, $notes, $trains, $reg, $rec, $panes] |
    def pane($b): if $panes == null then {}
      else {pane: (if $b == null then null
                   else {block: $b, state: $panes[$b], paused_until: ([$reg[] | select(.block == $b)][0].paused_until)} end)} end;
    def review: if $pair then {review} + (if .review_limit then {review_limit} else {} end) else {} end;
    ($reg | map(select(.role == "lane"))) as $lanes
    | {v: 1, cursor: $cursor} + $notes + {
        trains: ($trains | map(del(.review, .review_limit))),
        lanes: ([$rec[] | .block as $b
                 | {repo, lane, ref, claimed_at, block: $b, registered: ($b != null and any($lanes[]; .block == $b))}
                   + pane($b) + review]
                + [$lanes[] | .block as $b | select(any($rec[]; .block == $b) | not)
                   | {repo, lane: null, ref: null, claimed_at: null, block: $b, registered: true} + pane($b) + ({} | review)]),
        conductors: [$trains[] | .repo as $r
          | ([$reg[] | select(.role == "conductor" and ((.repo // "") | ascii_downcase) == $r)]
             | sort_by([($panes == null or $panes[.block] != "gone"), .registered]) | last) as $c
          | {repo: $r, registered: ($c != null), train: (.open_train.id // null), phase: (.open_train.phase // null)}
            + pane($c.block) + review]
      }'
}

# ---- every machine ---------------------------------------------------------------------

# The machine= lines of the config, one per line; dies on one that can't be an ssh destination.
desk_machines() {
  local f line m
  f="$(config_file)"
  [ -f "$f" ] || return 0
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in machine=*) m="${line#machine=}" ;; *) continue ;; esac
    m="${m%%[[:space:]]*}" # a host has no spaces: what follows is a comment
    case "$m" in
      '' | -* | @* | *[!A-Za-z0-9._@-]*) die "machine= in $f takes an ssh host, like mini or me@mini: $m" ;;
    esac
    printf '%s\n' "$m"
  done <"$f" | awk '!seen[$0]++'
  return "${PIPESTATUS[0]}"
}

# Every field that the brief uses, in every element: what another machine answers is data.
DESK_CHECK_JQ='
  def s: type == "string";
  def sn: . == null or type == "string";
  def n: type == "number";
  def nn: . == null or type == "number";
  def b: type == "boolean";
  def o(f): type == "object" and f;
  def on(f): . == null or o(f);
  def list(f): type == "array" and all(.[]; f);
  def review: on((.run | s) and (.kind | sn) and (.n | nn) and (.outcome | sn) and (.verdict | sn) and (.reviewer | sn));
  def pane: on((.block | s) and (.state | IN("working", "idle", "waiting", "gone", "unknown")) and (.paused_until | sn));
  def limit: (has("review_limit") | not) or (.review_limit | n);
  def train: o((.id | s) and (.status | sn) and (.when | sn) and (.cars | list(n)) and (.merge_only | b) and (.notify | b));
  def ok: o(.v == 1
    and (.cursor | o((.saved | nn) and (.end | nn) and (.from | nn) and (.error | sn)))
    and (.notes_error | sn)
    and (.notes | list(o((.n | n) and (.at | s) and (.text | s))))
    and (.trains | list(o((.repo | s) and (if has("error") then .error | s else
          (.enabled | b) and (.stopped | on(.reason | sn)) and (.window | on((.open | b) and (.reason | sn)))
          and (.ready | nn) and (.today | nn) and (.budget | nn)
          and (.open_train | on((.id | s) and (.phase | sn) and (.hold | . == null or b)))
          and (.recent | list(train)) end))))
    and (.lanes | list(o((.repo | sn) and (.lane | sn) and (.ref | sn) and (.claimed_at | sn) and (.block | sn) and (.registered | b)
          and (.pane | pane) and (.review | review) and limit)))
    and (.conductors | list(o((.repo | s) and (.registered | b) and (.train | sn) and (.phase | sn)
          and (.pane | pane) and (.review | review) and limit))));
'

# One machine of the brief, from its answer in FILE, or with ERROR.
desk_machine_entry() { # NAME LOCAL FILE ERROR
  local doc="" err="$4"
  if [ -z "$err" ]; then
    doc="$(jq -cse "$DESK_CHECK_JQ"'select(length == 1) | .[0] | select(try ok catch false)' "$3" 2>/dev/null)" || doc=""
    err="its answer isn't one this hopper can read; update hopper on both machines."
  fi
  if [ -n "$doc" ]; then
    jq -c --arg name "$1" --argjson local "$2" '{name: $name, local: $local, error: null} + del(.v, .name, .local)' <<<"$doc"
  else
    jq -cn --arg name "$1" --argjson local "$2" --arg e "$err" \
      '{name: $name, local: $local, error: $e}'
  fi
}

# Why the ssh to HOST ended with RC, in one sentence.
desk_ssh_error() { # HOST RC STDERR-FILE
  local last
  last="$(event_text "$(grep -v '^[[:space:]]*$' "$3" 2>/dev/null | tail -n 1)")"
  case "$2" in
    255) printf "can't be reached with ssh: %s" "${last:-no message}" ;;
    126 | 127) printf 'hopper is not on PATH there; install it, or link it into ~/.local/bin.' ;;
    2) printf 'its hopper has no desk command yet; update hopper there.' ;;
    *) printf 'hopper there failed: %s' "${last:-exit $2}" ;;
  esac
}

# The items' nodes (stdin) whose comments can be trusted, as {id, comments}. One bad comment drops all
# of its item's, since the newest one says whether a train sent the item back.
desk_good_nodes() {
  jq -ce '
    def text: type == "string" or . == null;
    def ok: type == "object" and (.id | type) == "string"
      and (.comments | type) == "object" and (.comments.nodes | type) == "array"
      and all(.comments.nodes[]; . == null or (type == "object" and (.body | text) and (.createdAt | text)));
    [.[] | select(ok) | {id, comments: {nodes: .comments.nodes}}]'
}

# The board's part of the brief: one line for each repo, then {in_progress, next_error}. ENABLED-JSON
# lists the repos with trains on some machine. Dies like load_project when the board can't be read.
desk_board_json() { # ENABLED-JSON
  local repos r next ids='[]' one info why="" next_error=""
  need_basics
  load_project
  repos="$(pj '
    [.items[] | select(.archived | not) | select(isdone | not) | .repo] + $on
    | reduce .[] as $r ({}; .[$r | ascii_downcase] //= $r) | to_entries | sort_by(.key)[].value' -r --argjson on "$1")" || exit
  # The comments say which items a train sent back, and lanes take those first. All repos at once.
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    one="$(lane_candidate_ids "$r")" || exit
    ids="$(printf '%s\n' "$ids" "$one" | jq -sc add)" || exit
  done <<<"$repos"
  # lane next passes over an item that GitHub leaves out of its answer; here that is said as well.
  if info="$(lane_item_info "$ids" "the board" 2>"$DESK_TMP/items.err")"; then
    info="$(desk_good_nodes <<<"$info")" || info="[]"
    printf '%s\n' "$ids" "$info" | jq -se '.[0] - [.[1][].id] == []' >/dev/null ||
      why="GitHub's answer leaves out some items' comments; try again in a few minutes."
  else
    info="[]"
    why="$(tail -n 1 "$DESK_TMP/items.err")"
    case "$why" in
      'hopper: '*) why="${why#hopper: }" ;;
      *) why="the items' comments can't be read; check gh auth status and try again." ;;
    esac
  fi
  [ -z "$why" ] ||
    next_error="the order under Next may be wrong, as an item that a train sent back comes first: $why"
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    next="$(lane_order "$r" "$info" | jq -c --argjson n "$MAP_NEXT_MAX" '[.[:$n][] | {ref, title, why, url}]')" &&
      [ -n "$next" ] || die "couldn't order the items of $r."
    pj '
      [.items[] | select(.archived | not) | select(isdone | not)
       | select((.repo | ascii_downcase) == ($repo | ascii_downcase))] as $a
      | {repo: $repo, next: $next,
          needs_you: [$a[] | select(statusname == "needs you") | {ref, title, url}],
          waiting: [$a[] | select(statusname == "waiting") | {ref, title, for: waiting_for, url}],
          in_review: ([$a[] | select(statusname == "in review")] | length)}
      ' --arg repo "$r" --argjson next "$next" || exit
  done <<<"$repos"
  pj '{in_progress: [.items[] | select(.archived | not) | select(statusname == "in progress") | .ref | ascii_downcase],
       next_error: (if $e == "" then null else $e end)}' --arg e "$next_error"
}

DESK_TMP=""
DESK_PIDS=()
desk_cleanup() {
  local p
  for p in ${DESK_PIDS[@]+"${DESK_PIDS[@]}"}; do kill "$p" 2>/dev/null; done
  [ -z "$DESK_TMP" ] || rm -rf "$DESK_TMP"
}

# A temp folder in DESK_TMP, removed when hopper ends.
desk_tmp() {
  trap 'desk_cleanup' EXIT
  trap 'desk_cleanup; exit 130' INT
  trap 'desk_cleanup; exit 143' TERM
  DESK_TMP="$(mktemp -d "${TMPDIR:-/tmp}/hopper-desk.XXXXXX")" || die "can't make a temp folder."
}

cmd_desk_brief() {
  local json=false hosts wait at names=() i rc end err
  [ $# -eq 0 ] || { [ $# -eq 1 ] && [ "$1" = --json ]; } || usage_error "usage: hopper desk brief [--json]"
  [ $# -eq 0 ] || json=true
  wait="${HOPPER_DESK_WAIT:-$DESK_WAIT_DEFAULT}"
  [[ "$wait" =~ ^[1-9][0-9]{0,3}$ ]] || usage_error "HOPPER_DESK_WAIT takes whole seconds: $wait"
  desk_check_rex_wait usage_error
  hosts="$(desk_machines)" || exit
  at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  desk_tmp

  while IFS= read -r i; do
    [ -n "$i" ] || continue
    names+=("$i")
    ssh -o BatchMode=yes -o ConnectTimeout=5 -o ServerAliveInterval=5 -o ServerAliveCountMax=2 \
      -- "$i" "$DESK_REMOTE" </dev/null >"$DESK_TMP/${#names[@]}.out" 2>"$DESK_TMP/${#names[@]}.err" &
    DESK_PIDS+=("$!")
  done <<<"$hosts"
  end=$((SECONDS + wait))

  err=""
  (desk_machine_json) >"$DESK_TMP/0.out" || err="its state can't be read; check $(trains_dir) and $(lanes_dir)."
  # Into a file, one after the other: they can be longer than an argument may be.
  desk_machine_entry "$(uname -n | cut -d . -f 1)" true "$DESK_TMP/0.out" "$err" >"$DESK_TMP/machines" ||
    die "couldn't put the brief together."
  for ((i = 0; i < ${#names[@]}; i++)); do
    rc=0
    err=""
    while kill -0 "${DESK_PIDS[i]}" 2>/dev/null && [ "$SECONDS" -lt "$end" ]; do sleep 0.1; done
    if kill -0 "${DESK_PIDS[i]}" 2>/dev/null; then
      desk_end "${DESK_PIDS[i]}"
      err="it didn't answer within $wait seconds."
    fi
    wait "${DESK_PIDS[i]}" 2>/dev/null || rc=$?
    [ -n "$err" ] || [ "$rc" -eq 0 ] || err="$(desk_ssh_error "${names[i]}" "$rc" "$DESK_TMP/$((i + 1)).err")"
    desk_machine_entry "${names[i]}" false "$DESK_TMP/$((i + 1)).out" "$err" >>"$DESK_TMP/machines" ||
      die "couldn't put the brief together."
  done
  DESK_PIDS=()

  # In a subshell, since load_project dies; without the board the rest still counts.
  err=""
  jq -cs '[.[] | .trains[]?.repo]' "$DESK_TMP/machines" >"$DESK_TMP/enabled" || die "couldn't put the brief together."
  if (desk_board_json "$(cat "$DESK_TMP/enabled")") >"$DESK_TMP/board" 2>"$DESK_TMP/board.err"; then
    cat "$DESK_TMP/board.err" >&2
  else
    : >"$DESK_TMP/board"
    err="$(tail -n 1 "$DESK_TMP/board.err")"
    err="${err#hopper: }"
    [ -n "$err" ] || err="can't read the board. Check: hopper doctor"
  fi
  # From files: a board can be longer than an argument may be.
  jq -n --arg t "$at" --arg err "$err" --slurpfile board "$DESK_TMP/board" --slurpfile machines "$DESK_TMP/machines" '
    # A record can outlive its claim, so only the board says what a lane still has. A lane pane
    # whose record is stale is still a lane.
    def current($doing): .lanes as $l
      | [$l[] | select(.ref == null or (.ref | ascii_downcase | IN($doing[])))] as $kept
      | .lanes = $kept + ([$l[] | select(.ref != null and (.ref | ascii_downcase | IN($doing[]) | not) and .registered)
            | .block as $b | select(any($kept[]; .block == $b) | not)
            | .ref = null | .claimed_at = null | del(.review_limit) | if has("review") then .review = null else . end]
          | unique_by(.block));
    {v: 1, generated_at: $t, board: (if $err != "" then {error: $err} else null end),
     machines: ($machines | if $err != "" then . else map(if .error then . else current($board[-1].in_progress) end) end),
     next_error: $board[-1].next_error, repos: $board[:-1]}' >"$DESK_TMP/brief" || die "couldn't put the brief together."
  if [ "$json" = true ]; then cat "$DESK_TMP/brief"; else desk_text <"$DESK_TMP/brief"; fi
}

# The brief (stdin) as text.
desk_text() {
  jq -r '
    def or_none: if length == 0 then ["    none"] else . end;
    def pane: if has("pane") | not then ""
      elif .pane == null then ", no pane known"
      else ", pane \(.pane.state)" + (if .pane.paused_until then " (usage limit until \(.pane.paused_until))" else "" end) end;
    def review: if .review == null then (if .review_limit then ", no review among the newest \(.review_limit)" else "" end)
      else .review | ", \(if .kind == "audit" then "audit" else "review round" end) \(.n // "?") "
        + (.verdict // .outcome // "?") + (if .reviewer then " (\(.reviewer))" else "" end) end;
    # The desk pushes a failed revert from this alone: what it means, and whether to push at all.
    def result: if .merge_only and .status == "shipped" then "merged" else .status // "?" end
      + (if .status == "revert-failed" then (if .merge_only then " (merge-only)" else "" end)
          + (if .notify then "" else " (pushes off)" end) else "" end);
    def train: "    \(.repo): " + (if .error then .error else
        (if .stopped then "STOPPED (\(.stopped.reason // "no reason given"))" else "running" end)
        + (if .window then ", window \(if .window.open then "open" else "closed" end)" else "" end)
        + (if .ready != null then ", \(.ready) ready" else "" end)
        + (if .open_train then ", train \(.open_train.id) at \(.open_train.phase // "?")"
            + (if .open_train.hold then ": don'\''t merge by hand now" else "" end) else ", no open train" end)
        + (if .today != null then ", \(.today)/\(.budget) today" else "" end)
        + (if (.recent | length) > 0 then "\n      last: "
            + ([.recent[] | "\(.id) \(result)\(if .when then " \(.when)" else "" end)"] | join(", ")) else "" end) end);
    def lane: "    \(.lane // .block // "a lane")\(if .repo then " (\(.repo))" else "" end): \(.ref // "no item")\(review)\(pane)";
    def conductor: "    \(.repo): " + (if .registered then "" else "no conductor registered, " end)
      + (if .train then "train \(.train) at \(.phase // "?")" else "no open train" end) + review
      + (if .registered then pane else "" end);
    def items($head; f): if length == 0 then empty else "  \($head)", (.[] | "    \(f)") end;
    walk(if type == "string" then gsub("\\p{Cc}"; " ") else . end)
    | .generated_at as $at
    | (.machines[]
       | "\(.name)\(if .local then " (this machine)" else "" end)" + (if .error then ": \(.error)" else "" end),
         (select(.error == null)
          | "  Trains", ([.trains[] | train] | or_none[]),
            "  Lanes", ([.lanes[] | lane] | or_none[]),
            "  Conductors", ([.conductors[] | conductor] | or_none[]),
            (if .notes_error then "  Notes", "    \(.notes_error)"
             else .notes | items("Notes"; "\(.n). \(.text) (\(.at))") end),
            (if .cursor.error then "  Events: \(.cursor.error)"
             elif .local then empty else "  Events: at \(.cursor.from) of \(.cursor.end)" end)),
         ""),
      (if .board then "The board: \(.board.error)", "" else empty end),
      (if .next_error then "The board: \(.next_error)", "" else empty end),
      (.repos[]
       | "\(.repo): \(.needs_you | length) need you, \(.waiting | length) waiting, \(.in_review) in review",
         (.needs_you | items("Needs you"; "\(.ref)  \(.title)  \(.url)")),
         (.next | items("Next"; "\(.ref)  \(.title)  (\(.why))")),
         (.waiting | items("Waiting"; "\(.ref)  \(.title)  (for \(.for | join(", ")))")),
         ""),
      (.machines[0] | if .error or .cursor.from == null then "Where to go on in the events log isn'\''t known."
        else "Go on from event \(.cursor.from). This brief is from \($at)." end)'
}
