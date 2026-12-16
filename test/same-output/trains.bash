# shellcheck shell=bash
# What the cases of train status, report, budget and statusline share: a repo's folder of trains.
# Sourced by them, inside scripts/same-output.

TRAINS="$XDG_STATE_HOME/hopper/trains"
SETTINGS="$(cat "$SAME_ROOT/test/fixtures/train/conductor.json")"

repo_folder() { # REPO [JQ-EDIT OF ITS SETTINGS]: an enabled repo
  mkdir -p "$TRAINS/$1"
  echo main >"$TRAINS/$1/enabled"
  [ $# -lt 2 ] || jq -c "$2" <<<"$SETTINGS" >"$TRAINS/$1/settings.json"
}
train_state() { # REPO ID JSON
  mkdir -p "$TRAINS/$1/runs/$2"
  printf '%s\n' "$3" >"$TRAINS/$1/runs/$2/state.json"
}
# Always open, so the time of day changes nothing.
# shellcheck disable=SC2034 # the cases use it
always='.windows.open = [{"days": ["mon", "tue", "wed", "thu", "fri", "sat", "sun"], "from": "00:00", "to": "24:00"}]
  | del(.windows.blackouts)'
day_in() { TZ="$1" date +%Y-%m-%d; } # ZONE
checkout_of() {                      # FOLDER URL
  git init -q "$HOME/$1" && git -C "$HOME/$1" remote add origin "$2"
}
