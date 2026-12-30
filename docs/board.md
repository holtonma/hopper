# hopper board

`hopper board` shows every repo in work in one terminal pane, and lets you drill in to a repo's prioritized
list and to an item. It runs in any terminal, and in an ordinary Rex pane. It only looks: it changes nothing on GitHub, in
the queue, on the trains or in any session.

```sh
hopper board
```

## Screens

- **Home**: what needs you, first: a revert that failed, stopped departures (only you start them again),
  items with the status Needs you, parked cars with their reasons, and Todo items held for you by
  `needs-owner`, `owner-task` or `store-release`. Then one line per repo: its train (`go`, `wait`, `stop` or `off`, and the open train's phase), how
  many lanes are busy, and how many items are ready to take, in progress, in review and need you. The
  cursor starts on the first line. Needs you takes at most half the pane, so the repos stay in sight; when
  it leaves some out, its last line is `… and N more`, and Enter there opens **Needs you**.
- **Needs you**: all of it, scrolled like the other lists. Enter on an item or a parked car opens it; on a
  line about a repo (a failed revert, stopped departures, items held for you) it opens the repo.
- **A repo**: its trains, its items in `hopper list`'s order (priority, then board order) with priority,
  place in the queue (`Q1`), status and the lane that holds each, and its open pull requests with their
  checks, GitHub's review decision and, for a car, what the last train check said (ready, or parked and why).
  Enter on an item or a pull request opens it, and `a` opens all of the repo's open issues.
- **A repo's open issues**: all of them, also those that aren't on hopper's board, the newest first. Those on
  the board start with `*`, and show their priority and status. The line under the title always says what is
  filtered: `All 212 open issues · * on hopper's board (3)`, or `Label bug · search "colour" · 2 of 212 match`.
  `/` searches the number and the title as you type (`12` finds #12, #120 and titles with 12); while you type,
  every letter goes into the search, Backspace takes one back, Enter opens the line under the cursor, and Esc
  clears the search. `l` picks a label to filter by, from the labels of these issues, the most used first; `No
  label filter` clears it. The search and the label work together. Enter opens an issue's screen, `o` opens it
  in the browser, and Esc comes back to the same line with the same search and label. Esc clears the search
  first, and goes back to the repo after that.
- **An item**: an issue or a pull request: its title; whether it is open, and its status, priority, place in
  the queue and lane on hopper's board (or that it isn't on it); who opened it and when; its labels; its
  pull requests with their checks (the failing and pending ones by name) and review, or for a pull request
  its own checks; its text; and its 5 newest comments, the newest first. It scrolls.

Esc goes back to the screen before, with the cursor on the line it was on. A refresh keeps the cursor on
the same item or repo, also when lines come or go above it.


## Keys

| Key | Does |
|---|---|
| ↑ ↓, `k` `j` | move; on an item's screen, scroll |
| PgUp PgDn, Home End | a page; the first, the last |
| Enter | open the repo, the item or the pull request; on `… and N more`, all of Needs you |
| `a` | on a repo, all of its open issues |
| `/` | on the open issues, search as you type; Esc clears it |
| `l` | on the open issues, filter by a label |
| `o` | open the item or the pull request in the browser |
| Esc, Backspace | back to the screen before, where you were; on the open issues, the search first |
| `r` | read everything on the screen again now |
| `?` | the keys; any key closes it |
| `q`, Ctrl-C | quit |

## Where its data comes from

The board has no rules of its own for order or state: it runs hopper's own read-only commands, as hopper's
Go program, and shows what they print.

| Command | What for | When |
|---|---|---|
| `hopper map --json --board-max-age 999999` | the board as it was last kept, at once | at the start |
| `hopper map --json --board-max-age 55` | the repos, trains, lanes, counts and parked cars | right after that, on `r`, and every minute |
| `board-items` | the items, in `hopper list --all --json`'s order, from the board the map just used | after each of those |
| `board-pulls OWNER/REPO` | a repo's open pull requests | when its screen opens (kept for a minute), and on `r` |
| `board-item OWNER/REPO NUMBER` | an item's text, comments, pull requests, checks and review | when its screen opens (kept for a minute), and on `r` |
| `board-issues OWNER/REPO [CURSOR]` | a page of 100 of a repo's open issues, the newest first, with their labels | when its open issues are opened (kept for 2 minutes), on `r`, and every 5 minutes while they are on the screen |

`hopper map --json` keeps the board it read from GitHub in hopper's state folder (`map/board.json`: the
folder only you can open, the file only you can read; never in the trains folder), and asks GitHub again
only when that is more than 55 seconds old. That kept board is what makes the start fast: the board shows
it at once, with its age at the top (`board read 13:40, 25 min ago, reading…`), and reads it again behind
it. The very first time there is nothing kept, so the board says Loading… until GitHub has answered.
`board-items` prints what `hopper list --all --json` prints, from that kept board and never from GitHub, so
the list and the map agree and GitHub is asked for the board once a minute at most. One map read runs at a
time.

A repo's open issues are read only when you open them, one page of 100 after the other (one named GraphQL
query each, `query HopperBoardIssues`), and kept in memory while the board runs. The first time, the pages
show as they come (`Loaded 200 of 812, reading more…`). After that, a new read gathers its pages apart and
replaces the list only when it has them all, so the list never shrinks while it is read. The header says how
old they are (`issues read 14:05, 3 min ago`). One read runs per repo at a time. The board reads at most
10 pages, the newest 1000 issues; when GitHub has more, the screen says so (`Showing the newest 1000 of
1234; search and the label filter cover only these.`). Each issue's first 20 labels are counted.

When something can't be read, the board says so on the second line and keeps showing what it read before.

## Opening in the browser

`o` opens the item or the pull request on the screen, or under the cursor, in the browser. The board builds
the address itself, `https://github.com/OWNER/REPO/issues/N` or `/pull/N`, from the repo's name and the
number (never from what GitHub sent), and starts one program with it as its only argument, without a
shell: `open` on macOS, `xdg-open` elsewhere. It reads nothing, and its output goes nowhere. When there is
no browser (over ssh, on Linux without a display, or without the program), or it can't be started, the
board shows the whole address to copy instead, until the next key.

## The terminal

It works at 80 columns and in a small pane (20 by 4 at least), and without color (`NO_COLOR`, or
`TERM=dumb`): the line with the cursor always starts with `>`. Text from issues is shown without its
control characters and without whole escape sequences (colors, titles, links and the like). The terminal is put back as it was when the board ends: on `q`, Ctrl-C, a
`kill`, a closed terminal, or a crash. Only `kill -9` can't be caught; run `reset` after one.
