# shellcheck shell=bash
# hopper train note, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="train note"
# shellcheck source=notes.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/notes.bash"

NOTES="$XDG_STATE_HOME/hopper/trains/o/app"
note() { hopper_run train note O/App "$@"; }
enabled() { mkdir -p "$NOTES" && echo main >"$NOTES/enabled"; }

case_the_repo() {
  hopper_run train note
  hopper_run train note ''
  hopper_run train note app
  hopper_run train note o/app/x
  hopper_run train note --help
  hopper_run train note o/app
  hopper_run train note o/app text
  hopper_run train note O/App --help
  enabled
  hopper_run train note o/app
  hopper_run train note o/app one
  hopper_run train note O/App two
  hopper_run train note o/app
  hopper_run train note o/app --help x
  hopper_run train note o/app --done 1
  hopper_run train note o/app
  hopper_run train note o/app --done 2
  hopper_run train note o/app
}

case_arguments() { enabled && note_arguments; }
case_texts() { enabled && note_texts; }
case_numbers() { enabled && note_numbers; }
case_damaged() { enabled && note_damaged; }
case_folder() { enabled && note_folder; }
