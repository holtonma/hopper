# hopper's Go program

hopper moves from shell to Go one command at a time ([#56](https://github.com/holtonma/hopper/issues/56)).
This folder holds the commands that have moved: its own Go module and one
binary, besides `cmd/shell-growth`, a check that `make lint` runs. `bin/hopper` is still the command
everyone runs. `lib/hopper/go.sh` names the moved commands, builds this program into the checkout's
`.build/` when something here is newer than it, and hands over to it.

## Packages

| Package | What it has |
|---|---|
| `main.go` | nothing but the call of `command.Run` |
| `internal/command` | the table of commands; a moved command is one line in it |
| `internal/run` | what every command shares: `Env` (where it reads and writes), exit codes, messages, the state folder |
| `internal/clock` | the time and waiting, replaceable in tests |
| `internal/lock` | the lock between processes, the same as `lock_take` in `lib/hopper/common.sh` |
| `internal/lanes` | the lane lock and the board lock, letting go of them at Ctrl-C, and the records of which lane has what |
| `internal/jsontext` | reading and printing JSON exactly as jq does |
| `internal/files` | writing a file all at once, the same as `publish` in `lib/hopper/common.sh` |
| `internal/proc` | starting other programs: the only package that may, with an argument list and a time limit |
| `internal/gh` | every call to GitHub: the only package that runs `gh` |
| `internal/refs` | `12`, `#12` and `owner/repo#12` |
| `internal/config` | reading `~/.config/hopper/config` |
| `internal/board` | the project: its fields, its items and their order |
| `internal/checkout` | where a repo is checked out here, the short name for work on an issue, and asking git about a checkout |
| `internal/candidates` | which items of the board a lane may take, their order and why, and what an item's comments say about that, for `lane next` and the desk brief |
| `internal/trainstate` | the release trains that are saved on this machine, and a repo's status, for `train`, the map and the desk brief |
| `internal/panes` | Rex: the registered panes, what is on a pane's screen, and what each is doing, for `wake` and the desk brief |
| `internal/notes` | a file of numbered notes, for `hopper desk note` and `hopper train note` |
| `internal/growth` | no command of hopper's: the check that its shell code doesn't grow, run by `cmd/shell-growth` |
| `internal/launchd` | installing and removing a launchd agent on macOS |
| `internal/mapserver` | the live map's server, built from `map/` into the state folder: where it is, and building it when it must be, for `map` and `doctor` |
| `internal/settings` | a repo's `.hopper/conductor.json`: the rules for it, and the deploy window |
| `internal/guard` | `hopper train guard`: which commands an agent may run. The only one that uses a library from outside, `mvdan.cc/sh`, to parse shell commands |
| `internal/events` | the events log: `hopper events`, `hopper lane collisions` and `hopper report slow` (with the issues made from a report, from `internal/gh`), `Append` for everything that writes to it, and a count for the status line |
| `internal/slow` | what `hopper report slow` calculates and prints, from events it is given |
| `internal/queue` | `hopper list`, `next`, `queue`, `brief`, `name` and `where`, and what changes the board: `add`, `set`, `move`, `claim`, `status`, `done`, `shipped`, `hold`, `queue add`, `rm` and `clear`, and `lane next`, whose claim is that of `claim` |
| `internal/worktree` | `hopper checkout-state`, `hopper worktree` and `hopper worktree prune` |
| `internal/slots` | the machine's build slots: taking one in line (trains first), letting go of it, and who holds and waits, for `slot` and the train's tests |
| `internal/slotrun` | `hopper slot run` and `status`, and `slot-exec`, with which `slot run` starts its command |
| `internal/machine` | reads the machine for `health`: load, pressure, free space and processes, from `/proc`; it runs nothing and changes nothing |
| `internal/health` | `hopper health`, `check` and `install`: the limits, the history of checks, and the events when a problem starts and ends |
| `internal/train` | `hopper train validate`, `window`, `settings`, `enable`, `disable`, `stop`, `start`, `check`, `next`, `status`, `report`, `budget`, `note`, `statusline`, `assemble`, `worktree`, `abandon`, `bump` and `followups`, the train's report (`train-write-report`, which depart uses), the gate that `check`, `next`, assemble and depart share (`train-gate`), and a repo's status for the map (`train-status`) |
| `internal/restart` | the record of each conductor and lane that hopper up reads: written by `wake register` and a lane's `lane next --claim` |
| `internal/up` | `hopper up`: after a restart, open again what Rex didn't resume, and tell what it did |
| `internal/wake` | `hopper wake` (usage limits, and a conductor's fresh context) |
| `internal/desk` | `hopper desk brief`, `note` and `cursor`, and `desk machine`, which a brief runs on the other machines over ssh |
| `internal/setup` | `hopper init`, `doctor` (which asks `internal/train` about each repo with trains, through the command table) and `install-skill` |
| `internal/livemap` | `hopper map`: its server, `--lan`, `--link` and `--new-token`, `map install` and `uninstall`, and `map --json`, the snapshot it draws |
| `internal/overview` | `hopper board` (#373): its loop, the only commands it runs (`fetch.go`, all of them hopper's own and read-only), and `board-pulls`, its one read of GitHub |
| `internal/screens` | the board's screens as lines of text, and its keys: no terminal, no Rex, no I/O |
| `internal/term` | an ordinary terminal for the board: raw keys, drawing only what changed, and putting the terminal back |
| `internal/rex` | everything the board knows of Rex, and what a native Rex block will need |

There are three layers, and a package imports only from the ones below its own: `command`, then one
package per command group (such as `events`), then the shared ones. Command groups don't import each other, except
`events`: for `events.Append`, `desk` runs `hopper events --end` with `events.Run`, only to check and save its cursor, and `livemap` hands the map's server the log's path (`events.DisplayPath`). That way steps that move different groups touch different folders.
What the next steps are expected to add, each in its own package:

| Step | Packages |
|---|---|
| #100 | the rest of `internal/train`: depart (#345, #346) |

## Reading GitHub

- Add a call to `internal/gh` in a file for your step (`gh/lanes.go`), as a method of `Client`. Send the
  same arguments as `lib/hopper/gh.sh` did: the tests compare them.
- Values are arguments of their own (`-f name=value`), never part of a query.
- A write goes through `write`, or `GraphQL` with a mutation: it is sent once, and a signal lets it finish.
- `board.Load` reads the whole project from GitHub each time and keeps nothing. Load it once per
  command, pass it on, and load it again after a write that the next step depends on.
- A list that GitHub didn't give whole is an error, never a shorter list: check the count or the next
  page's cursor, as `RunsSince` and `board.Load` do, and test it with a page that is cut off.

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

A moved subcommand is named with its command, as `train validate` is.

Shell code that still needs a moved part gets a command of its own in the table that `go_command`
doesn't name, like `events-append`, `train-settings-errors`, and what trains use to change the board
(`status-car`, `shipped-car`, `queue-add-quiet` and `add-quiet`), and `train-status`, which no shell names any more. The shell part of depart uses `train-gate` (what the gate found, with the
board it read) when it reverts, and `train-depart-merge` for everything up to the merge (#345): the check for a merge
before a crash, the gate, the push check, the review and its findings, CI and the merge. It runs in its own process
inside depart's train lock, and stops when depart is gone. The shell's `train_holder` stays until #346. The merge rules are only in Go
(`internal/train/mergerules.go` and `mergecar.go`): the gate asks whether they would solve a conflict, and assemble
merges with them, through the same code. `test/unit/merge_rules.bats` runs its conflicts through `train-rules-solve` and
`train-rules-finish`, and `test/unit/plugin.bats` reads the train's plan rule through `train-hold-rule`: commands that
only the tests use. Assemble, abandon and bump have their own Go copy of what depart still has in shell (the train lock and its notes,
the busy records, the train's environment, a bump, an abandon): the shell copies go with depart (#345, #346). The
train's report is only in Go: depart writes it with `train-write-report`, and `train followups` writes it again. A command of the settings runs through `train-exec`, which marks
the train lock as its own and then becomes the command, as the shell's subshell did.
`train statusline` never waits for a build (`cli_as_is` in `lib/hopper/go.sh`), and neither does `train status` with
`HOPPER_NO_BUILD=1`, which the plugin's session-start hook sets: they run the program that is there. `map-open` is for `hopper map` alone: started before
the map becomes its server, it opens the browser once the server answers.

`train stop` is the kill switch, so it is in shell too (`cmd_train_stop` in `lib/hopper/cmd_train.sh`), for when the
program isn't built, must be built again, or breaks off. `test/unit/cli_build.bats` compares the two. depart uses its
`write_stop` until #100.

## Rules

- The command line, JSON, exit codes, the events log, state files and locks don't change.
- The events log is never the basis for a decision, and neither is `hopper report slow`. `rules_test.go` fails when a package other than
  `internal/events` names it, or when that package offers others a way to read it, but for the count that only the status line may use and the path
  that only `hopper map` hands its server, which shows the log.
- Only `internal/proc` starts a process. Others give it the program's name, written out, and only
  `internal/gh` runs `gh`. `rules_test.go` checks both. hopper runs its own program with `Self` in `proc.Cmd`, and
  `proc.Exec` (the one `syscall.Exec`) is for `train-exec`, which becomes the train's test command, for `slot-exec`,
  which becomes the command that `hopper slot run` runs in a build slot, and for `proc.Become`, with which `hopper map`
  becomes its server. `proc.Start` starts a program that goes on alone (the map's browser opener). Only
  `internal/livemap` gives a `proc.Cmd` a `Path`, for its server, which isn't on PATH.
- Standard library only, but for `mvdan.cc/sh/v3` in `internal/guard`, which the owner allowed there alone.
  `rules_test.go` pins its version. To raise it, change `go.mod`, run `go mod tidy`, and keep only its own
  two lines in `go.sum`.
- `train guard` is not handed over like the others: `lib/hopper/guard.sh` runs the program and turns
  everything but a clean 0 into 2, because Claude Code goes ahead on any other exit code.
- Code that waits takes a context and a `clock.Clock`.
- Tests run at least 90% of each package's statements; `make test-map` checks that and the rest
  (see [map/README.md](../map/README.md#checks)).
