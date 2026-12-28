#!/usr/bin/env bats
# Odd settings get the answer of the table from hopper train validate (#93). Depart reads them with the same Go
# code since #346, and its rules are tested with the same table, in cli/internal/settings.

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

@test "odd settings: train validate gives the table's answer (#93)" {
  local file="$BATS_TEST_TMPDIR/c.json" n=0 rows needs want valid=0 refused=0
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
        refused=$((refused + 1))
      else
        assert_success
        assert_output ok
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
