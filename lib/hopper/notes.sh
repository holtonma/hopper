# shellcheck shell=bash disable=SC2016 # jq programs are single-quoted on purpose
# Sourced by cmd_desk.sh. Short notes that a session leaves for the next one: desk note and train note.

NOTE_MAX=500        # characters in a note
NOTE_LAST=999999999 # the highest number of a note, as --done takes 9 digits

# notes.json: {next, notes: [{n, at, text}]}. A number is never used again, so dropping one late
# can't drop another note.

# The notes file as JSON, an empty one when there is none yet, or 1 when it is damaged: also when two
# notes have the same number, or the next number is already in use.
notes_read() { # FILE
  local f="$1"
  if [ ! -e "$f" ]; then
    printf '{"next":1,"notes":[]}\n'
    return 0
  fi
  jq -cse --argjson last "$NOTE_LAST" '
    def whole($max): type == "number" and . == floor and . >= 1 and . <= $max;
    select(length == 1) | .[0]
    | select(type == "object" and (.next | whole($last + 1)) and (.notes | type) == "array")
    | select(all(.notes[]; type == "object" and (.n | whole($last)) and (.at | type) == "string"
                           and (.text | type) == "string"))
    | select(([.notes[].n] | length == (unique | length)) and (.next as $next | all(.notes[]; .n < $next)))' "$f" 2>/dev/null
}

# Add a note (one text), or drop one (--done N), in DIR/notes.json.
notes_edit() { # DIR WHAT COMMAND HOW-TO-LIST ARGS...
  local dir="$1" what="$2" command="$3" list="$4"
  shift 4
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
        [ $# -eq 1 ] && [ "$have" = false ] || usage_error "$what takes one text; put it in quotes."
        text="$1"
        have=true
        shift
        ;;
      -*) usage_error "unknown option for $what: $1 (put -- before a text that starts with -)" ;;
      *)
        [ "$have" = false ] || usage_error "$what takes one text; put it in quotes."
        text="$1"
        have=true
        shift
        ;;
    esac
  done
  if [ -n "$done_n" ]; then
    [ "$have" = false ] || usage_error "--done goes without a text."
  else
    [ "$have" = true ] || usage_error "usage: $command \"TEXT\" | --done N"
    text="$(jq -rn --arg t "$text" '$t | gsub("\\p{Cc}+"; " ") | sub("^ +"; "") | sub(" +$"; "")')"
    [ -n "$text" ] || usage_error "the note is empty."
    jq -en --arg t "$text" --argjson max "$NOTE_MAX" '$t | length <= $max' >/dev/null ||
      usage_error "a note has at most $NOTE_MAX characters; make it shorter."
  fi

  local f notes new n
  f="$dir/notes.json"
  mkdir -p "$dir" || die "can't create $dir"
  NOTES_LOCK="$dir/.lock"
  trap 'lock_drop "$NOTES_LOCK"' EXIT
  trap 'lock_drop "$NOTES_LOCK"; exit 130' INT
  trap 'lock_drop "$NOTES_LOCK"; exit 143' TERM
  lock_take "$NOTES_LOCK" 50 || die "couldn't lock the notes in $dir; try again."
  notes="$(notes_read "$f")" || die "the notes in $f are damaged; fix the file or move it away."
  if [ -n "$done_n" ]; then
    jq -e --argjson n "$done_n" 'any(.notes[]; .n == $n)' >/dev/null <<<"$notes" ||
      nothing "there is no open note $done_n; $list."
    new="$(jq -c --argjson n "$done_n" '.notes |= map(select(.n != $n))' <<<"$notes")"
  else
    n="$(jq -r '.next | floor' <<<"$notes")"
    [ "$n" -le "$NOTE_LAST" ] || die "the notes in $f have used every number; move the file away to start again."
    new="$(jq -c --arg t "$text" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
      .notes += [{n: .next, at: $at, text: $t}] | .next += 1' <<<"$notes")"
  fi
  { [ -n "$new" ] && publish "$f" <<<"$new"; } || die "can't write $f"
  if [ -n "$done_n" ]; then say "dropped note $done_n"; else say "note $n: $text"; fi
}
