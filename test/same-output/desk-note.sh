# shellcheck shell=bash
# hopper desk note, for scripts/same-output.
# shellcheck disable=SC2034 # read by scripts/same-output
COMMAND="desk note"
# shellcheck source=notes.bash
[ -z "${SAME_ROOT:-}" ] || . "$SAME_ROOT/test/same-output/notes.bash"

NOTES="$XDG_STATE_HOME/hopper/desk"
note() { hopper_run desk note "$@"; }

case_arguments() { note_arguments; }
case_texts() { note_texts; }
case_numbers() { note_numbers; }
case_damaged() { note_damaged; }
case_folder() { note_folder; }
