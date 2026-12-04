# Hopper

A queue of GitHub issues, across all your repos, that keeps feeding your coding agents.

Ideas for agent work tend to live inside Claude sessions and get lost between them. Hopper
keeps them as GitHub issues on one GitHub Project, in priority order. A new session starts
from the top of that queue, and when one issue is done the next one is ready.

It has two parts:

| | `hopper` CLI | `/hopper` skill |
|---|---|---|
| Job | Reads and changes GitHub state, the same way every time | Drives the CLI in conversation and makes the judgment calls |
| Used by | You in a terminal, Claude, scripts | Claude Code, in any repo |
| See the queue | `hopper list --label security --limit 5` | "Show me the next 5 security items" |
| Choose | `hopper next` | Offers the top items in a picker |
| Priority | `hopper move o/app#12 --before o/app#9`, `hopper set o/app#12 --priority P1` | "Bump the Gemini one above notifications" |
| Queue | `hopper queue add 9 12 14`, `hopper queue` | "Let's tackle the next 5" |
| Work | `hopper claim 12`, `hopper brief 12` | Checks the checkout, claims, plans from the brief |
| Finish | `hopper done 12 --pr 34` | Opens the PR with "Closes #12", offers the next issue |

## Install

Needs `gh` (logged in) and `jq`. Bash 3.2 or later (macOS's own is fine).

```sh
git clone https://github.com/holtonma/hopper && cd hopper
./install.sh                 # links ~/.local/bin/hopper and ~/.claude/skills/hopper
gh auth refresh -s project   # Projects need the project scope
hopper init                  # finds or creates the "Hopper" project and its fields
```

`hopper doctor` checks all of this and says how to fix what's wrong.

## Where the state lives

Everything is on GitHub, so it survives sessions and machines:

| What | Stored as |
|---|---|
| What's in the hopper | Items on one GitHub Project (it can hold issues from any repo) |
| Priority | Project field `Priority`: P0, P1, P2, P3 |
| Order within a priority | The board's own manual order (drag on GitHub, or `hopper move`) |
| Status | Project field `Status`: Todo, In progress, Needs you, In review, Done |
| The queue | Project number field `Queue` (1, 2, 3, ...; empty = not queued) |
| Kind (security, feature, ...) | Ordinary issue labels |

`hopper list` shows the backlog: P0 first, then P1 ... P3, then items with no priority, each
group in board order. Done and closed issues are left out unless `--all`. `hopper queue`
shows the queue in the order you chose. `hopper next` takes the first queued Todo item, or
the top Todo item of the backlog when nothing is queued.

The only local file is `~/.config/hopper/config`:

```
owner=<your login or org>        # written by hopper init
project=<project number>         # written by hopper init
root=~/git                       # where hopper where looks for checkouts (repeatable)
checkout.owner/repo=~/work/repo  # an exact path for one repo
```

`HOPPER_OWNER` and `HOPPER_PROJECT` override the first two.

## Commands

Run `hopper --help`, or `hopper COMMAND --help`. Issue refs are `12` or `#12` (in the
current repo) or `owner/repo#12`. Exit codes: 0 ok, 1 error, 2 usage, 3 nothing to do.

## With rex-pair

The CLI knows nothing about rex-pair. The skill does: in a rex-pair session it names the
review after the issue (`hopper-<repo>-<N>`, from `hopper review-id`), and it opens issues
from other repos in a fresh session with `rex-pair open "$(hopper where owner/repo)" --
"/hopper work owner/repo#N"`, so the implementer and the reviewer both work in that repo.

## GitHub API notes

Two behaviors this relies on, checked against a real throwaway project (2026-12-04):

- Adding options to the built-in `Status` field (and to an existing `Priority`) with
  `updateProjectV2Field`, passing the existing options with their IDs, keeps the values
  items already have.
- Reading items with `orderBy: {field: POSITION}` gives the board's manual order, and
  `updateProjectV2ItemPosition` changes it.

Both hold: after adding "Needs you" and "In review" to a Status field whose items were
Todo, In Progress and Done, every item kept its value and option ID; and position order
followed every `updateProjectV2ItemPosition` (top, and after a given item). The full CLI
flow (`init` twice, `add`, `set`, `move`, `list` filters, `queue`, `next`, `claim`,
`status --comment`, `brief`, `done`, `where`, `doctor`) was then run against a live project,
and the skill was run in a fresh rex-pair session: `/hopper`, "next 2 features", pick one,
claim, plan from the brief, one review round under the ID `hopper-hopper-2`.

## Development

```sh
make deps    # pinned bats into .deps/ (once)
make hooks   # lint + unit tests on every commit
make check   # lint and all tests; must pass before every commit
```

Tests never call GitHub: `test/fixtures/bin/gh` is a mock that answers each GraphQL
operation by name and records every call. See `CLAUDE.md` for the code rules.
