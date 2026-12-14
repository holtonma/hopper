#!/usr/bin/env bats
# lib/hopper/merge_rules.sh: which conflicts a repo's merge rules solve, on real git repos.
# The texts are printf formats on purpose.
# shellcheck disable=SC2030,SC2031,SC2059

load '../helpers'
bats_require_minimum_version 1.5.0

setup() {
  use_temp_home
  export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com
  export GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
  R="$HOME/r"
  git init -q -b base "$R"
  UNION='{"CHANGELOG.md": "union"}'
  RAILS='{"db/schema.rb": "rails-schema"}'
  # shellcheck source=../../lib/hopper/merge_rules.sh
  . "$REPO_ROOT/lib/hopper/merge_rules.sh"
}

commit() { # MESSAGE
  git -C "$R" add -A
  git -C "$R" commit -q --allow-empty -m "$1"
}
start() { git -C "$R" switch -q -c "$1" base; }

# FILE with these texts on the branches base, ours and theirs.
three() { # FILE BASE OURS THEIRS
  mkdir -p "$(dirname "$R/$1")"
  printf "$2" >"$R/$1"
  commit base
  start ours
  printf "$3" >"$R/$1"
  commit ours
  start theirs
  printf "$4" >"$R/$1"
  commit theirs
}

# Merge theirs into ours by RULES; prints the merged files.
solve() { # RULES
  local mode file rule path
  mkdir -p "$HOME/tmp"
  git -C "$R" merge --abort 2>/dev/null || true
  git -C "$R" switch -q ours
  ! git -C "$R" merge -q theirs >/dev/null 2>&1 || return 9
  git -C "$R" -c core.quotePath=false ls-files -u >"$HOME/unmerged"
  resolve_by_rule "$R" "$1" "$HOME/tmp" <"$HOME/unmerged" >"$HOME/solved" || return 1
  while IFS=$'\t' read -r mode file rule path; do
    printf '%s %s %s\n' "$mode" "$rule" "$path"
    cat "$file"
  done <"$HOME/solved"
}

# The gate's trial needs git 2.38.
can_try() { git -C "$R" merge-tree --write-tree base base >/dev/null 2>&1; }

# The merge and the gate's trial both take it.
solved() { # RULES
  run solve "$1"
  assert_success
  ! can_try || rules_solve "$R" ours theirs "$1"
}

refused() { # RULES
  run solve "$1"
  assert_failure 1
  run rules_solve "$R" ours theirs "$1"
  assert_failure 1
}

schema() { # VERSION [LINE]
  printf '%s\\n' "ActiveRecord::Schema[7.1].define(version: $1) do" '  one' '  two' '  three'
  printf '%s' "${2:-}"
  printf '%s\\n' '  four' 'end'
}

@test "union: entries added at the same spot are both kept, ours first" {
  three CHANGELOG.md '# Log\n\n- old\n' '# Log\n\n- ours\n- old\n' '# Log\n\n- theirs\n  more\n- old\n'
  solved "$UNION"
  assert_output '100644 union CHANGELOG.md
# Log

- ours
- theirs
  more
- old'
}

@test "union: a heading both sides added is there once" {
  three CHANGELOG.md '# Log\n' '# Log\n### Fixed\n- ours\n' '# Log\n### Fixed\n- theirs\n'
  solved "$UNION"
  assert_equal "$(grep -c '### Fixed' <<<"$output")" 1
  assert_line -- '- ours'
  assert_line -- '- theirs'
}

@test "union: a line that both sides' entries have stays in both (#66)" {
  three CHANGELOG.md '# Log\n' '# Log\n- ours\n  Requires restart.\n' '# Log\n- theirs\n  Requires restart.\n'
  solved "$UNION"
  assert_output '100644 union CHANGELOG.md
# Log
- ours
  Requires restart.
- theirs
  Requires restart.'
}

# The union of OURS and THEIRS, added after BASE.
union() { # BASE OURS THEIRS
  printf "$1" >"$HOME/b"
  printf "$2" >"$HOME/o"
  printf "$3" >"$HOME/t"
  run merge_union "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
}

@test "union: headings and blank lines both sides start with are there once, the rest is whole (#66)" {
  union 'L\n' 'L\n\n### A\n\n- o\n\n  same\n- o2\n' 'L\n\n### A\n\n- t\n\n  same\n- t2\n'
  assert_success
  assert_equal "$(cat "$HOME/out")" "$(printf 'L\n\n### A\n\n- o\n\n  same\n- o2\n- t\n\n  same\n- t2')"
  union 'L\n' 'L\n### A\n- o\n' 'L\n### B\n- t\n'
  assert_success
  assert_equal "$(paste -sd, "$HOME/out")" 'L,### A,- o,### B,- t'
  # Theirs opens a new heading, and nothing of ours follows it.
  union 'L\n' 'L\n- o\n' 'L\n- t\n### B\n- t2\n'
  assert_success
  assert_equal "$(paste -sd, "$HOME/out")" 'L,- o,- t,### B,- t2'
}

@test "union: an entry never moves under another heading (#66)" {
  local ours theirs
  while IFS='|' read -r ours theirs; do
    union 'L\n### A\n- x\n' "L\n### A\n- x\n$ours" "L\n### A\n- x\n$theirs"
    assert_failure
  done <<'CASES'
### F\n- o\n|- t\n
- o\n### F\n- o2\n|- t\n
### F\n- o\n|\n- t\n
### F\n- o\n|#### G\n- t\n
### F\n- o\n### G\n- o2\n|### F\n- t\n
### F\n- o\n### G\n- o2\n|### H\n- t\n### G\n- t2\n
F\n---\n- o\n|- t\n
F\n===\n- o\n|G\n---\n- t\n
- o\n|---\n- t\n
CASES
}

@test "union: a new heading never takes in what the other side added elsewhere (#66)" {
  local base='## U\n- a\n- b\n- c\n- d\n- e\n' more='- a\n- b\n- c\n- d\n- e\n- late\n'
  local old='- a\n- b\n- c\n- d\n- e\n' new
  for new in '- new\n## R\n' '- new\n\nR\n---\n'; do
    # A clean addition further down, on either side.
    union "$base" "## U\n- o\n$more" "## U\n$new$old"
    assert_failure
    union "$base" "## U\n$new$old" "## U\n- t\n$more"
    assert_failure
    # A second conflict further down.
    union "$base" "## U\n- o\n$more" "## U\n$new$old- t2\n"
    assert_failure
    # Nothing else changed.
    union "$base" "## U\n- o\n$old" "## U\n$new$old"
    assert_success
    assert_equal "$(cat "$HOME/out")" "$(printf "## U\n- o\n$new$old")"
  done
  # No new heading: additions elsewhere are fine.
  union "$base" "## U\n- o\n$more" "## U\n- t\n$old"
  assert_success
  assert_equal "$(cat "$HOME/out")" "$(printf "## U\n- o\n- t\n$more")"
}

@test "union: a moved heading never takes in what the other side added elsewhere (#66)" {
  local base='## U\n- a\n- b\n- c\n- d\n- e\n- f\n## R\n- r\n'
  local adds='## U\n- o\n- a\n- b\n- c\n- mid\n- d\n- e\n- f\n## R\n- r\n'
  local moved='## U\n- t\n- a\n## R\n- b\n- c\n- d\n- e\n- f\n- r\n'
  local entry='## U\n- t\n- b\n- c\n- d\n- e\n- f\n## R\n- a\n- r\n' other
  for other in "$moved" "$entry"; do
    union "$base" "$adds" "$other"
    assert_failure
    union "$base" "$other" "$adds"
    assert_failure
  done
}

@test "union: a title that only one side underlines needs judgment (#66)" {
  union 'L\n' 'L\nFixed\n-----\n- o\n' 'L\nFixed\n  restart required\n'
  assert_failure
  union 'L\n' 'L\nFixed\n  restart required\n' 'L\nFixed\n-----\n- t\n'
  assert_failure
  union 'L\n' 'L\nFixed\n-----\n- o\n' 'L\nFixed\n=====\n- t\n'
  assert_failure
}

@test "union: an underlined heading both sides start with is there once (#66)" {
  union 'L\n' 'L\nFixed\n-----\n\n- o\n' 'L\nFixed\n-----\n\n- t\n'
  assert_success
  assert_equal "$(paste -sd, "$HOME/out")" 'L,Fixed,-----,,- o,- t'
}

@test "union: both sides going on with the same line needs judgment (#66)" {
  union 'L\n' 'L\n- same\n  o\n' 'L\n- same\n  t\n'
  assert_failure
  union 'L\n' 'L\n### A\n- same\n- o\n' 'L\n### A\n- same\n- t\n'
  assert_failure
}

@test "union: a missing newline at the end of the file stays missing (#66)" {
  union 'L\nz' 'L\n- o\nz' 'L\n- t\nz'
  assert_success
  printf 'L\n- o\n- t\nz' | cmp - "$HOME/out"
  union 'L\nz\n' 'L\n- o\nz\n' 'L\n- t\nz\n'
  assert_success
  printf 'L\n- o\n- t\nz\n' | cmp - "$HOME/out"
}

@test "union: text that looks like git's markers needs judgment (#66)" {
  local c line
  for c in '<' '|' '=' '>'; do
    line="$(printf '%40s' '' | tr ' ' "$c")"
    [ "$c" = = ] || line="$line x"
    union 'L\n' 'L\n- o\n' "L\n- t\n$line\n- t2\n"
    case "$c" in
      '=' | '>') assert_failure ;;
      *)
        assert_success
        grep -qxF -- "$line" "$HOME/out"
        ;;
    esac
    union 'L\n' "L\n- o\n$line\n- o2\n" 'L\n- t\n'
    case "$c" in
      # A row of = under our entry makes it a heading, which theirs can't follow.
      '=' | '|') assert_failure ;;
      *)
        assert_success
        grep -qxF -- "$line" "$HOME/out"
        ;;
    esac
  done
}

@test "union: a ======= underline in the text is only text" {
  three CHANGELOG.md 'Log\n=======\n' 'Log\n=======\nOurs\n=======\n' 'Log\n=======\nTheirs\n=======\n'
  solved "$UNION"
  assert_line Ours
  assert_line Theirs
}

@test "union: no newline at the end doesn't join two entries" {
  three CHANGELOG.md '# Log\n' '# Log\n- ours' '# Log\n- theirs'
  solved "$UNION"
  assert_line -- '- ours'
  assert_line -- '- theirs'
}

@test "union: a side that changed or removed a line needs judgment" {
  three CHANGELOG.md '# Log\n- old\n' '# Log\n- old, ours\n' '# Log\n- old, theirs\n'
  refused "$UNION"
}

@test "union: a changed divider of 40 or more = isn't taken for git's separator" {
  local n line
  printf 'a\n- ours\nb\n' >"$HOME/o"
  printf 'a\n- theirs\nb\n' >"$HOME/t"
  for n in 39 40 41 80; do
    line="$(printf "%${n}s" '' | tr ' ' =)"
    printf 'a\n%s\nb\n' "$line" >"$HOME/b"
    run merge_union "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
    assert_failure
  done
}

@test "union: a file with CRLF line ends works" {
  three CHANGELOG.md 'a\r\nb\r\n' 'a\r\n- ours\r\nb\r\n' 'a\r\n- theirs\r\nb\r\n'
  solved "$UNION"
  assert_equal "$(tail -n +2 <<<"$output" | tr -d '\r' | paste -sd, -)" 'a,- ours,- theirs,b'
}

@test "union: one good conflict doesn't cover for a bad one" {
  three CHANGELOG.md 'a\nb\nc\nd\ne\nf\ng\nh\n' 'a\nours\nb\nc\nd\ne\nf\nG1\nh\n' 'a\ntheirs\nb\nc\nd\ne\nf\nh\n'
  refused "$UNION"
}

@test "rails-schema: the higher version wins, and the other side's changes stay" {
  three db/schema.rb "$(schema 2026_01_01_000000)" "$(schema 2026_03_01_000000)" \
    "$(schema 2026_02_01_000000 '  theirs\n')"
  solved "$RAILS"
  assert_line 'ActiveRecord::Schema[7.1].define(version: 2026_03_01_000000) do'
  assert_line '  theirs'
}

@test "rails-schema: versions are compared as whole numbers, and kept as written" {
  local ours theirs want
  while read -r ours theirs want; do
    printf "$(schema 1)" >"$HOME/b"
    printf "$(schema "$ours")" >"$HOME/o"
    printf "$(schema "$theirs")" >"$HOME/t"
    merge_rails_schema "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
    grep -qF "(version: $want) do" "$HOME/out"
  done <<'CASES'
20260101000000 2026_02_01_000000 2026_02_01_000000
2026_02_01_000000 20260101000000 2026_02_01_000000
08 9 9
123456789012345678 123456789012345679 123456789012345679
CASES
}

@test "rails-schema: another conflict, or not exactly one version, needs judgment" {
  no_merge() { # BASE OURS THEIRS
    printf "$1" >"$HOME/b"
    printf "$2" >"$HOME/o"
    printf "$3" >"$HOME/t"
    run merge_rails_schema "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
    assert_failure
  }
  no_merge "$(schema 1)" "$(schema 2 '  ours\n')" "$(schema 3 '  theirs\n')"
  no_merge 'none\n' 'ours\n' 'theirs\n'
  no_merge "$(schema 1)" "$(schema 2)$(schema 2)" "$(schema 3)"
  no_merge "$(schema 1)" "$(schema 2)" "$(schema 1234567890123456789)"
}

@test "a path without a rule sends everything back" {
  printf 'x\n' >"$R/a.txt"
  three CHANGELOG.md '# Log\n' '# Log\n- ours\n' '# Log\n- theirs\n'
  git -C "$R" switch -q ours
  printf 'ours\n' >"$R/a.txt"
  commit more
  git -C "$R" switch -q theirs
  printf 'theirs\n' >"$R/a.txt"
  commit more
  refused "$UNION"
  refused '{}'
}

@test "a file both sides added needs judgment" {
  commit base
  start ours
  printf 'ours\n' >"$R/CHANGELOG.md"
  commit ours
  start theirs
  printf 'theirs\n' >"$R/CHANGELOG.md"
  commit theirs
  refused "$UNION"
}

@test "a file one side deleted needs judgment" {
  three CHANGELOG.md '# Log\n' '# Log\n- ours\n' '# Log\n- theirs\n'
  git -C "$R" rm -q CHANGELOG.md
  commit deleted
  refused "$UNION"
}

@test "a changed mode, a symlink, a binary file or no entries at all are refused" {
  three CHANGELOG.md '# Log\n' '# Log\n- ours\n' '# Log\n- theirs\n'
  solved "$UNION"
  sed '3s/^100644/100755/' "$HOME/unmerged" >"$HOME/modes"
  sed 's/^100644/120000/' "$HOME/unmerged" >"$HOME/links"
  : >"$HOME/none"
  local f
  for f in modes links none; do
    run resolve_by_rule "$R" "$UNION" "$HOME/tmp" <"$HOME/$f"
    assert_failure 1
  done
  printf 'a\0b\n' >"$HOME/b"
  printf 'a\0b\no\n' >"$HOME/o"
  printf 'a\0b\nt\n' >"$HOME/t"
  run merge_union "$R" "$HOME/b" "$HOME/o" "$HOME/t" "$HOME/out"
  assert_failure
}

@test "a path with spaces and other letters works" {
  three 'docs/Änderungen neu.md' '# Log\n' '# Log\n- ours\n' '# Log\n- theirs\n'
  solved '{"docs/Änderungen neu.md": "union"}'
  assert_line '100644 union docs/Änderungen neu.md'
}

@test "the trial says no for a clean merge and for a commit that isn't there" {
  three CHANGELOG.md 'a\nb\nc\nd\n' 'ours\na\nb\nc\nd\n' 'a\nb\nc\nd\ntheirs\n'
  run rules_solve "$R" ours theirs "$UNION"
  assert_failure 1
  run rules_solve "$R" ours 1111111111111111111111111111111111111111 "$UNION"
  assert_failure 1
}
