# hopper board

`hopper board` shows every repo in work in one terminal pane, and lets you drill in to a repo's prioritized
list. It runs in any terminal, and in an ordinary Rex pane. It only looks: it changes nothing on GitHub, in
the queue, on the trains or in any session.

```sh
hopper board
```

## Screens

- **Home**: what needs you, first: a revert that failed, stopped departures (only you start them again),
  items with the status Needs you, parked cars with their reasons, and Todo items held for you by
  `needs-owner`, `owner-task` or `store-release`. Then one line per repo: its train (`go`, `wait`, `stop` or `off`, and the open train's phase), how
  many lanes are busy, and how many items are ready to take, in progress, in review and need you.
- **A repo**: its trains, its items in `hopper list`'s order (priority, then board order) with priority,
  place in the queue (`Q1`), status and the lane that holds each, and its open pull requests with their
  checks, GitHub's review decision and, for a car, what the last train check said (ready, or parked and why).

The item's screen, opening in the browser, and all of a repo's issues with filter and search come later
([#373](https://github.com/holtonma/hopper/issues/373)).

## Keys

| Key | Does |
|---|---|
| ↑ ↓, `k` `j` | move |
| PgUp PgDn, Home End | a page; the first, the last |
| Enter | open the repo |
| Esc, Backspace | back to Home |
| `r` | read everything on the screen again now |
| `?` | the keys; any key closes it |
| `q`, Ctrl-C | quit |

## Where its data comes from

The board has no rules of its own for order or state: it runs hopper's own read-only commands, as hopper's
Go program, and shows what they print.

| Command | What for | When |
|---|---|---|
| `hopper map --json --board-max-age 55` | the repos, trains, lanes, counts and parked cars | at the start, on `r`, and every minute |
| `hopper list --all --json` | the items, in hopper's order, and those that need you | at the start, on `r`, and every 5 minutes |
| `board-pulls OWNER/REPO` | a repo's open pull requests | when its screen opens (kept for a minute), and on `r` |

The map's kept board means GitHub is asked for the board at most once a minute, shared with `hopper map`.
The top line says when the board was read. When something can't be read, the board says so on the second
line and keeps showing what it read before.

## The terminal

It works at 80 columns and in a small pane (20 by 4 at least), and without color (`NO_COLOR`, or
`TERM=dumb`): the line with the cursor always starts with `>`. Text from issues is shown without its
control and escape characters. The terminal is put back as it was when the board ends: on `q`, Ctrl-C, a
`kill`, a closed terminal, or a crash. Only `kill -9` can't be caught; run `reset` after one.
