#!/usr/bin/env bats
# The hopper plugin: its manifest, hooks and the guard wrapper.

load '../helpers'
bats_require_minimum_version 1.5.0

GUARD="$REPO_ROOT/plugin/bin/hopper-guard"

setup() {
  use_temp_home
  export XDG_STATE_HOME="$HOME/state"
  STATE="$XDG_STATE_HOME/hopper/trains"
  unset HOPPER_BIN
  # A PATH with jq and the basics but no hopper.
  mkdir -p "$HOME/bin"
  ln -s "$(command -v jq)" "$HOME/bin/jq"
  BASEPATH="$HOME/bin:/usr/bin:/bin"
}

guard_in() { # COMMAND -> the hook's input for a Bash call
  jq -nc --arg c "$1" '{tool_name: "Bash", tool_input: {command: $c}, cwd: "/"}'
}

enable_app() {
  mkdir -p "$STATE/o/app"
  printf 'main\n' >"$STATE/o/app/enabled"
}

@test "plugin: plugin.json, marketplace.json and hooks.json parse, and name the guard" {
  jq -e '.name == "hopper"' "$REPO_ROOT/plugin/.claude-plugin/plugin.json"
  jq -e '.plugins[0] | .name == "hopper" and .source == "./plugin"' "$REPO_ROOT/.claude-plugin/marketplace.json"
  jq -e '.hooks.PreToolUse[0].hooks[0].command | contains("bin/hopper-guard")' "$REPO_ROOT/plugin/hooks/hooks.json"
  jq -e '.hooks.SessionStart[0].hooks[0] | (.command | endswith("--session-start")) and .timeout == 5' \
    "$REPO_ROOT/plugin/hooks/hooks.json"
  [ -x "$GUARD" ] || false
  grep -q '^name: conductor$' "$REPO_ROOT/plugin/skills/conductor/SKILL.md"
  grep -q '^name: desk$' "$REPO_ROOT/plugin/skills/desk/SKILL.md"
}

@test "hopper-guard: no hopper anywhere blocks with exit 2" {
  PATH="$BASEPATH" run --separate-stderr "$GUARD" <<<"$(guard_in 'ls')"
  assert_failure 2
  [[ "$stderr" == *"hopper isn't installed, so the release-train guard can't run"* ]] || false
}

@test "hopper-guard: HOPPER_BIN, then the config's bin=, then PATH; it runs train guard" {
  # A fake hopper that says what it was asked.
  printf '#!/bin/bash\necho "fake $*"; cat >/dev/null\n' >"$HOME/fake-hopper"
  chmod +x "$HOME/fake-hopper"
  HOPPER_BIN="$HOME/fake-hopper" PATH="$BASEPATH" run "$GUARD" <<<"$(guard_in 'ls')"
  assert_success
  assert_output 'fake train guard'
  mkdir -p "$XDG_CONFIG_HOME/hopper"
  printf 'owner=o\nbin=%s\n' "$HOME/fake-hopper" >"$XDG_CONFIG_HOME/hopper/config"
  PATH="$BASEPATH" run "$GUARD" <<<"$(guard_in 'ls')"
  assert_output 'fake train guard'
  # A bin= that isn't there falls back to PATH; the real hopper blocks a merge in o/app.
  printf 'bin=/nowhere/hopper\n' >"$XDG_CONFIG_HOME/hopper/config"
  enable_app
  PATH="$REPO_ROOT/bin:$BASEPATH" run --separate-stderr "$GUARD" <<<"$(guard_in 'gh pr merge 5 -R o/app')"
  assert_failure 2
  PATH="$REPO_ROOT/bin:$BASEPATH" run --separate-stderr "$GUARD" <<<"$(guard_in 'ls')"
  assert_success
}

@test "hopper-guard --session-start: one line per enabled repo; nothing and exit 0 otherwise" {
  PATH="$BASEPATH" run "$GUARD" --session-start
  assert_success
  assert_output ''
  PATH="$REPO_ROOT/bin:$BASEPATH" run "$GUARD" --session-start
  assert_success
  assert_output ''
  enable_app
  PATH="$REPO_ROOT/bin:$BASEPATH" run "$GUARD" --session-start
  assert_success
  assert_output 'o/app: running'
}

@test "skills: the conductor watches for the merging event while depart runs, and the desk pushes it (#29)" {
  local depart
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  depart="$(sed -n '/^- \*\*`depart`\*\*/,/^- \*\*`stopped`\*\*/p' "$REPO_ROOT/plugin/skills/conductor/SKILL.md")"
  [[ "$depart" == *'hopper events --since <CURSOR> --wait 3600 --repo OWNER/REPO --kind merging --json'* ]] || false
  [[ "$depart" == *'times out (exit 3) while depart still runs'*'start the waiter again'* ]] || false
  grep -q '^   merging,shipped,' "$REPO_ROOT/plugin/skills/conductor/SKILL.md"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  grep -q '^| `merging` | yes' "$REPO_ROOT/plugin/skills/desk/SKILL.md"
}

@test "skills: a train is held for real danger only, a HOLD is never overruled, and findings become follow-ups (#171)" {
  local skill docs plan rule
  skill="$(tr -s ' \n' ' ' <"$REPO_ROOT/plugin/skills/conductor/SKILL.md")"
  docs="$(tr -s ' \n' ' ' <"$REPO_ROOT/docs/conductor.md")"
  [[ "$skill" == *'Never overrule a HOLD yourself, whatever the severity'* ]] || false
  [[ "$docs" == *'A conductor never overrules a HOLD, whatever the severity'* ]] || false
  # At the start, after a train shipped, and after a usage limit.
  assert_equal "$(grep -o 'hopper train followups OWNER/REPO' <<<"$skill" | wc -l | tr -d ' ')" 3
  [[ "$skill" == *'Exit 0: the train shipped.'*'hopper train followups OWNER/REPO'*'Exit 1: it refused'* ]] || false
  # The docs have the rule as the train's plan has it, and the skill names the plan's section.
  plan="$(bash -c '. "$1/lib/hopper/cmd_followups.sh"; train_hold_rule "{}"' _ "$REPO_ROOT" | tr -s ' \n' ' ')"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$plan" == *'## When to hold the train'* && "$skill" == *'`## When to hold the train`'* ]] || false
  rule="${plan#*"Say **HOLD** for: "}"
  rule="${rule%%" Otherwise"*}"
  [ "${#rule}" -gt 100 ]
  [[ "$docs" == *"$rule"* ]] || false
}

@test "skills: the desk waits for exactly the kinds its table pushes (#41)" {
  local skill="$REPO_ROOT/plugin/skills/desk/SKILL.md" waits pushes
  waits="$(sed -n '/^## The loop/,$p' "$skill" | sed -n '/--as desk --json --kind/{n;p;}' | tr -d ' ' | tr ',' '\n' | sort)"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  pushes="$(grep -E '^\| `.*\| yes' "$skill" | cut -d '|' -f 2 | tr -d ' `' | tr ',' '\n' | sort)"
  [ -n "$waits" ]
  assert_equal "$waits" "$pushes"
}

@test "skills: the desk's table says stop and ready aren't pushed (#42)" {
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  grep -q '^| .*`stop`, `ready`.* | no |' "$REPO_ROOT/plugin/skills/desk/SKILL.md"
}

@test "skills: with no desk, the conductor pushes the cars its trains exclude, not lane parks (#32)" {
  local telling
  telling="$(sed -n '/^## Telling the owner/,$p' "$REPO_ROOT/plugin/skills/conductor/SKILL.md")"
  [[ "$telling" == *'push-refused,stopped,parked --json'* ]] || false
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$telling" == *'`Train exclusion:`'* ]] || false
}

@test "skills: only a finding that holds the train sends a car back, by the mark that the plan asks for (#184)" {
  local review docs plan mark st
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  review="$(sed -n '/^- \*\*`review`\*\*/,/^- \*\*`depart`\*\*/p' "$REPO_ROOT/plugin/skills/conductor/SKILL.md" | tr -s ' \n' ' ')"
  docs="$(tr -s ' \n' ' ' <"$REPO_ROOT/docs/conductor.md")"
  [[ "$review" == *'hopper train findings OWNER/REPO <train> --json'*'never bump a car for it'*'stays In review'*'hopper train bump'*'--finding <key>'* ]] || false
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$review" == *"lists only the other one's findings, whose "*'every finding in it holds'*'`--finding <key>` for each of those that hopper lists with `holds` true'* ]] || false
  # A SHIP is looked at too: with hold_on any, a Low finding without a mark holds the train (audit, #184).
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$(tr -s ' \n' ' ' <"$REPO_ROOT/plugin/skills/conductor/SKILL.md")" == *'after every review that says SHIP, run `hopper train findings OWNER/REPO <train> --json`: when its `verdict` is `HOLD`, go on as for a HOLD'*'every finding holds'* ]] || false
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$docs" == *'With `"hold_on": "any"` they all hold, whatever the review said'* ]] || false
  [[ "$docs" == *"A car whose findings are all follow-ups isn't sent back: it stays In review"* ]] || false
  # Both forms in the plan's rule are ones that hopper reads.
  plan="$(bash -c '. "$1/lib/hopper/cmd_followups.sh"; train_hold_rule "{}"' _ "$REPO_ROOT")"
  st='{"repo": "o/app", "cars": []}'
  for mark in yes no; do
    [[ "$plan" == *"\`Holds the train: $mark\`"* && "$docs" == *"\`Holds the train: $mark\`"* ]] || false
    run bash -c '. "$1/lib/hopper/cmd_followups.sh"; printf "1. **Low — x**\n   Holds the train: %s\n" "$3" | review_findings diff-1 "$2" | jq -r ".[0].mark"' _ "$REPO_ROOT" "$st" "$mark"
    assert_output "$mark"
  done
  # With every finding holding, there is nothing to mark.
  plan="$(bash -c '. "$1/lib/hopper/cmd_followups.sh"; train_hold_rule "{\"trains\": {\"hold_on\": \"any\"}}"' _ "$REPO_ROOT")"
  [[ "$plan" == *'for every finding'* && "$plan" != *'Holds the train'* ]] || false
}

@test "skills: the desk starts from the brief, saves its cursor after the pushes, and writes notes (#154)" {
  local skill="$REPO_ROOT/plugin/skills/desk/SKILL.md" start loop
  start="$(sed -n '/^## Start/,/^## The loop/p' "$skill")"
  loop="$(sed -n '/^## The loop/,/^## When the owner/p' "$skill")"
  [[ "$start" == *'hopper desk brief'*'hopper desk cursor <CURSOR>'* ]] || false
  [[ "$loop" == *'handle each event, save the cursor'*'hopper desk cursor <CURSOR>'* ]] || false
  grep -q 'hopper desk note "TEXT"' "$skill"
  grep -q 'hopper desk note --done N' "$skill"
}

@test "skills: a fresh desk sums up only history, and never an event that its loop brings (#154)" {
  local skill="$REPO_ROOT/plugin/skills/desk/SKILL.md" start loop flat
  start="$(sed -n '/^## Start/,/^## The loop/p' "$skill")"
  loop="$(sed -n '/^## The loop/,/^## When the owner/p' "$skill")"
  # The catch-up asks for the loop's kinds, and doesn't wait.
  grep -q 'hopper events --since <CURSOR> --as desk --json --kind' <<<"$start"
  run ! grep -q -- --wait <<<"$start"
  assert_equal "$(sed -n '/--as desk --json --kind/{n;p;}' <<<"$start" | tr -d ' ')" \
    "$(sed -n '/--as desk --json --kind/{n;p;}' <<<"$loop" | tr -d ' ')"
  flat="$(tr -s ' \n' ' ' <<<"$start")"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$flat" == *'`time` is before `BRIEF_TIME`, **and** the brief shows them settled'* ]] || false
  # shellcheck disable=SC2016
  [[ "$flat" == *'a `revert-failed` that isn'"'"'t shown as settled'* ]] || false
  # A failed revert is pushed at the start as its repo wants it, and as what it is.
  # shellcheck disable=SC2016
  [[ "$flat" == *'with `(pushes off)`, that repo wants no pushes'*'with `(merge-only)`, there is no production'* ]] || false
  # shellcheck disable=SC2016
  [[ "$flat" == *'Skip an event whose `notify` is false'*'Sum up in one push only'* ]] || false
  flat="$(tr -s ' \n' ' ' <<<"$loop")"
  [[ "$flat" == *'Every event the loop brings is news, also in its first wait'* ]] || false
  [[ "$flat" != *'first read after a start'* ]] || false
}

@test "skills: the desk notes an answer before it applies it, and finishes one that was cut off (#154)" {
  local skill="$REPO_ROOT/plugin/skills/desk/SKILL.md" answer cut start loop
  answer="$(sed -n '/^## When the owner answers/,/^### An answer that was cut off/p' "$skill" | tr -s ' \n' ' ')"
  cut="$(sed -n '/^### An answer that was cut off/,/^### Parks that need/p' "$skill")"
  start="$(sed -n '/^## Start/,/^## The loop/p' "$skill" | tr -s ' \n' ' ')"
  loop="$(sed -n '/^## The loop/,/^## When the owner/p' "$skill" | tr -s ' \n' ' ')"
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$answer" == *'1. Write the answer down before anything else, with an ID of its own'*'hopper desk note "Answer $ID to REF, not applied yet: $(jq -n '*'When any of these notes can'"'"'t be written, stop here: change nothing on GitHub'*'2. `hopper status REF todo --comment '*'3. `hopper queue add REF`'*'4. Only when step 3 exited 0: `hopper desk note --done N`'* ]] || false
  [[ "$answer" == *'try only step 3 again'* ]] || false
  grep -q '^| Todo or Waiting | no | steps 2 to 4' <<<"$cut"
  grep -q '^| Todo or Waiting | yes | only steps 3 and 4: never post the answer again |$' <<<"$cut"
  grep -q '^| In progress | no | .*Only when that exits 0' <<<"$cut"
  # Only a status that the board gave may drop a note.
  grep -q '^| not in Hopper | either | .*keep the note' <<<"$cut"
  run ! grep -q 'anything else' <<<"$cut"
  # shellcheck disable=SC2016
  [[ "$start" == *'Of the notes of `(this machine)`, finish each `Answer ID to REF, not applied yet` first'* ]] || false
  # The same words twice are two answers: the ID tells them apart, on every machine.
  # shellcheck disable=SC2016
  [[ "$answer" == *'--comment "Owner answer: $ANSWER (desk answer ID)"'* ]] || false
  # shellcheck disable=SC2016
  [[ "$(tr -s ' \n' ' ' <<<"$cut")" == *'only when a comment starts with `Owner answer:` and ends with `(desk answer ID)`, with this note'"'"'s ID'*'go by the table even when some of its notes are gone'* ]] || false
  # A board that wasn't read settles nothing.
  # shellcheck disable=SC2016
  [[ "$start" == *'counts only when the board was read: when the brief has a line `The board: ...`'* ]] || false
  # shellcheck disable=SC2016
  [[ "$start" == *'an open `Answer ID to REF` note counts as settled when the event is older than the note'* ]] || false
  # shellcheck disable=SC2016
  [[ "$loop" == *'After each wait, also when it brought nothing, finish what an `Answer ID to REF, not applied yet` note'* ]] || false
}

@test "skills: a review HOLD goes back to the car it is about, and stops the repo only when it is no car's (#137)" {
  local review stop plan docs
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  review="$(sed -n '/^- \*\*`review`\*\*/,/^- \*\*`depart`\*\*/p' "$REPO_ROOT/plugin/skills/conductor/SKILL.md" | tr -s ' \n' ' ')"
  [[ "$review" == *"**One car on the train**: every finding is that car's"*'Never stop the repo for it.'* ]] || false
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$review" == *'`## Cars`'*'`## Files each car touches`'* ]] || false
  [[ "$review" == *'One car touched **any** of them'*'the last of those in merge order'* ]] || false
  [[ "$review" != *'HOLD that names no car'* ]] || false
  # A renamed file is its car's under the old name too.
  [[ "$review" == *'A car that renamed a file touched both its names'* ]] || false
  # File names in the plan are JSON, so a comma in one can't make it two.
  # shellcheck disable=SC2016 # Markdown backticks, not expansions
  [[ "$review" == *'File names there are JSON'*'`{"path": "new", "renamed_from": "old"}`'*'Compare whole names'* ]] || false
  # The only stop is the one for a finding that is no car's.
  stop="${review#*"**Only if a holding finding is no car's**"}"
  [ "$stop" != "$review" ] || false
  [[ "$stop" == *'hopper train stop OWNER/REPO'* ]] || false
  [[ "${review%%"**Only if a holding finding is no car's**"*}" != *'hopper train stop'* ]] || false
  docs="$(tr -s ' \n' ' ' <"$REPO_ROOT/docs/conductor.md")"
  [[ "$docs" != *'stops departures if it names none'* ]] || false
  [[ "$docs" == *'With one car on the train, every finding is that car'* ]] || false
  # Files decide only for a finding that names no car, so a named car's finding never stops the repo.
  [[ "$docs" != *"or points at no car's files"* ]] || false
  [[ "$docs" == *'Only when a finding names no car do its files decide'* ]] || false
  [[ "$docs" == *'stops departures only when a holding finding is about the default branch itself, or when it names no car and no car touched a file it names'* ]] || false
  [[ "$docs" == *'A car that renamed a file touched both its names'* ]] || false
  [[ "$docs" == *'The plan writes file names as JSON'* ]] || false
  # The headings the skill reads are the ones the train's plan has.
  plan="$(sed -n '/^train_plan()/,/^}/p' "$REPO_ROOT/lib/hopper/cmd_depart.sh")"
  [[ "$plan" == *'"## Cars"'*'"## Files each car touches"'* ]] || false
  [[ "$plan" == *'{path, renamed_from: .previous}'* ]] || false
}
