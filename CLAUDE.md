# hopper: guidelines for working in this repo

Hopper is a CLI (`bin/hopper`, bash + gh + jq, moving to Go one command at a time) and a Claude Code skill (`skill/hopper`)
that keep a queue of GitHub issues on one GitHub Project. This repo is **public**: every
pushed commit is published.

## Commands

- `make deps`: fetch pinned bats into `.deps/` (once).
- `make hooks`: turn on the pre-commit hook (lint + unit tests), once per clone.
- `make check`: lint plus all tests. It must pass before every commit and PR.
- `make test`: the bats tests, as many at a time as the machine has cores (16 at most).
  `make JOBS=4 test` sets how many, and `JOBS=1` runs them one by one.
  `make PART=2/4 test` runs one of 4 parts; CI does that on macOS, in 4 jobs, for a train's release PR and for `main`.
  An ordinary pull request gets a short Mac run instead: the Go tests, `/bin/bash -n` of every script, and the tests
  in `test/macos-tests` (#362); the label `full-mac-tests` asks for the full one. `RESULTS=FILE` writes what ran
  and how long it took, and `scripts/test-parts test FILE...` checks that the parts ran everything exactly once
  and lists the 10 slowest files. When a train's tests fail, `scripts/test` runs only the failed ones once more
  (`docs/conductor.md`, "Failed tests run once more").
- `make changelog VERSION=X.Y.Z`: gather the files in `changes/` into `CHANGELOG.md`, for a release only.

## Layout

- `lib/hopper/gh.sh` is the only file that runs `gh`. Project reads and writes are GraphQL
  with named operations (`query HopperX`, `mutation HopperX`); the mock answers by name.
- `lib/hopper/items.sh` loads the project once per run into `PROJECT` and answers
  questions about it with jq (`pj`). Ordering and filtering live there, not in GitHub's
  filter syntax.
- `lib/hopper/cmd_*.sh`: one file per command group.
- `cli/`: the Go module for the commands that have moved from shell (#56). `lib/hopper/go.sh` names
  them, builds the program into `.build/` and hands over to it. `cli/README.md` has the package
  layout and how to move a command. The help text stays in `bin/hopper`.
- `lib/hopper/guard.sh`: starts the train guard (`cli/internal/guard`). Every failure must end in exit 2:
  Claude Code goes ahead on any other code.
- `lib/hopper/events.sh`: how shell commands write to the events log, through the Go program.
- `map/`: the Go module for `hopper map`, standard library only. `make test-map` checks both modules.
  Its rules are under "Go" below.

## Code rules

- **No new shell.** Hopper becomes one Go program, and the shell only shrinks (#56). New behaviour is written in
  Go. A change to a command that is still in shell moves the part it touches when that is reasonable. Shell may
  grow only to fix a bug in a command that hasn't moved yet, or to hand a command over to Go. `make lint` fails
  when `lib/` and `bin/` have more lines than on the base branch, unless a new file in `scripts/shell-growth/` gives
  the reason (its README has the format). Tests in `test/` don't count.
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

## Go (`map/` and `cli/`)

- Standard library only, unless the owner agrees. A test fails if a `go.mod` gains anything. The one
  exception is `mvdan.cc/sh/v3`, pinned, which only `cli/internal/guard` may use (owner, 2026-12-12).
- At least 90% of a package's statements are run by its tests, aiming for 90 to 95%. Only `package
  main` is exempt, so it stays thin. `scripts/go-checks` fails below that.
- The events log is a record: nothing decides from it. Only `cli/internal/events` opens it
  (`cli/rules_test.go`), besides the map's display.
- In `cli/`, output, exit codes, state files and locks stay as the shell version had them.
  `scripts/same-output` compares the two before the shell version is deleted, in the same PR.
- One package runs outside commands (`internal/proc` in `cli/`). It takes an argument list, never a shell string, and
  always a context with a timeout.
- The map is read-only. The only commands it may run are `hopper map --json`, `hopper events` and
  `hopper report slow --json`, and tests prove it (`map/readonly_test.go` and `map/internal/hopper`).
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
- For any change a user would notice, add a file `changes/<issue or PR number>-<slug>.md`; its format is in
  `changes/README.md`. Never edit `CHANGELOG.md`: every PR would then conflict with every other, and
  `make lint` fails. Only `make changelog` writes it, in the PR for a release.
