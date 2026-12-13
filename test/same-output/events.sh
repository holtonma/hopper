# shellcheck shell=bash
# hopper events and the commands that write to its log, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND=events

log() { # LINES...: the log, as it is
  mkdir -p "$XDG_STATE_HOME/hopper"
  printf '%s\n' "$@" >>"$XDG_STATE_HOME/hopper/events.jsonl"
}
good_log() {
  log '{"time":"T1","kind":"shipped","repo":"o/app","ref":"o/app#900","text":"train 1 shipped","train":"20261210-1","notify":true}' \
    '{"time":"T2","kind":"parked","repo":"O/Web","ref":"o/web#3","text":"needs a key","train":null}' \
    '{"time":"T3","kind":"stopped","repo":null,"ref":null,"text":"all stopped","train":null}' \
    '{"time":"T4","kind":"queued","repo":"o/app","ref":null,"text":"a <b> & \"c\" \\ é","train":null,"notify":false}'
}
BOARD='[{"id": "I1", "ref": "O/App#1", "priority": "P1", "queue": 1},
  {"id": "I2", "ref": "o/app#2", "priority": "P2"}, {"id": "I3", "ref": "o/app#3", "priority": "P3"}]'
board() {
  write_config owner=o project=1
  use_mock_gh
  with_project "$BOARD"
}

case_no_log() {
  hopper_run events --end
  hopper_run events
  hopper_run events --json
  hopper_run events --since 5 --json
  hopper_run events --desk-alive
}

case_reading() {
  good_log
  hopper_run events --end
  hopper_run events
  hopper_run events --json
  local n
  for n in 0 1 3 4 5 99999999999; do
    hopper_run events --since "$n"
    hopper_run events --since "$n" --json
  done
}

case_filters() {
  good_log
  log '{"time":"T5","text":"no kind and no repo"}' '{"time":"T6","kind":false,"repo":false,"ref":false,"text":null}'
  hopper_run events --repo o/app --json
  hopper_run events --repo O/WEB
  hopper_run events --repo o/none --json
  hopper_run events --kind shipped
  hopper_run events --kind shipped,queued --repo o/app --json
  hopper_run events --kind ''
  hopper_run events --kind ,
  hopper_run events --kind shipped, --json
  hopper_run events --kind nope
  hopper_run events --kind shipped --kind parked --since 1
}

case_usage_errors() {
  good_log
  hopper_run events --since
  hopper_run events --since x
  hopper_run events --since -1
  hopper_run events --since ''
  hopper_run events --wait
  hopper_run events --wait 1.5
  hopper_run events --repo
  hopper_run events --repo app
  hopper_run events --repo a/b/c
  hopper_run events --repo /b
  hopper_run events --repo a/
  hopper_run events --repo 'a/b c'
  hopper_run events --kind
  hopper_run events --as
  hopper_run events --as me
  hopper_run events --nope
  hopper_run events append
  hopper_run events-append a b c d e f
  hopper_run events ''
  hopper_run events --end --json
  hopper_run events --json --end
  hopper_run events --since 2 --end
  hopper_run events --desk-alive --json
  hopper_run events --since x --nope
  hopper_run events --help
  hopper_run events --json -h
}

case_damaged() {
  good_log
  log 'not json' '' '[1,2]' '"text"' 'null' '{"kind":"a"} junk' 'junk {"kind":"b"}' '{"kind":"c"}{"kind":"d"}' \
    '{"kind":"open' '{"kind":"e","repo":5}' '{"kind":"f","text":{"b":[1,null,true]},"time":7,"repo":["x"],"ref":{}}' \
    '{"kind":"g",}' '{"kind" "h"}' "{'kind':'i'}" '   {  "kind" : "j" , "x" : [ ] , "y" : { } }  ' \
    '{"kind":"k","repo":5}{"kind":"l","repo":"o/app"}' '{"kind":"m","repo":[]}{"kind":"n","repo":"o/app"} junk'
  hopper_run events --end
  hopper_run events
  hopper_run events --json
  hopper_run events --json --repo o/app
  hopper_run events --json --kind a,b,c,d,e,f,g,h,i,j
  hopper_run events --json --since 18
}

case_object_over_two_lines() {
  log '{"kind":' '"split"}' '{"kind":"b"}'
  hopper_run events --json
  hopper_run events --json --since 1
  log 'junk'
  hopper_run events --json
}

case_line_still_being_written() {
  good_log
  printf '{"kind":"half' >>"$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run events --end
  hopper_run events --json
  hopper_run events --since 4
}

case_text_and_keys() {
  log '{"kind":"first","kind":"last","n":-0,"q":1.00,"o":{"a":1,"b":2,"a":3},"repo":"x/y","repo":"o/app"}' \
    '{"kind":"u","text":"é   \u007f \u0001 \u0000 \/ \b\f\n\r\t 😀 <&>","é\"":1}' \
    "$(printf '{"kind":"raw","text":"\302\205 \342\200\250 \177 tab"}')" \
    '{"kind":"proof","pr":34,"run":12345678901234567890,"id":0.5,"neg":-12.250,"url":"https://github.com/o/app/actions/runs/1","deep":[[{"a":[]}]]}'
  hopper_run events
  hopper_run events --json
  hopper_run events --kind last --json
  hopper_run events --kind first --json
  hopper_run events --repo o/app --json
}

case_not_utf8() {
  log "$(printf '{"kind":"x","text":"a\303\342\202z\377 \300\200 \355\240\200 \364\220\200\200 \360\237\230"}')"
  hopper_run events --json
  hopper_run events
}

case_numbers_in_another_notation() {
  log '{"kind":"test","v":1e2,"small":0.0000001,"nested":[0.00000010]}'
  hopper_run events --json
  differs_like stdout '{"end":1,"events":\[{"kind":"test","v":*,"small":1*,"nested":\[1*\]}\]}' \
    '{"end":1,"events":[{"kind":"test","v":1e2,"small":0.0000001,"nested":[0.00000010]}]}' \
    "a number is printed as it was written; jq's notation depends on its version"
}

case_not_a_number() {
  log '{"kind":"a","v":NaN}' '{"kind":"b"}'
  hopper_run events --json
  differs stdout '{"end":2,"events":[{"kind":"a","v":null},{"kind":"b"}]}' '{"end":2,"events":[{"kind":"b"}]}' \
    "NaN isn't JSON, so its line counts as damaged; jq read it as null"
}

case_half_a_surrogate_pair() {
  log '{"kind":"a","text":"\ud83d x"}' '{"kind":"b","text":"\ude00"}' '{"kind":"c","text":"\ud83d"}' '{"kind":"d"}'
  hopper_run events --json
  differs stdout '{"end":4,"events":[{"kind":"b","text":"�"},{"kind":"d"}]}' \
    '{"end":4,"events":[{"kind":"a","text":"� x"},{"kind":"b","text":"�"},{"kind":"c","text":"�"},{"kind":"d"}]}' \
    "half a character is shown as �; jq did that for one half and dropped the event for the other"
}

case_nul_byte() {
  log '{"kind":"a"}'
  printf '{"kind":"b\0c"}\n{"kind":"d"}\n' >>"$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run events --json
  differs stdout '{"end":3,"events":[{"kind":"a"},{"kind":"bc"},{"kind":"d"}]}' \
    '{"end":3,"events":[{"kind":"a"},{"kind":"d"}]}' \
    "a line with a NUL byte counts as damaged; bash dropped the byte and read the rest"
}

case_kind_not_text() {
  log '{"kind":["shipped"]}' '{"kind":0}' '{"kind":{}}' '{"kind":"shipped"}'
  hopper_run events --json
  hopper_run events --kind shipped --json
  differs stdout '{"end":4,"events":[{"kind":["shipped"]},{"kind":"shipped"}]}' \
    '{"end":4,"events":[{"kind":"shipped"}]}' "a kind that is a list isn't the kind in it; hopper writes only text"
}

case_leading_zeros() {
  good_log
  hopper_run events --since 03
  hopper_run events --since 08
  log '{"time":"T5","kind":"k","text":"5"}' '{"time":"T6","kind":"k","text":"6"}' '{"time":"T7","kind":"k","text":"7"}' \
    '{"time":"T8","kind":"k","text":"8"}' '{"time":"T9","kind":"k","text":"9"}' '{"time":"T10","kind":"k","text":"10"}' \
    '{"time":"T11","kind":"k","text":"11"}'
  hopper_run events --since 010
  differs stdout $'T9  k  -  9\nT10  k  -  10\nT11  k  -  11' 'T11  k  -  11' \
    "line numbers are decimal; the shell read 010 as octal 8"
  hopper_run events --since 9 --wait 08
  differs stdout '' $'T10  k  -  10\nT11  k  -  11' "seconds are decimal; the shell broke off at 08"
  differs_like stderr '*value too great for base*' '' "seconds are decimal; the shell broke off at 08"
  differs code 1 0 "seconds are decimal; the shell broke off at 08"
}

case_unreadable_log() {
  good_log
  chmod 000 "$XDG_STATE_HOME/hopper/events.jsonl"
  local f="$XDG_STATE_HOME/hopper/events.jsonl" why="a log that can't be read is an error in one sentence, not bash's own messages and an empty answer"
  hopper_run events --end
  differs_like stderr '*Permission denied' "hopper: can't read the events log; check the file: open $f: permission denied." "$why"
  differs stdout $'\n' '' "$why"
  differs code 0 1 "$why"
  hopper_run events --json
  differs_like stderr '*Permission denied*' "hopper: can't read the events log; check the file: open $f: permission denied." "$why"
  differs code 3 1 "$why"
}

case_log_is_a_folder() {
  mkdir -p "$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run events --end
  hopper_run events --json
}

case_waiting() {
  good_log
  hopper_run events --wait 5
  hopper_run events --since 4 --wait 1 --json
  hopper_run events --since 4 --wait 0
  hopper_run events --kind nope --wait 1
  (sleep 1 && log '{"time":"T5","kind":"late","text":"came later"}') &
  hopper_run events --since 4 --wait 30 --json
  wait
}

case_desk() {
  hopper_run events --as desk
  hopper_run events --desk-alive
  touch -t 202001010000 "$XDG_STATE_HOME/hopper/desk.alive"
  hopper_run events --desk-alive
  hopper_run events --as desk --end
  hopper_run events --desk-alive
  rm "$XDG_STATE_HOME/hopper/desk.alive"
  mkdir "$XDG_STATE_HOME/hopper/desk.alive"
  hopper_run events --desk-alive
  hopper_run events --as desk
  hopper_run events --desk-alive
  rmdir "$XDG_STATE_HOME/hopper/desk.alive"
  : >"$XDG_STATE_HOME/hopper/desk.alive"
  touch -t 202001010000 "$XDG_STATE_HOME/hopper/desk.alive"
  chmod 444 "$XDG_STATE_HOME/hopper/desk.alive"
  hopper_run events --as desk
  hopper_run events --desk-alive
}

case_writers() {
  board
  hopper_run claim O/App#1 --lane lane-2
  hopper_run status O/App#1 needs-you --comment "$(printf 'Which "key"?\nThe\tstaging one \\ or é. %0300d' 0)"
  hopper_run "done" o/app#2 --pr 34
  hopper_run queue add --front o/app#3
  hopper_run set o/app#3 --priority P0
  hopper_run queue clear
  hopper_run train stop o/app --reason 'a <reason> & "more"'
  hopper_run train start o/app
  hopper_run train stop --all
  hopper_run events --json
  hopper_run events
}

case_writing_that_fails() {
  board
  mkdir -p "$XDG_STATE_HOME"
  : >"$XDG_STATE_HOME/hopper"
  hopper_run status o/app#2 needs-you --comment 'a question'
  rm "$XDG_STATE_HOME/hopper"
  mkdir -p "$XDG_STATE_HOME/hopper/events.jsonl"
  hopper_run status o/app#2 needs-you --comment 'a question'
  differs_like stderr "*Is a directory*hopper: couldn't record the parked event in *" \
    "hopper: couldn't record the parked event in $XDG_STATE_HOME/hopper/events.jsonl." "without bash's own message before ours"
}
