#!/usr/bin/env bats
# scripts/changelog: one file per change in changes/, gathered into CHANGELOG.md at a release.

load '../helpers'
bats_require_minimum_version 1.5.0

POINTER='Each change has its own file in [changes/](changes/) until a release gathers them here.'

setup() {
  REPO="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$REPO/scripts" "$REPO/changes"
  cp "$REPO_ROOT/scripts/changelog" "$REPO_ROOT/scripts/lint" "$REPO/scripts/"
  cp "$REPO_ROOT/Makefile" "$REPO/"
  cd "$REPO" || return 1
  printf 'About this folder, in any format.\n' >changes/README.md
  changelog '## 0.1.0 - 2026-01-02' '' '### Added' '' '- The first version.'
}

changelog() { # LINE...: CHANGELOG.md with these lines below an empty Unreleased
  printf '%s\n' '# Changelog' '' '## Unreleased' '' "$POINTER" >CHANGELOG.md
  [ $# -eq 0 ] || printf '%s\n' '' "$@" >>CHANGELOG.md
}
change() { # NAME LINE...
  local name="$1"
  shift
  printf '%s\n' "$@" >"changes/$name"
}
refused() { # LOCATION TEXT: check names the place and says what to do
  run scripts/changelog check
  assert_failure 1
  assert_line --partial "$1: "
  assert_output --partial "$2"
}
everything() { tar cf - CHANGELOG.md changes | cksum; }
changes_nothing() { # COMMAND...: it fails and no file changes
  local before
  before="$(everything)"
  run "$@"
  assert_failure
  assert_equal "$(everything)" "$before"
  assert_equal "$(LC_ALL=C ls -A)" "$(printf '%s\n' CHANGELOG.md Makefile changes scripts)"
}

@test "check passes without change files, and with good ones" {
  run scripts/changelog check
  assert_success
  assert_output ''
  change 12-two-kinds.md '### Added' '' '- One (#12). It goes' '  on.' '  - A sub-point.' '- Two.' '' '### Verified live' '- Three.'
  printf '### Fixed\n\n- No newline at the end.' >changes/7-x.md
  : >changes/.DS_Store
  run scripts/changelog check
  assert_success
  assert_output ''
}

@test "check refuses names other than NUMBER-SLUG.md, dotfiles, folders and links" {
  local name
  for name in no-number.md 012-zero.md 12-Capital.md 12-x.txt 12.md 12-.md '12-a b.md' .hidden.md 'a=b.md'; do
    change "$name" '### Added' '' '- Fine.'
    refused "changes/$name:1" 'name it <issue or PR number>-<slug>.md'
    mv "changes/$name" "$BATS_TEST_TMPDIR/"
  done
  mkdir changes/12-folder.md
  refused 'changes/12-folder.md:1' 'make it a plain file'
  rmdir changes/12-folder.md
  ln -s README.md changes/12-link.md
  refused 'changes/12-link.md:1' 'make it a plain file'
}

@test "check refuses anything but entries under known headings" {
  change 1-x.md '### Added' '' '- Fine.' '' '### News' '' '- No.'
  refused changes/1-x.md:5 'one of these headings: Added, Changed, '
  change 1-x.md '## Added' '' '- No.'
  refused changes/1-x.md:1 'one of these headings'
  change 1-x.md '### Added' '- One.' '### Added' '- Two.'
  refused changes/1-x.md:3 'under it once'
  change 1-x.md '### Added' '' '### Fixed' '' '- One.'
  refused changes/1-x.md:1 'add an entry under this heading'
  change 1-x.md '### Added' '' '- One.' '' '### Fixed' ''
  refused changes/1-x.md:5 'add an entry under this heading'
  change 1-x.md '- One.' '### Added' '- Two.'
  refused changes/1-x.md:1 'start the file with a heading'
  change 1-x.md '### Added' '' '  indented first'
  refused changes/1-x.md:3 'before its indented lines'
  change 1-x.md '### Added' '' '- One' 'goes on.'
  refused changes/1-x.md:4 'indent its other lines'
  change 1-x.md '### Added' '' '- '
  refused changes/1-x.md:3 'start an entry with'
  : >changes/1-x.md
  refused changes/1-x.md:1 'write the entry, or remove the file'
}

@test "check refuses blank lines that would change how entries render, and CRLF" {
  change 1-x.md '### Added' '' '- One.' '' '- Two.'
  refused changes/1-x.md:4 'remove the blank line'
  change 1-x.md '### Added' '' '- One' '  ' '  goes on.'
  refused changes/1-x.md:4 'remove the blank line'
  change 1-x.md '### Added' '' '- One.' ''
  refused changes/1-x.md:4 'remove the blank line at the end'
  printf '### Added\r\n\r\n- One.\r\n' >changes/1-x.md
  refused changes/1-x.md:1 'plain line endings'
}

@test "check reports every bad file" {
  change 1-x.md 'no heading'
  change 2-x.md '### Added'
  run scripts/changelog check
  assert_failure 1
  assert_line --partial 'changes/1-x.md:1: '
  assert_line --partial 'changes/2-x.md:1: '
}

@test "check refuses anything written under Unreleased by hand" {
  changelog '### Added' '' '- By hand.' '' '## 0.1.0 - 2026-01-02' '' '- Old.'
  refused CHANGELOG.md:7 'move what is under Unreleased to a file in changes/'
  changelog '- By hand.'
  refused CHANGELOG.md:7 'move what is under Unreleased to a file in changes/'
  changelog '## Unreleased' '' '## 0.1.0'
  refused CHANGELOG.md:7 'only one ## Unreleased'
  printf '# Changelog\n\n## Unreleased\n' >CHANGELOG.md
  refused CHANGELOG.md:1 'put this line back'
  printf '# Changelog\n' >CHANGELOG.md
  refused CHANGELOG.md:1 'put back the ## Unreleased heading'
  mv CHANGELOG.md "$BATS_TEST_TMPDIR/"
  refused CHANGELOG.md:1 'the file is missing'
}

@test "release gathers the files by heading and number, above the older version" {
  change 10-a.md '### Fixed' '' '- Ten, fixed.' '' '### Added' '' '- Ten' '  goes on.' '  - A sub-point.'
  change 9-z.md '### Verified live' '' '- Nine, live.' '' '### Added' '- Nine.' '- Nine again.'
  printf '### Added\n\n- Nine, the other PR.' >changes/9-b.md
  run make --no-print-directory changelog VERSION=0.2.0
  assert_success
  assert_output --partial 'gathered 3 files into 0.2.0'
  run sed 's/^\(## 0\.2\.0 - \)[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]$/\1DATE/' CHANGELOG.md
  assert_output "$(printf '%s\n' '# Changelog' '' '## Unreleased' '' "$POINTER" '' '## 0.2.0 - DATE' '' \
    '### Added' '' '- Nine, the other PR.' '- Nine.' '- Nine again.' '- Ten' '  goes on.' '  - A sub-point.' '' \
    '### Fixed' '' '- Ten, fixed.' '' '### Verified live' '' '- Nine, live.' '' \
    '## 0.1.0 - 2026-01-02' '' '### Added' '' '- The first version.')"
  assert_equal "$(ls -A changes)" README.md
  assert_equal "$(LC_ALL=C ls -A)" "$(printf '%s\n' CHANGELOG.md Makefile changes scripts)"
  run scripts/changelog check
  assert_success
}

@test "the first release ends the file without a blank line" {
  changelog
  change 1-x.md '### Added' '' '- One.'
  run scripts/changelog release 0.1.0
  assert_success
  assert_equal "$(tail -n 3 CHANGELOG.md)" "$(printf '%s\n' '### Added' '' '- One.')"
  assert_equal "$(tail -n 1 CHANGELOG.md)" '- One.'
  run scripts/changelog check
  assert_success
}

@test "release changes nothing without a good, new version" {
  local version
  change 1-x.md '### Added' '' '- One.'
  # shellcheck disable=SC2016 # must reach the script as it is
  for version in '' 1.0 v1.0.0 01.0.0 1.0.0-rc1 '1.0.0; touch x' '$(touch x)'; do
    changes_nothing scripts/changelog release "$version"
    assert_output --partial 'three numbers'
  done
  changes_nothing make changelog
  changes_nothing make changelog 'VERSION=1.0.0; touch x'
  assert_output --partial 'three numbers'
  changes_nothing scripts/changelog release 0.1.0
  assert_output --partial 'already has 0.1.0'
}

@test "release takes a version that only looks like an older one" {
  changelog '## 1.0.01' '' '- Old.' '' '## 10000' '' '- Older.'
  change 1-x.md '### Added' '' '- One.'
  run scripts/changelog release 1.0.0
  assert_success
}

@test "release changes nothing with a bad change file, or with none" {
  changes_nothing scripts/changelog release 0.2.0
  assert_output --partial 'nothing to release'
  change 1-x.md '### Added' '' '- One.'
  change 2-x.md 'no heading'
  changes_nothing scripts/changelog release 0.2.0
  assert_output --partial 'changes/2-x.md:1: '
}

@test "a changes/ that is a link is refused, and what it points to is kept" {
  local out="$BATS_TEST_TMPDIR/outside" before
  mv changes "$out"
  ln -s "$out" changes
  change 1-x.md '### Added' '' '- One.'
  before="$(tar cf - -C "$out" . | cksum)"
  refused changes:1 'make it a plain folder'
  changes_nothing scripts/changelog release 0.2.0
  assert_output --partial 'make it a plain folder'
  assert_equal "$(tar cf - -C "$out" . | cksum)" "$before"
  [ -L changes ]
}

@test "check refuses a changes/ that is missing or a file" {
  mv changes "$BATS_TEST_TMPDIR/"
  refused changes:1 'make it a plain folder'
  : >changes
  refused changes:1 'make it a plain folder'
}

@test "release changes nothing when the sorted list isn't exactly the files" {
  local body bin="$BATS_TEST_TMPDIR/bin"
  mkdir "$bin"
  change 1-x.md '### Added' '' '- One.'
  change 2-x.md '### Added' '' '- Two.'
  for body in 'head -n 1; exit 1' 'cat; exit 1' 'head -n 1' 'head -n 1 | sed p'; do
    printf '#!/bin/bash\n%s\n' "$body" >"$bin/sort"
    chmod +x "$bin/sort"
    PATH="$bin:$PATH" changes_nothing scripts/changelog release 0.2.0
    assert_output --partial "can't sort the files"
  done
}

@test "release changes nothing when it can't tell whether the version is there" {
  local bin="$BATS_TEST_TMPDIR/bin" real
  real="$(command -v awk)"
  mkdir "$bin"
  change 1-x.md '### Added' '' '- One.'
  # Fails only for the check of the version, which is passed as v.
  printf '#!/bin/bash\n[[ " $* " != *" v=## "* ]] || exit 2\nexec %q "$@"\n' "$real" >"$bin/awk"
  chmod +x "$bin/awk"
  PATH="$bin:$PATH" changes_nothing scripts/changelog release 0.1.0
  assert_output --partial "can't read CHANGELOG.md"
}

@test "make hands the version to the script as it was typed" {
  local version
  change 1-x.md '### Added' '' '- One.'
  # shellcheck disable=SC2016 # make must not expand these
  for version in '$(shell touch x)' '$(error no)' '1.0.0$(EMPTY)'; do
    changes_nothing make changelog "VERSION=$version"
    assert_output --partial 'three numbers'
    changes_nothing env VERSION="$version" make changelog
    assert_output --partial 'three numbers'
  done
}

@test "this repo's own changelog passes" {
  run "$REPO_ROOT/scripts/changelog" check
  assert_success
}

@test "lint checks the changelog" {
  # CI's test jobs don't have lint's tools, and this repo has no cli/ for go to run.
  local tool bin="$BATS_TEST_TMPDIR/bin"
  mkdir "$bin"
  for tool in shellcheck shfmt gitleaks go; do
    printf '#!/bin/bash\n' >"$bin/$tool"
    chmod +x "$bin/$tool"
  done
  export PATH="$bin:$PATH"
  git init -q .
  run scripts/lint
  assert_success
  change 1-x.md 'no heading'
  run scripts/lint
  assert_failure 1
  assert_line --partial 'changes/1-x.md:1: '
  assert_line 'lint: the changelog needs fixing (above).'
}

@test "lint runs the check for new shell, and skips it without Go only outside CI" {
  local tool bin="$BATS_TEST_TMPDIR/bin"
  unset CI
  mkdir "$bin"
  for tool in shellcheck shfmt gitleaks; do
    printf '#!/bin/bash\n' >"$bin/$tool"
    chmod +x "$bin/$tool"
  done
  # Nothing else is on PATH, so that the machine's own Go isn't found.
  for tool in bash git grep head dirname awk; do
    ln -s "$(command -v "$tool")" "$bin/$tool"
  done
  git init -q .
  PATH="$bin" run scripts/lint
  assert_success
  assert_line 'lint: Go is not installed; skipping the check for new shell (CI runs it).'
  CI=true PATH="$bin" run scripts/lint
  assert_failure 1
  assert_line 'lint: Go is not installed, so the check for new shell cannot run; install it.'

  printf '#!/bin/bash\necho "go $*"\nexit 1\n' >"$bin/go"
  chmod +x "$bin/go"
  PATH="$bin" run scripts/lint
  assert_failure 1
  assert_line 'go run -C cli ./cmd/shell-growth'
  assert_line 'lint: the check for new shell failed (above).'
}
