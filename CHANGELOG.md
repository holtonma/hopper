# Changelog

## Unreleased

### Added

- The train guard is in Go and reads commands with a real shell parser (#94, part of #56), instead of
  matching text. **It now needs Go, and without a working build it blocks every command** where its hook
  is installed; `hopper doctor` says so.
  - It also sees commands inside `if`, `for`, `{ }`, functions and here-documents, behind `sudo -u`,
    `timeout`, `xargs` and `find -exec`, and more ways to name a repo, a remote or a branch.
  - A `git push` to an enabled repo, a `git`, `gh` or `hopper train` subcommand, or the program of a
    command about pushing or merging, must be written out: one in a variable is blocked.
  - Comments no longer count, and reading rex-pair's review records with `2>/dev/null` or `2>&1` is fine.
  - A crash, a kill, a hang or trains state that can't be read now blocks. Before, an empty `enabled`
    file, or `hopper train depart` with another command on the next line, let commands through.
- Trains run the repo's commands and git hooks with `HOPPER_SLOT=train` (#58), so a repo can give
  its train and each of its lanes their own test database or port. `docs/conductor.md` has
  examples, under "Tests that run at the same time".
- The move from shell to Go starts (#92, part of #56): `hopper events` and the writing of the
  events log are now in a Go program in `cli/`. hopper builds it on first use and again after an
  update, into the checkout's own `.build/`, so an update is still a `git pull`. **Go is now needed
  for `hopper events` and for the notifications of the conductor and the desk**; without it the
  other commands work and say that the event wasn't recorded. `hopper doctor` says whether it can
  be built. The options, output, exit codes and the log stay the same, but `--since` and `--wait`
  now take numbers with leading zeros as decimal, and a log that can't be read is an error.
- The shared core of the Go program, and the first train commands on it (#93, part of #56):
  `hopper train validate`, `train window` and `train settings`. **Go is now needed for these, and for
  `train enable`, `check`, `next`, `assemble` and `depart`**, which check the settings with the same
  rules; without it the settings count as broken and no train departs. `train status`, the status line and
  `hopper map --json` work without it. Output and exit codes stay the same, but settings with two JSON
  values or a NUL byte, with a list inside a window's `days`, or with a time zone file that isn't a
  zone or that counts leap seconds (`right/UTC`) are now refused. So are numbers that aren't plain whole
  numbers of at most 9 digits (`3.0`, `3e0`, `03`; **`trains.every_hours` can't be a fraction any more**), and
  settings nested more than 16 levels deep, and commands with a newline, a tab or another control character
  in a word: `["bash", "-c", "true\nfalse"]` ran as `bash -c true false`, so a failing test passed.
  A default branch with a `#`, `+` or `&` in its name now works.
- A car that a repo's exclusions keep off every train is parked for the owner, instead of staying
  In review unnoticed (#32): `hopper train assemble` sets its item to Needs you once, with a `Train
  exclusion:` comment and a `parked` event, when no work is left for its lane. `train next` says
  `assemble` for it, and assemble's JSON gains `parked`. With no desk running, the conductor pushes it.
- `hopper map` says what each car is, and shows what is moving (#111):
  - A car's tooltip opens at once, by pointer or keyboard, with the PR's title, its numbers and its state
    in words. The selected repo's card lists its travelling, ready and parked cars with their titles.
  - Only what hopper works on now moves: the track towards a train that departs, and the Platform while a
    train is assembled. Each train says its station and the time there, and `waiting` when no process
    works on it. Cars slide onto their train, and a shipped train runs to the terminus.
  - `hopper map --json` is format 2: cars have a `title`, a train's `cars` are objects instead of numbers,
    and `train.since`, `train.working`, `assembling` and `last_train.cars` are new. Restart a running
    `hopper map`, and reload its open tabs once.
  - New quiet events `busy` and `idle`: `train assemble` and `train depart` start and stop working.
- `hopper hold REF --until REF2 [REF3...]` (#74): an item that only waits for other issues is
  listed as `Waiting for #N` instead of Needs you. Lanes and `next` pass it by, and it is Todo
  again, in its old place, when the last of them ships; `shipped` and trains comment on it then.
  It is kept as GitHub's own "blocked by" links, so it works on existing boards, and a Todo item
  that already has such a link to an open issue now waits too. `hold REF --clear` ends it. `--json`
  output gains `waiting_for`, and `hopper map --json` gains `waiting` and `waiting_items`, which
  the map shows in grey.
- Pull requests as hopper items (#16): `add` takes a PR, `add --dependabot` adds the open
  Dependabot PRs, `list` shows `PR` and `kind`, `claim`/`status`/`done`/`shipped` work on
  PRs without closing or reopening them, `brief` shows a PR's branches and files, and
  `worktree` checks out a PR's own head branch.
- Release trains, the safety floor (#16): `hopper train validate` (`.hopper/conductor.json`),
  `train check` (the departure gate: which PRs are ready, from rex-pair's review records,
  CI, mergeability and exclusions), `train enable|disable|stop|start` (the registry and kill
  switch), `train window`, and `train guard`, a Claude Code PreToolUse hook. See
  `docs/conductor.md`.
- Release trains, departures (#17): `hopper train assemble` (a tested release branch of the
  ready cars, as a PR, with a plan for rex-pair to review the train), `train depart` (gate,
  review, CI, merge, deploy, verify; on a failed check it rolls back, reverts, stops
  departures and sends the cars back), `train next` (what the conductor should do now),
  `train status|report|abandon|bump|budget`, and `hopper events` (the log the conductor and
  desk push to the owner's phone). Settings gain `deploy.on_merge`, `deploy.rollback` (with
  `{sha}`), `deploy.timeout_minutes`, `ci.timeout_minutes`, `trains.review` and
  `trains.bump_after_failed`.
  `train assemble` also sends back to their lanes the cars whose required CI failed, so
  they don't sit In review forever.
- The hopper plugin and the conductor (#17): `/plugin marketplace add holtonma/hopper` gives
  the guard hook (it never fails open), a session-start line per enabled repo, and the
  `/hopper:conductor` skill, which runs one repo's trains unattended. `hopper train worktree`
  prints the release worktree to open it in, and `hopper train statusline` is a status line.
  `install-skill` records hopper's path in the config for the plugin.
- The owner's desk (#17): the `/hopper:desk` skill pushes hopper events to the owner's phone
  for every repo and records the owner's answers. `hopper status REF needs-you` records a
  `parked` event, `done` an `in-review` event, and `train stop` a `stopped` event; a log that
  can't be written never fails the command.
- `hopper wake` (#17): sessions stopped at a usage limit are resumed after the reset.
  `wake register` records a Rex pane, `wake run` (every 5 minutes from a launchd agent that
  `wake install` writes) notes the limit and sends `continue` once it has reset, with
  `paused` and `resumed` events for the desk.
- `hopper wake install` on Linux (#91) sets up a systemd user timer; before, it only printed a
  cron line. It says when lingering is off, since the timer then stops at logout, and when your
  crontab still runs `hopper wake run`. `uninstall` removes the timer. Without a systemd user
  session you still get the cron line. Only one `wake run` goes at a time now, so two at once
  can't both send `continue`. A relative folder in your `PATH` is written as an absolute one.
- Release trains, from the first real runs (#29):
  - A train whose finished deploy never shows its commit fails after
    `deploy.verify.grace_minutes` (new, default 3), not the whole `deploy.timeout_minutes`.
  - A merge by hand during a train's deploy no longer makes the train fail: depart deploys
    and verifies the newer commit that contains it. `train status` and a new `merging` event
    say when not to merge by hand.
  - `train assemble` fills the train from all ready cars, leaves out (instead of bumping) a
    car that conflicts only with another car of the same train, and sends back cars that
    conflict with the default branch, even when none is ready.
  - A reverted train's issues are reopened, so lanes can take them again.
  - `train next` looks again in 3 minutes while a car's CI is running (`pending_ci`).
- Release trains and a Mac that sleeps (#36):
  - When the deploy or rollback command fails, `train depart` first checks the workflow runs and
    `version_url`, and reverts only when the deploy really failed.
  - Waits try again after network errors, and time spent asleep doesn't count.
  - `train depart` keeps the Mac awake. `train next` waits, and `depart` refuses to merge, on
    battery power or with the lid closed and no display connected.
  - `train depart --train ID` checks a `revert-failed` train again; `--revert` merges its revert
    PR and `--redeploy` deploys it again.
- The environment a train needs, and a revert that can be pushed (#54):
  - `env` in `.hopper/conductor.json` names folders to put first on `PATH` (`path_prepend`) and
    variables (`set`). `train assemble` and `train depart` use it for the tests, the deploy,
    rollback and post-deploy commands, and git and its hooks. Names that look like secrets are
    refused, since the file is committed.
  - `train depart` checks before the merge that a revert could be committed and pushed from this
    session, hooks included. If not, nothing is merged, the train stays open, and a new
    `push-refused` event tells the owner.
- Where a train is, for the coming `hopper map` (#42): `train depart` keeps the time it came to
  each stop, writes a `stop` event for it, and the report says how long each stop took. A `ready`
  event says when a repo's number of ready cars changed. Neither is pushed to the owner's phone,
  and the desk waits only for the events it pushes.
- `hopper COMMAND --help` for an unknown command exits 2 instead of printing the full usage.
- `hopper queue add --front REF...` puts items first in the queue (#17).
- Who has what, and queue changes, for `hopper map` (#41): `claimed`, `queued` and
  `started` events, never pushed to the owner's phone, and a record of each claimed item's lane.
  `hopper claim` and `hopper lane next --claim` take `--lane NAME` (default: the rex-pair lane or
  the Rex pane). `hopper map --json` lists the claimed items that are still In progress under
  `lanes`. The desk waits only for the events it pushes.
- For contributors: `make test` runs the tests several at a time (#90), about a minute instead of
  eleven on 16 threads. `JOBS=N` sets how many; `JOBS=1` is one by one. It needs no new tool.
- For contributors: `map/`, the Go module behind `hopper map`. `make check` runs its checks through `make test-map` when Go is installed,
  and a `go` CI job runs them on macOS and Linux (#37). The checks are gofmt, `go vet`, race
  tests, staticcheck, govulncheck and a test that keeps the module free of dependencies, and
  the module needs Go 1.27.5, which Go 1.21 or later downloads by itself (#55).
- `hopper map --json [--repo O/R]` (#38): one JSON snapshot of every repo's hopper and release
  trains, from one board read and local state, including how many Todo items a lane could take
  and which labels hold the rest. See `docs/map.md`.
- `hopper map` is live (#43): the server follows the events log and sends each new event to the open
  pages, so trains move within about a second. The page reads the rest once a minute and after
  events instead of every 5 seconds, and background tabs read nothing. Its light turns amber when
  the live stream is down.
- `hopper map [--port N] [--no-open]` (#39): builds and starts a small read-only server on this
  machine and opens it in the browser: a transit map with a line per repo, its hopper, cars, train
  and live commit, with departures and the newest events (#67). The busiest repos come first and
  the quiet ones fold into one row; the order holds still while a line you clicked is selected
  (#71). It needs Go, and `hopper
  doctor` says whether it can run. `hopper map --json --board-max-age SECS` asks GitHub for the
  board at most once every SECS, also while GitHub fails.
- Lane selection (#21): `hopper lane next OWNER/REPO [--claim]` picks a lane's next item
  (bumped cars, the queue, `ready-for-claude`, then priority; skips `needs-owner`,
  `owner-task`, `store-release`, `wontfix` and anything not in Todo), with its Duet prep,
  owner answers and open PR, and claims it under a lock so two lanes never take the same
  item. `hopper train settings` prints the validated settings from the default branch.
  `worktree` on an issue with an open PR checks out that PR's branch.

- `hopper` CLI: `init`, `doctor`, `install-skill`, `list`, `next`, `queue` (show, add,
  rm, clear), `brief`, `where`, `add`, `set`, `move`, `claim`, `status`, `done`.
- `/hopper` skill for Claude Code: backlog and queue views, picking, reprioritizing,
  working an issue (checkout check, claim, plan, rex-pair review ID), parking an issue
  that needs a human, and chaining to the next one.
- `install.sh`, bats test suite with a mock `gh`, CI on macOS (bash 3.2) and Ubuntu.
- `hopper name REF`: a short session name from the issue title (`<repo>-<keywords>` within
  40 characters, else `<repo>-<N>`; always a valid `rex-pair open --name`); the skill names
  fresh sessions with it (#9).
- `hopper checkout-state [DIR]` (is a folder a clean place to start: default branch,
  nothing uncommitted or unpushed) and `hopper worktree REF` (a fresh worktree for an issue,
  on its own untracked branch from origin's default, the issue recorded). The skill checks
  the folder before claiming and offers a worktree instead of working on top of someone
  else's changes (#13).
- `hopper shipped REF [--commit SHA] [--comment TEXT]`: it's live. Done, off the queue,
  "Shipped in SHA" on the issue, issue closed. Each step is skipped when already done, so
  it is safe to run again (#10).
- hopper ships through its own release trains: `.hopper/conductor.json`, and a small GitHub
  Pages site (`/version`, `/health`) that the trains check after each deploy.
- Merge-only trains (#86), for a repo with nowhere to deploy yet: `"deploy": {"none": true}`. After
  the merge the train waits for the `ci.required` checks on the default branch instead of deploying.
  Green ships it; red reverts it and stops departures; checks that never ran stop departures and
  revert nothing, and the train goes on once they are green (or `train depart --train ID --revert`
  takes it out). A train or car that someone reverted by hand isn't shipped. `train check` refuses
  when a required check doesn't run on pushes to the default branch. `hopper shipped REF --commit SHA
  --merged` notes `Merged in SHA.` `hopper map --json` gains `merge_only`.

### Fixed

- `hopper status REF needs-you --comment` wrote no `parked` event when the comment couldn't be posted,
  so the desk never told the owner about an item that had already left the queue (#32).
- On Ubuntu 26.04, two lanes claiming at once could take the same item, and two event writers
  could write at once: its `mkdir` can report success to both, so hopper's locks no longer rely
  on that. With three or more lanes, clearing a dead lane's lock could let two in. A writer
  killed while appending an event no longer blocks every later event. `HOPPER_LANE_TRACE=<file>`
  records each step of the lane lock (#51, #27).
- `exclusions.dependabot_major: false` in `.hopper/conductor.json` was ignored, so major
  Dependabot bumps always parked (#17).
- On macOS, a deploy window's next opening could be off by up to a minute: the time was
  read with the current second filled in (#17).
- `train depart --redeploy` no longer rolls back a healthy deploy when `deploy.command` is `gh
  workflow run` with a workflow's name or ID, or with `--ref`: production changing to the train
  proves it. When production already shows the train, it refuses such a command and stops departures
  again. A redeploy script that fails is no longer taken for a success because another workflow's
  run succeeded (#53).
- `hopper wake` no longer types `continue` into a session that only mentions a usage limit, or that
  is working (#30). It wants Claude Code's limit banner right above an empty input box, unchanged on
  two runs, so a limit is noted about 5 minutes later than before. `wake_pattern` now replaces only
  the words a banner starts with. Limit words passed over are written to the log once.
- `hopper wake run` started inside a Rex session no longer unregisters panes of other sessions, and
  a Rex error no longer unregisters a pane. `wake register` refuses a block that doesn't exist, a
  reset with a date (`resets Nov 20 at 11pm`) is read, and `hopper wake log [-n N]` shows the log (#30).

### Changed

- The release folder, `<checkout>-train`, is a clone with its own `.git` folder instead of a git
  worktree, so every rex-pair reviewer can review trains in it (#28). An existing one becomes a
  clone in place when no train is open, and a broken one is moved aside and made again.
- `where`, and everything that looks for a repo's checkout, prefers the clone named like the repo
  over others beside it, such as `app-lane1`, and never picks a release folder (#28).
- A repo keeps one release folder: `train assemble` and `train worktree` refuse to use another
  while the one its last train used exists. `train enable` prints the checkout and the release
  folder it will use (#28).
- `train status` works out the deploy window now, from the settings last read, instead of
  repeating the last check's answer (#38).
- `status REF done` closes the issue as completed (`--no-close` keeps it open); moving a
  closed issue back to todo, in-progress or needs-you, or `claim`ing it, reopens it. `done
  --pr` says the issue stays open until the PR merges (#10).
- `list` and `next` show the current repo's items by default (with a note on stderr);
  `--all` shows the whole board. `next` skips queued items from other repos unless `--all`
  (#5).
- **Breaking:** `list --all` used to add Done and closed items; that is now `list --done`.

### Fixed

- `done` on an unqueued item no longer renumbers the rest of the queue (#10).
- `where` prefers a repo's main checkout over its linked worktrees (#6).

### Verified live

- `status done` closes the issue as completed; `status in-progress` reopens it, and the
  board still said In progress 12 s later (this board's "Item reopened" workflow didn't
  override it); `gh issue close` on a closed issue exits 0; `shipped --commit` posts the
  SHA and closes, and a second run says "already shipped" and changes nothing (#10).
- Adding Status options keeps existing values; position order follows moves; the full
  CLI flow works against a real project (see README, "GitHub API notes").
