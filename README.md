# Hopper

**A queue of GitHub issues, across all your repos, that keeps feeding your coding agents.**

Ideas for agent work tend to live inside Claude sessions and get lost when the session ends.
Hopper keeps them as GitHub issues on one GitHub Project, in priority order. Every new
session starts from the top of the queue, and when one issue is done, the next is ready.

```
  issues from any repo ──▶  Hopper Project  ──▶  hopper next  ──▶  plan ▸ build ▸ PR
                           (priority, status,                          │
                            queue, board order)  ◀── hopper done ──────┘
```

Hopper has two parts:

- **`hopper`**: a small CLI (bash, `gh`, `jq`) that reads and changes the queue on GitHub.
  It works the same way for you in a terminal, for Claude, and for scripts.
- **`/hopper`**: a Claude Code skill that drives the CLI in conversation. It summarizes the
  backlog, offers a picker, reprioritizes, works an issue from claim to PR, and offers the
  next one.

## Quick start

You need [`gh`](https://cli.github.com) (logged in) and `jq`. Any bash from 3.2 up works,
including the one macOS ships.

```sh
git clone https://github.com/holtonma/hopper ~/git/hopper
cd ~/git/hopper && ./install.sh   # links ~/.local/bin/hopper and ~/.claude/skills/hopper
gh auth refresh -h github.com -s project   # in a normal terminal: GitHub Projects need this scope
hopper init                       # finds or creates your "Hopper" project and its fields
hopper doctor                     # checks everything; says how to fix what isn't right
```

Then fill it:

```sh
hopper add 12 14 --priority P1            # issues in the current repo
hopper add owner/other-repo#7             # or any repo
hopper add --repo owner/repo --open       # or every open issue of a repo
```

## Using it with Claude

Ask in plain words in any Claude Code session:

| You say | Claude does |
|---|---|
| `/hopper` or "what's next?" | Shows the next item and why it matters |
| "Show me the next 5 security items" | Lists the top 5 issues labeled `security`, one line each |
| "Let's tackle the next 3 features" | Offers a picker, then queues your picks in that order |
| "Bump the Gemini one above notifications" | Resolves both, confirms, then reorders |
| `/hopper work owner/repo#12` | Checks it's in the right repo, claims it, plans from the issue, builds it, opens a PR with `Closes owner/repo#12` |
| "Hold this until #9 ships" | Marks it as waiting for #9; it comes back to Todo by itself |
| "Clean up worktrees" | Lists the merged, clean, idle ones; removes them on your yes |
| "Park this, I'll answer later" | Posts the open question on the issue and marks it **Needs you** |

Before working an issue in a folder that isn't a clean starting point (uncommitted changes,
unpushed commits, or another branch), Claude says so and offers a fresh worktree for it
beside the checkout, on its own branch from origin's default branch. It never stashes,
switches or discards anyone's work.

When an issue is done, Claude offers the next one in a fresh session (recommended), in
this one, or not at all. It never starts the next issue without your OK.

## Using it from the terminal

```sh
hopper list                         # this repo's backlog: P0 first, then board order
hopper list --all                   # the whole board, every repo
hopper list --label security --limit 5
hopper queue                        # what you chose to do next, in your order
hopper queue add 9 12 14            # append to the queue
hopper next                         # this repo's next item: the queue first, then the backlog

hopper move 12 --before 9           # reorder (12 takes 9's priority)
hopper set 12 --priority P0

hopper claim 12                     # In progress, assigned to you
hopper brief 12                     # the issue and its comments, ready to plan from
hopper name 12                      # a short session name: repo-keywords
hopper checkout-state               # is this folder clean, on the default branch, pushed?
hopper worktree 12                  # a fresh worktree for #12 beside the checkout
hopper worktree prune               # which worktrees can go, and why the others stay
hopper status 12 needs-you --comment "Which API version?"
hopper hold 12 --until 9           # wait for other issues; --clear stops waiting
hopper done 12 --pr 34              # In review, off the queue, PR noted on the issue
hopper shipped 12 --commit abc1234  # it's live: Done, off the queue, SHA noted, issue closed
```

Inside a checkout, `list` and `next` show that repo's items (and say so); `--all` shows the
whole board, `--repo owner/repo` another repo, and `list --done` adds Done and closed items.
Outside a repo they show the whole board. The queue is always the whole board.

Issue refs are `12` or `#12` in the current repo, or `owner/repo#12` anywhere. Add `--json`
to `list`, `queue` and `next` for scripts. Run `hopper --help` or `hopper COMMAND --help`
for every option.

## Where the state lives

Everything is on GitHub, so it carries over between sessions and machines, and you can
see and edit it on the project board too:

| What | Stored as |
|---|---|
| The backlog | Items on one GitHub Project (it can hold issues from any repo) |
| Priority | `Priority` field: P0, P1, P2, P3 |
| Order within a priority | The board's own order (drag on GitHub, or `hopper move`) |
| Status | `Status` field: Todo, In progress, Needs you, In review, Done |
| Waiting for other issues | GitHub's own "blocked by" links between issues |
| The queue | `Queue` number field: 1, 2, 3, ... |
| Kind (security, feature, ...) | Your usual issue labels |

Closed issues count as Done. Archived items are hidden from lists.

The issue's open/closed state follows the Status. `hopper status REF done` and `hopper shipped`
close the issue as completed (`status ... --no-close` doesn't). Moving a closed issue back to
todo, in-progress or needs-you reopens it. `done --pr` leaves the issue open for the PR's
"Closes #N" to close. `shipped` treats an issue closed as "not planned" as closed: reopen it
first if it did ship.

**Waiting.** `hopper hold 12 --until 9` is for an item that needs nobody, only another issue to
ship first. It links the two on GitHub, and while #9 is open, #12 is listed as `Waiting for #9`:
`next` and lanes pass it by, and it isn't counted as needing you. When the last issue it waits
for closes, it is Todo again in its old place in the queue, and `hopper shipped` (or the train)
says so in a comment. To know:

- Closed is what counts, however it was closed. A release train's merge closes issues before its
  deploy is verified, so a lane may take the waiting item during the deploy. If the train is then
  reverted, its issues are reopened and the item waits again, but not if a lane already has it:
  it stays In progress.
- `hopper status 9 done --no-close` leaves #9 open, so #12 keeps waiting.
- "Blocked by" links you make on GitHub's page count too, for items in Todo.
- GitHub links only issues, so a pull request can't wait or be waited for.

GitHub Projects has built-in workflows that react to these events. "Item closed" sets Done,
which agrees with Hopper. "Item reopened" sets a Status of its own (often Todo) a moment after a
reopen, which can overwrite the Status Hopper just set. Turn it off, or point it at the value you
want, in the project's Workflows settings.

The only file you may want to edit is `~/.config/hopper/config`:

```ini
owner=your-login               # written by hopper init
project=3                      # written by hopper init
root=~/git                     # where to look for local checkouts (repeatable)
checkout.owner/repo=~/work/x   # an exact path for one repo
machine=mini                   # another machine for hopper desk brief, as ssh knows it (repeatable)
```

`hopper where` looks one level deep in each root for a folder whose `origin` is the repo.
Of several clones, the one named like the repo wins, else the first by name. A main checkout wins
over a linked worktree of it; a worktree is used only when there is no main checkout, and `where`
says so.

## Cleaning up worktrees

`hopper worktree prune` (this repo, `owner/repo`, or `--all`) lists the worktrees of your local clones and
says why each can go or stays. It changes nothing. `--remove PATH` removes one of them, after checking it again;
there is no way to remove several at once. It needs Go. One can go only when all of this holds:

- **Clean**: nothing uncommitted or untracked, no rebase or merge under way, no other checkout inside it
  (not in an ignored folder or `node_modules` either).
- **Nothing ignored that can't be rebuilt**: an ignored `.env`, `tmp/` or `dist/` keeps it, because git would delete
  it with the folder. Only `node_modules`, `.venv`, `vendor/bundle`, `__pycache__` and `.DS_Store` may go.
- **Merged and on GitHub**: its commit is in origin's default branch, or in a merged or closed PR of its
  branch (a squash merge too). An open PR of its branch, or of the branch it tracks, always keeps it.
- **Idle**: no file changed in the last 24 hours (`--older-than 12h`, `7d`).
- **Not in use**: no process has its folder open as its working directory (`lsof`), and no pane
  registered with `hopper wake` is there.
- **Not protected**: the main checkout, a release folder (`app-train`), a rex-pair lane (`app-lane1`), a
  locked worktree, and one whose issue is In progress or In review always stay.

What hopper can't find out (GitHub doesn't answer, `git fetch` fails, no `lsof`) is a reason to keep it. It never uses
`--force`, and deletes the branch with `git branch -d`, so git keeps a branch it can't see is merged (a
squash merge, usually). An entry whose folder is gone is listed and left alone, with what to do about it.

`hopper worktree prune --install` sets up a daily run at 9:00 that only lists, for every repo, and
records a `prunable` event, which the desk pushes to you (launchd on macOS; elsewhere it prints a
crontab line). `--dry-run` only shows it, and `--uninstall` removes the launchd agent; a crontab line you
delete yourself.

## With rex-pair

Hopper works on its own. If you use [rex-pair](https://github.com/holtonma/rex-pair), the
skill names each plan review after its issue (`hopper-<repo>-<N>`). It also opens issues
from other repos in a fresh session there, so Claude and the reviewer both work in the
right checkout, and names that session after the issue with `hopper name`
(`rex-pair open --name golfmajors-searchindexingsitemap ...`).

## Release trains

Pull requests can be hopper items too (`hopper add --repo o/app --dependabot` adds the open
Dependabot PRs). For repos that ship continuously, hopper has the safety floor for release
trains: a committed `.hopper/conductor.json` (`hopper train validate`), a departure gate that
checks each PR against rex-pair's own review records, CI and exclusions (`hopper train
check`), a kill switch (`hopper train stop`), and a Claude Code hook (`hopper train guard`, which needs Go)
so nothing merges, pushes to the default branch or deploys outside a train. rex-pair lanes
pick their next item with `hopper lane next OWNER/REPO --claim` and read their settings with
`hopper train settings`. Trains are built with `hopper train assemble` and departed with
`hopper train depart`, which merges, deploys, verifies, and rolls back and reverts on its own
when a check fails; a repo with nowhere to deploy yet can have trains that end with green checks on
its default branch (`"deploy": {"none": true}`); `hopper train next` says what to do now and `hopper events` logs it all.
`hopper report slow` says what slowed things down, by time lost, and the Reports tab of `hopper map` shows it
week by week and turns a cause into an issue.
The commands that read the board and the checkouts (`list`, `next`, `queue`, `brief`, `name`, `where`), those that
change the board (`add`, `set`, `move`, `claim`, `status`, `done`, `shipped`, `hold`), `worktree`,
the events, `train status`, `train report`, `train budget` and `map --json`, the checks of the settings file and so every departure need Go; hopper builds that part
on first use.
The hopper plugin (`/plugin marketplace add holtonma/hopper`) adds the guard and the
`/hopper:conductor` skill that runs a repo's trains unattended.
See [docs/conductor.md](docs/conductor.md).

`hopper map` opens a live, read-only view of every repo: its hopper, its platform of cars, its
trains and the commit that is live (it needs Go). `hopper map --lan` opens it to your phone too, behind a private link.
`hopper map install` keeps it running without a terminal. `hopper map --json` prints a snapshot of it. See
[docs/map.md](docs/map.md).

## Development

```sh
make deps     # fetch pinned test tools (once)
make hooks    # lint + unit tests on every commit
make check    # lint and the full test suite
```

Go is needed too: the tests run hopper's Go program. `make test-map` checks the Go code in `map/` and
`cli/`, and fails when the tests run less than 90% of a package's statements. While a command moves
from shell to Go, `scripts/same-output` runs the old and the new version on the same inputs and
compares everything they do; see [cli/README.md](cli/README.md). New behaviour is written in Go: `make lint`
fails when the shell code grows without a reason in [scripts/shell-growth/](scripts/shell-growth/README.md).

The tests never call GitHub. A mock `gh` answers each request and records it, so tests
check exactly what would be sent. The two GitHub API behaviors Hopper relies on were
verified against a live project: adding Status options keeps existing values, and item
position follows the board's manual order. See [CLAUDE.md](CLAUDE.md) for code rules
and [CHANGELOG.md](CHANGELOG.md) for changes; those not released yet are in [changes/](changes/).

## License

[MIT](LICENSE)
