#!/usr/bin/env bats
# `make test-map` (scripts/go-checks): the Go checks for map/ and cli/, skipped when Go isn't
# installed.
# Each test runs a copy of the files in a temp folder, with a PATH that holds only a fake go,
# so it never uses the machine's own Go or writes to the real .deps/. Bats itself runs with
# CI=true in CI, so setup unsets CI and the tests that want it pass it.

load '../helpers'

PROBE='build -race runtime/race'

setup() {
  use_temp_home
  unset CI GOOS GOARCH
  MAKE_BIN="$(command -v make)"
  BIN="$BATS_TEST_TMPDIR/bin"
  GO_LOG="$BATS_TEST_TMPDIR/go.log"
  FAIL="$BATS_TEST_TMPDIR/fail"
  REPO="$BATS_TEST_TMPDIR/repo"
  mkdir -p "$BIN" "$FAIL" "$REPO/scripts" "$REPO/map" "$REPO/cli" "$BATS_TEST_TMPDIR/cover"
  REPO="$(cd "$REPO" && pwd -P)"
  cp "$REPO_ROOT/Makefile" "$REPO/"
  cp "$REPO_ROOT/scripts/go-checks" "$REPO/scripts/"
  cp "$REPO_ROOT/map/go.mod" "$REPO/map/"
  cp "$REPO_ROOT/cli/go.mod" "$REPO/cli/"
  : >"$GO_LOG"
}

# A go that logs each call (one for another system starts with GOOS=... GOARCH=...), and "installs" tools that log theirs. `broken` makes one fail, and
# `covered` gives it packages with test coverage.
fake_go() {
  mkdir -p "$BATS_TEST_TMPDIR/goroot/bin"
  cat >"$BATS_TEST_TMPDIR/fake" <<FAKE
#!/bin/bash
# NAME ARGS...: log the call, then fail as the file for this call says.
call="\${GOOS:+GOOS=\$GOOS GOARCH=\${GOARCH:-} }\$*"
printf '%s|%s\n' "\$(pwd -P)" "\$call" >>"$GO_LOG"
file="$FAIL/\${call//\//_}"
[[ -f "\$file" ]] || exit 0
{ read -r status; IFS= read -r text; } <"\$file"
[[ -z "\$text" ]] || printf '%s\n' "\$text"
exit "\$status"
FAKE
  cat >"$BIN/go" <<GO
#!/bin/bash
case "\$*" in
  'env GOROOT') echo "$BATS_TEST_TMPDIR/goroot"; exit ;;
  'env GOVERSION') echo go9.8.7; exit ;;
  install*)
    "$BATS_TEST_TMPDIR/fake" "\$GOTOOLCHAIN" "\$@" || exit
    name="\${2##*/}" && name="\${name%@*}"
    /bin/mkdir -p "\$GOBIN"
    printf '#!/bin/bash\nexec "%s" %s "\$@"\n' "$BATS_TEST_TMPDIR/fake" "\$name" >"\$GOBIN/\$name"
    /bin/chmod +x "\$GOBIN/\$name"
    exit ;;
esac
"$BATS_TEST_TMPDIR/fake" go "\$@" || exit
module="\${PWD##*/}"
case "\$*" in
  'list -f '*) [[ ! -e "$BATS_TEST_TMPDIR/cover/\$module.packages" ]] || /bin/cat "$BATS_TEST_TMPDIR/cover/\$module.packages" ;;
  'test '*)
    for arg in "\$@"; do
      case "\$arg" in -coverprofile=*)
        echo 'mode: atomic' >"\${arg#*=}"
        [[ ! -e "$BATS_TEST_TMPDIR/cover/\$module" ]] || /bin/cat "$BATS_TEST_TMPDIR/cover/\$module" >>"\${arg#*=}"
        ;;
      esac
    done ;;
esac
GO
  printf '#!/bin/bash\nexec "%s" gofmt "$@"\n' "$BATS_TEST_TMPDIR/fake" >"$BATS_TEST_TMPDIR/goroot/bin/gofmt"
  chmod +x "$BATS_TEST_TMPDIR/fake" "$BIN/go" "$BATS_TEST_TMPDIR/goroot/bin/gofmt"
}

broken() { # "CALL" STATUS [OUTPUT]
  local call="${1/=.cover./=$REPO/.cover.}"
  printf '%s\n%s\n' "$2" "${3:-}" >"$FAIL/${call//\//_}"
}

# MODULE has a package NAME at example.com/PATH whose tests run RUN of TOTAL statements.
covered() { # MODULE NAME PATH RUN TOTAL
  printf '%s example.com/%s\n' "$2" "$3" >>"$BATS_TEST_TMPDIR/cover/$1.packages"
  {
    [ "$4" -eq 0 ] || printf 'example.com/%s/a.go:1.2,3.4 %s 7\n' "$3" "$4"
    [ "$4" -eq "$5" ] || printf 'example.com/%s/b.go:5.6,7.8 %s 0\n' "$3" "$(($5 - $4))"
  } >>"$BATS_TEST_TMPDIR/cover/$1"
}

make_map() { PATH="$BIN" "$MAKE_BIN" --no-print-directory -C "$REPO" "$@"; }

# A call made in cli/ starts with cli:, and one made outside both keeps its folder.
calls() { sed -e "s#^$REPO/map|##" -e "s#^$REPO/cli|#cli: #" -e "s#=$REPO/#=#" "$GO_LOG"; }

ran() { calls | grep -qxF -- "$1"; }

not_ran() { # `! ran` would not fail a test
  if ran "$1"; then
    printf 'should not have run: %s\n' "$1" >&2
    return 1
  fi
}

@test "test-map: without Go it says it skipped, and succeeds, also with CI set" {
  run make_map test-map
  assert_success
  assert_output 'test-map: Go is not installed; skipping the checks in map/ and cli/ (CI runs them).'
  CI=true run make_map test-map
  assert_success
  assert_output 'test-map: Go is not installed; skipping the checks in map/ and cli/ (CI runs them).'
}

@test "test-map: runs every check in order, in map/ then cli/, with pinned tools built by their Go" {
  fake_go
  CI=true run make_map test-map
  assert_success
  assert_equal "$(calls)" "go list -m
go $PROBE
gofmt -l .
go vet ./...
GOOS=linux GOARCH=arm go vet ./...
go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...
go list -f {{.Name}} {{.ImportPath}} ./...
go9.8.7 install honnef.co/go/tools/cmd/staticcheck@v0.8.2
staticcheck ./...
go9.8.7 install golang.org/x/vuln/cmd/govulncheck@v1.11.0
govulncheck ./...
cli: gofmt -l .
cli: go vet ./...
cli: GOOS=linux GOARCH=arm go vet ./...
cli: go test -count=1 -timeout 30m -race -coverprofile=.cover.cli ./...
cli: go list -f {{.Name}} {{.ImportPath}} ./...
cli: staticcheck ./...
cli: govulncheck ./..."
}

@test "test-map: a second run uses the tools already built" {
  fake_go
  run make_map test-map
  assert_success
  : >"$GO_LOG"
  run make_map test-map
  assert_success
  run calls
  refute_output --partial install
  assert_line 'staticcheck ./...'
  assert_line 'govulncheck ./...'
}

@test "test-map: a Go that can't use go.mod's version fails, and runs no check" {
  fake_go
  broken 'go list -m' 1 'go: go.mod requires go >= 1.27.5'
  run make_map test-map
  assert_failure
  assert_output --partial 'go: go.mod requires go >= 1.27.5'
  assert_output --partial 'or unset GOTOOLCHAIN=local'
  assert_equal "$(calls)" 'go list -m'
}

@test "test-map: a file that needs formatting fails, before vet" {
  fake_go
  broken 'gofmt -l .' 0 main.go
  run make_map test-map
  assert_failure
  assert_output --partial main.go
  assert_output --partial 'gofmt would reformat the files above'
  not_ran 'go vet ./...'
}

@test "test-map: gofmt itself failing fails, before vet" {
  fake_go
  broken 'gofmt -l .' 2
  run make_map test-map
  assert_failure
  assert_output --partial 'gofmt failed'
  not_ran 'go vet ./...'
}

@test "test-map: a go vet failure fails make, before the tests" {
  fake_go
  broken 'go vet ./...' 1
  run make_map test-map
  assert_failure
  not_ran 'go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...'
}

@test "test-map: code that 32-bit Linux can't compile fails make, before the tests" {
  fake_go
  broken 'GOOS=linux GOARCH=arm go vet ./...' 1 'cannot use stat.Ctim.Sec'
  run make_map test-map
  assert_failure
  assert_output --partial 'cannot use stat.Ctim.Sec'
  assert_output --partial 'go vet found problems on 32-bit Linux'
  ran 'go vet ./...'
  not_ran 'go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...'
}

@test "test-map: a failing race test fails, and is not run again without -race" {
  fake_go
  broken 'go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...' 1
  run make_map test-map
  assert_failure
  assert_output --partial 'go test failed'
  ran 'go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...'
  not_ran 'go test -count=1 -timeout 30m -coverprofile=.cover.map ./...'
  not_ran 'staticcheck ./...'
}

@test "test-map: no race support runs the plain tests locally, and fails in CI" {
  fake_go
  broken "go $PROBE" 2 'go: -race requires cgo'
  run make_map test-map
  assert_success
  assert_output --partial 'the race detector needs cgo and a C compiler; running the tests without it'
  ran 'go test -count=1 -timeout 30m -coverprofile=.cover.map ./...'
  not_ran 'go test -count=1 -timeout 30m -race -coverprofile=.cover.map ./...'
  : >"$GO_LOG"
  CI=true run make_map test-map
  assert_failure
  assert_output --partial 'go: -race requires cgo'
  not_ran 'go test -count=1 -timeout 30m -coverprofile=.cover.map ./...'
}

@test "test-map: the plain tests failing without race support fails" {
  fake_go
  broken "go $PROBE" 2
  broken 'go test -count=1 -timeout 30m -coverprofile=.cover.map ./...' 1
  run make_map test-map
  assert_failure
}

@test "test-map: a package below 90% coverage fails and is named, by whole statements (#92)" {
  fake_go
  covered map good good 9000 10000
  covered map near near 8996 10000 # go prints this as 90.0%
  covered map untested untested 0 3
  run make_map test-map
  assert_failure
  assert_output --partial 'near: tests run 8996 of 10000 statements'
  assert_output --partial 'untested: tests run 0 of 3 statements'
  refute_output --partial 'good: tests run'
  assert_output --partial 'below 90% test coverage'
  not_ran 'staticcheck ./...'
}

@test "test-map: main packages and those without statements need no coverage, and cli/ is checked too (#92)" {
  fake_go
  covered map main map 1 10
  covered map page page 0 0
  covered map good good 9 10
  run make_map test-map
  assert_success
  covered cli low low 8 10
  run make_map test-map
  assert_failure
  assert_output --partial 'low: tests run 8 of 10 statements'
}

@test "test-map: staticcheck findings fail, before govulncheck" {
  fake_go
  broken 'staticcheck ./...' 1 'main.go:1:1: unused'
  run make_map test-map
  assert_failure
  assert_output --partial 'main.go:1:1: unused'
  not_ran 'govulncheck ./...'
}

@test "test-map: a tool that can't be installed is skipped locally, and fails in CI" {
  fake_go
  broken 'go9.8.7 install honnef.co/go/tools/cmd/staticcheck@v0.8.2' 1 'no such host'
  run make_map test-map
  assert_success
  assert_output --partial 'staticcheck@v0.8.2 could not be installed; skipping it (CI runs it).'
  not_ran 'staticcheck ./...'
  ran 'govulncheck ./...'
  CI=true run make_map test-map
  assert_failure
  assert_output --partial 'no such host'
}

@test "test-map: govulncheck offline is skipped locally, and fails in CI" {
  fake_go
  broken 'govulncheck ./...' 1 'govulncheck: fetching vulnerabilities: Get "https://vuln.go.dev/index/modules.json.gz": dial tcp: lookup vuln.go.dev: no such host'
  run make_map test-map
  assert_success
  assert_output --partial "govulncheck can't reach its database; skipping it (CI runs it)."
  CI=true run make_map test-map
  assert_failure
  assert_output --partial 'no such host'
}

@test "test-map: govulncheck failing in any other way fails locally too" {
  fake_go
  broken 'govulncheck ./...' 1 "govulncheck: fetching vulnerabilities: invalid character 'b' looking for beginning of value"
  run make_map test-map
  assert_failure
  assert_output --partial 'invalid character'
  broken 'govulncheck ./...' 1 'govulncheck: loading packages: broken'
  run make_map test-map
  assert_failure
  assert_output --partial 'loading packages: broken'
}

@test "test-map: govulncheck finds the Go that map/ uses first on PATH, not an older one (#39)" {
  fake_go
  run make_map test-map
  assert_success
  local tool="$REPO/.deps/go/go9.8.7/govulncheck@v1.11.0/govulncheck"
  [ -x "$tool" ] || false
  # shellcheck disable=SC2016 # for the script to expand
  printf '#!/bin/bash\nprintf "%%s" "$PATH" >"%s"\n' "$BATS_TEST_TMPDIR/path" >"$tool"
  run make_map test-map
  assert_success
  [[ "$(cat "$BATS_TEST_TMPDIR/path")" == "$BATS_TEST_TMPDIR/goroot/bin:"* ]] || false
}

@test "test-map: a known hole fails, and says how to fix one in the standard library" {
  fake_go
  broken 'govulncheck ./...' 3 'Vulnerability #1: GO-2026-0001'
  run make_map test-map
  assert_failure
  assert_output --partial 'Vulnerability #1: GO-2026-0001'
  assert_output --partial 'raise the Go version in map/go.mod and cli/go.mod'
}

@test "make check runs the map checks" {
  run make_map -n check
  assert_success
  assert_output --partial 'scripts/go-checks'
}

@test "ci: the go job runs make test-map, and no job uses a self-hosted runner" {
  run sed -n '/^  go:$/,/^  secrets:$/p' "$REPO_ROOT/.github/workflows/ci.yml"
  # shellcheck disable=SC2016 # GitHub's syntax, not the shell's
  assert_output --partial 'name: go (${{ matrix.os }})'
  # Both systems, except on a push whose files already passed on a Mac (#247).
  # shellcheck disable=SC2016
  assert_line "        os: \${{ fromJSON(needs.plan.outputs.tested == 'true' && '[\"ubuntu-latest\"]' || '[\"macos-latest\", \"ubuntu-latest\"]') }}"
  assert_line '    needs: plan'
  # shellcheck disable=SC2016
  assert_line '    if: ${{ !cancelled() }}'
  assert_output --partial 'run: go version'
  assert_output --partial 'run: make test-map'
  run grep -rn 'self-hosted' "$REPO_ROOT/.github/workflows"
  assert_failure 1
}
