#!/usr/bin/env bats
# Odd settings must get the same answer from hopper train validate (Go) and from the gate in shell, which
# reads them with jq and bash afterwards (#93). The Go rules are tested with the same table, in
# cli/internal/settings.

load '../helpers'

FIXTURES="$REPO_ROOT/test/fixtures/train"

setup() { use_temp_home; }

# The text of row N, byte for byte: never through a variable, which drops NUL bytes.
row_text() { # N
  jq -j --argjson n "$1" --rawfile base "$FIXTURES/conductor.json" '.[$n] as $row
    | if $row.find == "" then $row.put
      else ($base | split($row.find)) as $parts
        | if ($parts | length) == 2 then $parts[0] + $row.put + $parts[1]
          else error("\($row.name): the text to replace must be there once") end
      end' "$FIXTURES/odd-settings.json"
}

# What the gate makes of FILE: its problems, or for valid settings the numbers that bash compares, as
# bash sees them, and the window.
gate() { # FILE EPOCH
  # shellcheck disable=SC2016 # for the inner shell to expand
  FILE="$1" bash -c '. "$1/lib/hopper/common.sh"; . "$1/lib/hopper/cmd_train.sh"
    gh_settings_file() { cat "$FILE"; }
    fetch_settings o/app main
    [ "$SETTINGS_FETCH" = ok ] || exit 1
    [ -z "$SETTINGS_ERRORS" ] || { printf "%s\n" "$SETTINGS_ERRORS"; exit; }
    jq -r ".trains | .cars_per_train, .per_day, .every_hours, .every_hours * 3600" <<<"$SETTINGS_TEXT" | grep -vxE "[0-9]+"
    window_state "$SETTINGS_TEXT" "$2"' _ "$REPO_ROOT" "$2"
}

@test "odd settings: train validate and the gate give the same answer (#93)" {
  local file="$BATS_TEST_TMPDIR/c.json" at=1799247600 n=0 rows needs want valid=0 refused=0
  rows="$(jq length "$FIXTURES/odd-settings.json")"
  while [ "$n" -lt "$rows" ]; do
    needs="$(jq -r --argjson n "$n" '.[$n].needs // empty' "$FIXTURES/odd-settings.json")"
    if [ -z "$needs" ] || [ -f "$needs" ]; then
      echo "row $n: $(jq -r --argjson n "$n" '.[$n].name' "$FIXTURES/odd-settings.json")" # shown when it fails
      row_text "$n" >"$file"
      want="$(jq -r --argjson n "$n" '.[$n].want[]' "$FIXTURES/odd-settings.json")"
      run "$HOPPER" train validate "$file"
      if [ -n "$want" ]; then
        assert_failure 1
        assert_output "$want"
        run gate "$file" "$at"
        assert_output "$want"
        refused=$((refused + 1))
      else
        assert_success
        assert_output ok
        run "$HOPPER" train window "$file" --at "$at"
        assert_success
        want="$output"
        run gate "$file" "$at"
        assert_output "$want"
        valid=$((valid + 1))
      fi
    fi
    n=$((n + 1))
  done
  [ "$valid" -gt 5 ]
  [ "$refused" -gt 20 ]
}

@test "odd settings: the table's NUL bytes reach the file (#93)" {
  local n
  n="$(jq 'map(.name) | index("NUL bytes after")' "$FIXTURES/odd-settings.json")"
  row_text "$n" >"$BATS_TEST_TMPDIR/c.json"
  assert_equal "$(tr -dc '\000' <"$BATS_TEST_TMPDIR/c.json" | wc -c | tr -d ' ')" 2
}
