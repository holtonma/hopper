# hopper: guidelines for working in this repo

Hopper is a CLI (`bin/hopper`, bash + gh + jq) and a Claude Code skill (`skill/hopper`)
that keep a queue of GitHub issues on one GitHub Project. This repo is **public**: every
pushed commit is published.

## Commands

- `make deps`: fetch pinned bats into `.deps/` (once).
- `make hooks`: turn on the pre-commit hook (lint + unit tests), once per clone.
- `make check`: lint plus all tests. It must pass before every commit and PR.
- `make test`: the bats tests, as many at a time as the machine has cores (16 at most).
  `make JOBS=4 test` sets how many, and `JOBS=1` runs them one by one.

## Layout

- `lib/hopper/gh.sh` is the only file that runs `gh`. Project reads and writes are GraphQL
  with named operations (`query HopperX`, `mutation HopperX`); the mock answers by name.
- `lib/hopper/items.sh` loads the project once per run into `PROJECT` and answers
  questions about it with jq (`pj`). Ordering and filtering live there, not in GitHub's
  filter syntax.
- `lib/hopper/cmd_*.sh`: one file per command group.
- `map/`: the Go module for `hopper map`, standard library only. `make test-map` checks it.
  Its rules are under "Go" below.

## Code rules

- **Bash 3.2 compatible.** No associative arrays, `mapfile`, `${x,,}`, namerefs, `|&`,
  `;&` or negative array indices. `#!/bin/bash`.
- `set -u` everywhere. Quote every expansion. Never use `eval`. Build commands as arrays.
- Issue text, titles and refs are data: they go into GraphQL only as `gh -f/-F` fields or
  through `jq --arg`, never pasted into a query or a shell command.
- `die` inside `$(...)` only leaves the subshell: follow such calls with `|| exit`.
  Call `parse_ref` in the main shell (it caches the current repo).
- Check every argument before the first write, so a bad ref changes nothing.
- Messages are one plain sentence that says what to do next.
- No personal paths, hostnames or secrets in any file. `make lint` checks this.

## Go (`map/`)

- Standard library only, unless the owner agrees. A test fails if `go.mod` gains anything.
- One package runs outside commands. It takes an argument list, never a shell string, and
  always a context with a timeout.
- The map is read-only. The only commands it may run are `hopper map --json` and
  `hopper events`, and tests prove it (`map/readonly_test.go` and `map/internal/hopper`).
- Every wait can be cancelled through its context. Code that depends on the time takes a
  clock, so tests don't sleep.
- No ignored errors. Messages are one plain sentence that says what to do next.
- Board text is data: set it with `textContent`, or render it with `html/template`.
- `main.go` only wires packages together.
- `scripts/go-checks` runs every check and pins the tools. CI stays on GitHub's hosted
  runners: this repo is public, so never use a self-hosted one.

## Tests

- Every behavior change comes with a bats test; every bug fix with a regression test.
- Tests use `use_temp_home` and `use_mock_gh` from `test/helpers.bash`; never the real
  `$HOME` or GitHub. Build project fixtures with `project_page` / `with_project`.
- Tests run at the same time as others (`scripts/test`): keep files under `BATS_TEST_TMPDIR`,
  get ports from `claim_port`, and don't expect anything to finish within a few seconds.
- Writes are checked by the exact variables sent (see `writes` in `test/integration/edit.bats`).

## Workflow

- Never commit to `main`. Use a branch and a PR, with CI green before merge.
- Update `CHANGELOG.md` (Unreleased) for any change a user would notice.
