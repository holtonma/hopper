# hopper's Go program

hopper moves from shell to Go one command at a time ([#56](https://github.com/holtonma/hopper/issues/56)).
This folder holds the commands that have moved: its own Go module, standard library only, and one
binary. `bin/hopper` is still the command everyone runs. `lib/hopper/go.sh` names the moved commands,
builds this program into the checkout's `.build/` when something here is newer than it, and hands
over to it.

## Packages

| Package | What it has |
|---|---|
| `main.go` | nothing but the call of `command.Run` |
| `internal/command` | the table of commands; a moved command is one line in it |
| `internal/run` | what every command shares: `Env` (where it reads and writes), exit codes, messages, the state folder |
| `internal/clock` | the time and waiting, replaceable in tests |
| `internal/lock` | the lock between processes, the same as `lock_take` in `lib/hopper/common.sh` |
| `internal/jsontext` | reading and printing JSON exactly as jq does |
| `internal/events` | the events log: `hopper events`, and `Append` for everything that writes to it |

There are three layers, and a package imports only from the ones below its own: `command`, then one
package per command group (such as `events`), then the shared ones. Command groups don't import each other, except
`events` for `events.Append`. That way steps that move different groups touch different folders.
What the next steps are expected to add, each in its own package:

| Step | Packages |
|---|---|
| #93 | `internal/gh` (the only one that starts `gh`), `internal/board` (the project's items), `internal/settings` |
| #94 | `internal/guard` |
| #95, #96 | `internal/queue`: the reading, then the writing commands |
| #97 | `internal/lane` |
| #98 | `internal/wake` |
| #99, #100 | `internal/train` |

## Moving a command

1. Write its package, with `Run(ctx, args, env) int`, and add it to the table in `internal/command`.
2. Add cases for it in `test/same-output/<command>.sh`: every option, error and odd input, and the
   `gh` writes over the test boards.
3. Add its name to `go_command` in `lib/hopper/go.sh`, and delete the shell version.
4. Run `scripts/same-output`. It compares this checkout with the commit where the branch left
   `origin/main`: output, exit codes, what was sent to `gh`, and the files left behind. Fix each
   difference, or name it in the case with `differs` and a reason, and put the result in the pull
   request.
5. The bats tests that run the command from outside must pass unchanged.

Shell code that still needs a moved part gets a command of its own in the table that `go_command`
doesn't name, like `events-append`.

## Rules

- The command line, JSON, exit codes, the events log, state files and locks don't change.
- The events log is never the basis for a decision. `rules_test.go` fails when a package other than
  `internal/events` names it, or when that package offers others a way to read it.
- Nothing here starts a process yet. The first package that needs to is the only one that may.
- Code that waits takes a context and a `clock.Clock`.
- Tests run at least 90% of each package's statements; `make test-map` checks that and the rest
  (see [map/README.md](../map/README.md#checks)).
