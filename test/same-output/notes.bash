# shellcheck shell=bash
# The cases that desk note and train note share. NOTES is the folder of their notes.json, and note runs the
# command. Sourced by them, inside scripts/same-output.

note_arguments() {
  note
  note ''
  note ' '
  note $' \n\t '
  note two texts
  note --done
  note --done 0
  note --done 01
  note --done 1x
  note --done 1234567890
  note --done 1
  note --done 1 text
  note text --done 1
  note --done 1 --done 2
  note -x
  note --nope text
  note --
  note -- a b
  note a -- b
  note -- --done
  note -- -h
  note 'see hopper desk --help for it'
  note text -h
}

note_texts() {
  note 'ship #5 before #6'
  note $'  two\nlines\r\tand\e[31m color \x7f '
  note $'a \n b'
  note $'\u00a0kept\u00a0 é “quotes” \\ "x"'
  note $'broken \xff bytes \xe2\x82 here'
  note "$(printf 'é%.0s' {1..500})"
  note "$(printf 'x%.0s' {1..501})"
  note "  $(printf 'x%.0s' {1..500})  "
}

note_numbers() {
  note one
  note two
  note --done 2
  note three
  note --done 2
  note --done 1
  note --done 3
  note four
  printf '{"notes":[],"next":999999999,"more":{"a":1}}\n' >"$NOTES/notes.json"
  note last
  note more
  note --done 999999999
  note more
  printf '{"next":3,"notes":[{"n":1.0,"at":"T","text":"a","more":[1]},{"text":"b","at":"T","n":2}]}' >"$NOTES/notes.json"
  note three
  note --done 1
}

note_damaged() {
  local bad a='"at":"x","text":"a"'
  mkdir -p "$NOTES"
  for bad in '' nope '[]' 'null' '{}' '{"next":1}' '{"next":"1","notes":[]}' '{"next":1,"notes":{}}' '{"next":0,"notes":[]}' '{"next":2.5,"notes":[]}' \
    '{"next":1000000001,"notes":[]}' '{"next":2,"notes":[7]}' '{"next":2,"notes":[{"n":"1"}]}' "{\"next\":2,\"notes\":[{$a}]}" \
    '{"next":2,"notes":[{"n":1,"at":1,"text":"a"}]}' '{"next":2,"notes":[{"n":1,"at":"x"}]}' "{\"next\":1,\"notes\":[{\"n\":1,$a}]}" \
    "{\"next\":2,\"notes\":[{\"n\":1,$a},{\"n\":1,$a}]}" "{\"next\":3,\"notes\":[{\"n\":1,$a},{\"n\":1.5,$a}]}" \
    "{\"next\":2,\"notes\":[{\"n\":-1,$a}]}" '{"next":1,"notes":[]} {"next":1,"notes":[]}' '{"next":1,"notes":[]} x'; do
    printf '%s\n' "$bad" >"$NOTES/notes.json"
    note more
    note --done 1
    cp "$NOTES/notes.json" "notes.$((++STEP))"
  done
}
STEP=0

note_folder() {
  mkdir -p "$NOTES/notes.json"
  note text
  rmdir "$NOTES/notes.json"
  # The lock of one that died is taken over.
  mkdir -p "$NOTES/.lock"
  : >"$NOTES/.lock/pid.99999999"
  note text
  chmod 500 "$NOTES"
  note more
}
