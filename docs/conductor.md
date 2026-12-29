# Release trains: the safety floor

A **release train** merges a few finished pull requests (its **cars**) together, runs the
full test suite and CI on the combination, merges it into the default branch and deploys
it. A per-repo **conductor** session departs trains on a schedule (see [Departures](#departures)),
fed by rex-pair lanes that work hopper items (holtonma/rex-pair#42).

This page covers what hopper already does, the part the rest builds on:

- PRs as hopper items, so Dependabot PRs can be cars;
- the settings file, `.hopper/conductor.json`, `hopper train validate` and
  `hopper train settings`;
- `hopper lane next`: which item a lane takes next, claimed under a lock;
- `hopper train check`: which cars are ready, checked against rex-pair's own review records;
- the registry of conductor repos and the kill switch;
- `hopper train guard`: a Claude Code hook so nothing merges, pushes to the default branch
  or deploys except through `hopper train depart`;
- departures: `train assemble`, `train depart`, `train next` and the events log.

Only `hopper train depart` merges or deploys.

## PRs as items

`hopper add o/app#250` takes a PR as well as an issue, and
`hopper add --repo o/app --dependabot` adds every open Dependabot PR. `list` shows them as
`PR o/app#250` and `--json` gives `"kind": "pr"`. `claim`, `status`, `done` and `shipped`
work on PRs too; they never close or reopen one (a PR closes by merging). `brief` on a PR
shows its head and base branches and its changed files. `worktree` on a PR checks out the
PR's own head branch, so what the lane audits is exactly the PR head; PRs from forks are
refused. `worktree` on an issue that has an open PR (one that would close it, in the same
repo, not from a fork; the newest if there are several) checks out that PR's branch too, so
a lane fixing a bumped car works on its own PR instead of opening a second one. If GitHub
can't say whether there is such a PR, `worktree` stops rather than guess.

## The settings file

Each conductor repo commits `.hopper/conductor.json`. hopper reads it from GitHub at the
default branch, never from a working tree, so a car can't change the rules it is judged by.
`hopper train validate [FILE] [--json]` checks a file offline; unknown keys are errors. The rules are in
hopper's Go program, for every command that checks settings: `train validate`, `window`, `settings`,
`enable`, `check`, `next`, `assemble` and `depart` need Go, and so do `disable`, `start`, `status`, `report`, `budget`, `note`, and the
commands `hopper worktree`, `hopper lane next` and `hopper desk`. When it can't be built, the settings count as broken, so no train
departs. `train stop` always works: without Go, or when the program breaks off, hopper's shell does it. The
status line never waits for a build: it uses the program that is there, also after an update, and is empty without one.

```json
{
  "version": 1,
  "why": "Optional: a note to whoever edits this file.",
  "lanes":   {"count": 5, "reviewers": ["codex", "agy"]},
  "trains":  {"cars_per_train": 5, "every_hours": 3, "per_day": 10},
  "windows": {
    "timezone": "America/New_York",
    "open": [{"days": ["mon", "tue", "wed", "thu", "fri"], "from": "08:00", "to": "20:00"}],
    "blackouts": [{"from": "2027-04-08T07:00", "to": "2027-04-11T20:00", "why": "Masters"}]
  },
  "tests":   [["make", "check"]],
  "ci":      {"required": ["test", "lint"]},
  "deploy":  {
    "command": ["bin/deploy"],
    "verify": {"version_url": "https://app.example.com/version",
               "health_url": "https://app.example.com/health",
               "pages": ["https://app.example.com/"]}
  },
  "post_deploy": [["git", "-C", "~/jobs/app", "pull", "--ff-only"]],
  "exclusions": {
    "paths": ["app/auth/*", "app/payments/*"],
    "labels": ["needs-owner"],
    "markers": ["CONFIRM_PRODUCTION"],
    "migrations": {"paths": ["db/migrate/*"],
                   "forbid": ["drop ", "remove_column", "rename_column", "change_column"]},
    "dependabot_major": true
  },
  "guard":   {"block": ["kamal deploy"]},
  "notify":  {"push": true, "email_fallback": false}
}
```

Every number is a plain whole number of at most 9 digits: `3`, not `3.0`, `3e0` or `03`. Objects and lists are
nested at most 16 levels deep. Anything else is refused, because the tools that read this file don't agree on it.

| Field | Meaning and rule |
|---|---|
| `version` | must be 1 |
| `lanes.count` | lanes working items at once, 1 to 20 |
| `lanes.reviewers` | the [order of rex-pair's reviewers](#the-order-of-reviewers), for lanes and trains: one or more of `agy`, `agy-claude`, `claude` and `codex`, each once |
| `lanes.reviewer`, `lanes.fallback` | the older way to write the same list: the first reviewer, and a list of those after it (may be left out). Not together with `lanes.reviewers` |
| `trains.cars_per_train` | 1 to 20 |
| `trains.every_hours` | a whole number above 0 |
| `trains.per_day` | 1 to 50 |
| `windows.timezone` | a zone this machine knows, like `America/New_York`; not one with leap seconds (`right/...`) |
| `windows.open` | when trains may depart: days `mon` to `sun`, `from` before `to`, both `HH:MM` (`to` may be `24:00`). An overnight window is two entries. |
| `windows.blackouts` | no departures from `from` to `to`, local `YYYY-MM-DDTHH:MM` |
| `tests`, `post_deploy` | commands as lists of [words](#words-of-a-command); never run through a shell |
| `setup` | optional: commands like those of `tests`, which prepare the release folder: install packages or git hooks, say. They run before the `tests`, and also when the tests [are skipped](#when-a-cars-checks-are-reused). `[]` says that there is nothing to prepare |
| `env` | optional: the [environment](#the-environment) the repo's commands and git hooks need |
| `ci.required` | the check names that must be green on a car |
| `ci.optional_when_skipped` | optional: those of `ci.required` that also pass when GitHub reports them as skipped, see [Checks that skip themselves](#checks-that-skip-themselves) |
| `deploy.command` | the deploy command, as a list of [words](#words-of-a-command) |
| `deploy.none` | `true` for a repo with nowhere to deploy: see [Merge-only trains](#merge-only-trains). It stands alone in `deploy` |
| `deploy.verify` | `https://` URLs checked after a deploy |
| `exclusions.paths`, `exclusions.migrations.paths` | shell patterns; `*` matches across folders |
| `exclusions.markers`, `exclusions.migrations.forbid` | text matched without case |
| `exclusions.dependabot_major` | park major Dependabot bumps (default true) |
| `guard.block` | more command texts only `train depart` may run, besides `deploy.command` |
| `notify.push` | push notifications for this repo's events (default true); `email_fallback` is reserved |
| `deploy.on_merge` | optional: a workflow file (`deploy.yml`) that deploys by itself when the merge lands; depart waits for its run of the merge commit instead of running `deploy.command` |
| `deploy.rerun_failed_ci` | optional (default false), only with `deploy.on_merge`: when required CI fails on the merge commit while that workflow waits for it, re-run the failed jobs once. Needs `perl` on the machine that departs. See [the deploy stop](#hopper-train-depart) |
| `deploy.rollback` | optional: the command that deploys an earlier commit, with `{sha}` in its [words](#words-of-a-command). Without it, `deploy.command` is used when it has `{sha}` |
| `deploy.timeout_minutes` | optional, 1 to 180 (default 30): how long a deploy may take, and the wait for `version_url` after a rollback or a deployed revert. Time the machine spends asleep doesn't count, here or in `ci.timeout_minutes` |
| `deploy.verify.grace_minutes` | optional, 1 to 180 (default 3): how long `version_url` may lag once the deploy has finished (caches, the CDN) before the train fails. A `deploy.command` that only *starts* a deploy finishes at once: use `deploy.on_merge`, or a grace as long as the deploy |
| `ci.timeout_minutes` | optional, 1 to 240 (default 60): the wait for a release PR's required checks |
| `trains.review` | optional (default true): review each train with rex-pair before it departs |
| `trains.hold_on` | optional: what the review holds a train for, `"danger"` (default) or `"any"` finding (see [What holds a train](#what-holds-a-train)) |
| `trains.bump_after_failed` | optional, 1 to 5 (default 2): failed trains (train CI) before a car is bumped |
| `trains.reuse_checks` | optional (default true): a train of one car with the same files as the car [reuses its checks](#when-a-cars-checks-are-reused) |
| `trains.merge_rules` | optional: files whose simple conflicts hopper merges itself, see [Merge rules](#merge-rules) |

### Merge rules

Some conflicts between good cars need no judgment, like two new migrations that both changed the version
line of `db/schema.rb`. List such files, by their exact path, with a rule for each:

```json
"trains": {"merge_rules": {"db/schema.rb": "rails-schema"}}
```

| Rule | What it merges | What it leaves to the lane |
|---|---|---|
| `rails-schema` | both sides changed the version in `ActiveRecord::Schema[7.1].define(version: ...) do`: the higher one is kept | a conflict anywhere else in the file, and a version lower than before (a migration rolled back) |

There is no rule for changelogs: keep one changelog file per change instead, as
[`train assemble`](#hopper-train-assemble) says, and they never conflict.

- A car is merged by rule only when the rules solve **every** conflict it has. Otherwise it goes back
  to its lane or waits, as without rules. So does a car when either side added, deleted or
  renamed the file, renamed another file onto its path, or changed its mode.
- GitHub doesn't know the rules and says such a car conflicts. `train check` tries the merge in the
  local checkout, without touching its files, and calls the car ready when the rules solve it.
- The rules need git 2.38 or newer. With an older one they solve nothing, and the car is sent back or waits.
- The `tests` run on the result. No car's own audit saw the merged lines, so the train's review must:
  `merge_rules` with `trains.review: false` is an error. The release PR, the train's plan and the
  merge commit name the files.
- Update hopper on the machine that runs the trains before adding this key: an older hopper says it
  is unknown, and nothing departs.

### Checks that skip themselves

A repo can split its CI into a fast gate that runs on every PR, and heavy jobs that run only when their files change.
Require both, and say which ones may be skipped:

```json
"ci": {"required": ["test", "android"], "optional_when_skipped": ["android"]}
```

The job has to be skipped by its own `if:`, for example after a job in the same workflow that looks at the paths:

```yaml
on: pull_request
jobs:
  changes:
    runs-on: ubuntu-latest
    permissions: {contents: read, pull-requests: read}
    outputs:
      android: ${{ steps.filter.outputs.android }}
    steps:
      - uses: dorny/paths-filter@v3
        id: filter
        with:
          filters: |
            android: ['android/**']
  android:
    needs: changes
    if: needs.changes.outputs.android == 'true'
    runs-on: ubuntu-latest
    steps: [...]
```

- **Not with `paths:` on the workflow** (`on.pull_request.paths`). GitHub then never creates the check, so hopper can't
  tell it from one that hasn't started, and the car waits. `train check` says so when a listed check is missing entirely.
- **Not with an `if:` on a matrix job.** Skipped, it is one check without the matrix values, so names like
  `test (ubuntu-latest)` are missing. Put the `if:` on its steps, or require a job that isn't a matrix.
- Only `skipped` counts as passing. A listed check that failed, was cancelled, is neutral or never started still blocks.
- GitHub also skips a job when one that it `needs` failed. So a skip counts only when no other check failed or was
  cancelled, and reads as pending while others are unfinished: on a PR any other check, and after a
  [merge-only](#merge-only-trains) train's merge those of the same workflow run. On a PR with over 100 checks hopper
  doesn't see them all, and no skip counts.
- The same holds for a car, the release PR, a revert PR and the merge commit of a merge-only train.
- A train that [reuses its car's checks](#when-a-cars-checks-are-reused) takes over the skip too: to it, the car's
  listed check passed.
- A [merge-only](#merge-only-trains) repo needs these checks on the default branch as well: add
  `push: {branches: [main]}` under `on:`, and an `actions/checkout` step before the filter, which reads git there.
- Don't list the repo's main tests: most changes touch what they test.
- Update hopper on the machine that runs the trains before adding this key: an older hopper says it
  is unknown, and nothing departs.

### Words of a command

A word in `setup`, `tests`, `post_deploy`, `deploy.command` or `deploy.rollback` can't have a newline, a tab or
another control character. Put a command of several lines in a script, and run that.

### Merge-only trains

A new app in development or a library may have nowhere to deploy yet. Say so:

```json
"ci":     {"required": ["test", "lint"]},
"deploy": {"none": true}
```

Everything before the merge is the same: the gate, the reviews, the train's tests, CI on the release
PR, the exclusions, the window and the daily limit. After it, the train waits for the `ci.required`
checks **on the merge commit, on the default branch**, for at most `ci.timeout_minutes`:

- **Green:** the train shipped. Its items are Done with the comment `Merged in <sha>.`, and
  `post_deploy` commands still run. Events, reports and the map say merged, never live.
- **Red** (a required check ran and failed): the train is reverted by a PR that merges once its own
  checks are green, the repo is stopped and the cars go back to their lanes: `reverted`. When that PR
  can't merge it is `revert-failed`, since the default branch still holds the train.
- **Nothing proven** (no runner, a spending limit, a cancelled check, a skipped one that [may not be](#checks-that-skip-themselves), no answer in time):
  nothing is reverted. The repo is stopped, the owner gets a `stopped` event, and the train stays
  open. Fix what it names, then `hopper train start` and `hopper train depart` look again. If a check
  never ran at all, push a commit that runs it or correct `ci.required`: from then on the train uses
  the `ci` settings committed on the default branch. Or take the train out with
  `hopper train depart OWNER/REPO --train ID --revert`.

When the default branch has moved on and still contains the train, the newer commit's checks count
too: a newer push may have cancelled the train's, or brought the fix. A skipped check never counts there: it only says
that the newer push didn't touch its files. A train that someone reverted by
hand is recorded as `reverted`, never as shipped. A single car reverted by hand goes back to its lane
and the rest ships. Hopper knows a revert by the text that git and GitHub's Revert button write
(`This reverts commit …`, `Reverts owner/repo#N`), so keep it in the commit message. A
default branch that was force-pushed back to before the train counts as a revert too.
Depart looks for reverts again when it goes on with a train that was cut off after its checks were
green. A newer commit's checks count only while that commit is on the default branch: when a
force-push takes it away, the merge commit's own checks are looked at again.

The required checks must run on pushes to the default branch, not only on pull requests.
`hopper train check` reads the branch's latest commits and refuses when one never does, because the
train would wait for nothing.

`none` can't be combined with the other `deploy` settings, and leaving `deploy` out is an error, so
no repo gets merge-only trains by accident. **When the repo gets somewhere to deploy,** replace `none`
with the real settings, like any other settings change. A train that is already open finishes as
merge-only, or is abandoned first.

### The environment

A conductor session may not have the tools on `PATH` that the repo's tests, deploy or git hooks
need. Name them:

```json
"env": {
  "path_prepend": ["~/.asdf/shims", "~/.asdf/bin"],
  "set": {"ANDROID_HOME": "~/Library/Android/sdk"}
}
```

- `path_prepend` is a list of folders put first on `PATH`, in this order. Each starts with `/` or
  `~/`. Prefer a version manager's shims to a folder with a version in its name, so the version
  still comes only from `.tool-versions`. Shims need the version manager itself on `PATH` too.
- `set` is names and values, one line each. A leading `~` is the home folder.
- `train assemble` and `train depart` use it for everything they run in the release folder:
  `tests`, `deploy.command`, `deploy.rollback`, `post_deploy`, and git with its hooks and filters.
  A train keeps the settings it was assembled with, also for its revert. hopper itself doesn't
  use it, nor does `train worktree`, which reads no settings.
- **No secrets.** The file is committed, and may be public. Names that end in `_KEY` or `_TOKEN`,
  or contain `SECRET`, `PASSWORD`, `PASSWD` or `CREDENTIAL`, are refused. Keep secrets where the
  commands can read them themselves.
- `PATH` (use `path_prepend`), `HOME`, `HOPPER_*`, `GH_*`, `GIT_*`, `XDG_*`, `LD_*`, `DYLD_*` and
  the shell's own names are refused too. hopper sets
  [`HOPPER_SLOT`](#tests-that-run-at-the-same-time) itself.
- The folders are those of the machine that runs the trains. There is no setting for a second
  machine.

`{sha}` is the only placeholder. The guard blocks a command with a placeholder by its words
before the placeholder, without trailing flags: `gh workflow run deploy.yml -R o/app -f
sha={sha}` is blocked as `gh workflow run deploy.yml -R o/app`.

`hopper train window FILE --at EPOCH` prints `open` or `closed: <reason>` for a moment in
time. It's for tests and for trying out a window; `train check` always uses the real clock.

`hopper train settings [OWNER/REPO] [--json]` reads the file from the default branch on
GitHub and validates it: `--json` gives `{repo, branch, settings}`, so rex-pair can read
`lanes`. There `lanes.reviewers` is always the whole order, whichever way the file has it, and
`lanes.reviewer` and `lanes.fallback` say the same for a rex-pair that doesn't know it yet. Missing, unreadable or invalid settings exit 1. It doesn't need the repo enabled.

### Tests that run at the same time

A repo's lanes and its train run tests on one machine at the same time. When they share a test
database, a port or a cache, they break each other's runs, and a good car gets bumped. So each has a
name, its slot, in `HOPPER_SLOT`:

- **The train's is `train`.** hopper sets it, with or without `env`, for everything that `train
  assemble` and `train depart` run in the release folder: the commands, and git with its hooks.
- **A lane's is `lane1`, `lane2` and so on.** hopper doesn't start lanes, so whatever starts one
  sets it. rex-pair gives its lanes their number in `REX_PAIR_LANE`. While it doesn't set
  `HOPPER_SLOT` too, the script that runs the repo's tests can do it:

  ```sh
  if [ -n "${REX_PAIR_LANE:-}" ] && [ "${HOPPER_SLOT:-}" != train ]; then
    export HOPPER_SLOT="lane$REX_PAIR_LANE"
  fi
  ```

The repo decides what the name means; one that ignores it still collides. A database, in a Rails
app's `config/database.yml`:

```yaml
test:
  database: app_test<%= "_#{ENV["HOPPER_SLOT"]}" unless ENV["HOPPER_SLOT"].to_s.empty? %>
```

The tests' own setup must create that database when it isn't there. A port, in a
shell script:

```sh
case "${HOPPER_SLOT:-}" in
  train) port=4001 ;;
  lane[0-9]*) port=$((4001 + ${HOPPER_SLOT#lane})) ;;
  *) port=4000 ;;
esac
```

Deploy commands see the name as well, so use it only in what the tests read.

### Build slots: heavy runs on one machine

Lanes and trains of every repo share the machine they run on. A few heavy runs at once (whole test suites,
release builds, `cargo test`, `just verify`) can stall its disk and slow every lane to a crawl. Build slots
limit how many go at once:

```sh
hopper slot run -- make check      # waits for a free slot, then runs make check in it
hopper slot status [--json]        # who holds each slot, for how long, and who waits
```

- **What takes a slot.** A lane runs each heavy command through `hopper slot run -- COMMAND`. A short test of
  one file doesn't need one. `slot run` ends as the command did, and passes its input and output through.
  It stops a command that runs longer than 24 hours.
- **How many.** `slots=N` in the machine's own `~/.config/hopper/config` (1 to 64), never in a repo. Without
  it, 3.
- **The line.** With every slot held, `slot run` says so once and waits. Ctrl-C leaves the line. Trains go
  first: `train assemble` takes a slot for the train's tests, ahead of every lane that waits, but never takes
  one from a run that holds it. Among the others, whoever came first goes first.
- **A holder that dies frees its slot,** even after `kill -9`: a slot is a lock on a file in hopper's state
  folder, which the system lets go of when its process ends. When `slot run` itself is killed that way, the
  command it started may go on without a slot.
- **Inside a slot**, a command gets the slot's number in `HOPPER_BUILD_SLOT`, and a `hopper slot run` in it
  runs at once, in the same slot. `HOPPER_BUILD_SLOT` is not `HOPPER_SLOT` (above), which names a train's or a
  lane's test database.
- **One user.** The slots are in that user's state folder (a `slots` folder in hopper's), shared by all their
  checkouts and repos. Lanes that run as other users have slots of their own.
- **What it can't see.** Slots count only the runs that ask for one. The machine's health check (below)
  measures the whole machine.

### Machine health: one event when a problem starts, one when it ends

Slots limit the runs that ask for one. The health check watches the whole machine, and tells the desk when
the lanes on it have a problem, naming the lane behind it:

```sh
hopper health [--json]              # the machine now, the problems that are open, and the build slots
hopper health check                 # measure once; one event for each problem that started or ended
hopper health install [--dry-run]   # run the check every minute (uninstall takes it away)
```

- **What it measures.** The load (the last minute's average) and the thread count; how much of the last
  minute something waited on the disk, CPU or memory (Linux's `/proc/pressure`, `some`, avg60); the free
  space of the filesystems of HOME, each `root=` folder, the temporary folder and every `health.disk=PATH`;
  and its processes, to name who used the CPU and the disk since the last check. On macOS only free space is
  measured.
- **When it is a problem.** The limits are the machine's own, in its `~/.config/hopper/config`, never in a
  repo. Without them, these:

  | Problem | Starts at | Keys |
  |---|---|---|
  | Waiting on the disk | 40% of the time for 5 minutes | `health.io=40`, `health.io_minutes=5` |
  | Load | 2 × the thread count for 10 minutes | `health.load=2`, `health.load_minutes=10` |
  | Free space | warn under 15%, urgent under 5% | `health.disk_warn=15`, `health.disk_urgent=5` |
  | A long-running job | 2 hours, while it is busy | `health.long_minutes=120` |

- **For N minutes** means the checks of the last N minutes were all at or over the limit, with none missed:
  after a gap of over 3 minutes between checks, the count starts again, and one spike is never a problem. A
  problem ends at the first check under the limit. Free space is a problem at once, and it has one more event
  when it turns urgent.
- **A job** is a process that an agent session started (`claude`, `codex`, `gemini`, `agy`, `opencode`, and
  any `health.agent=NAME`), with what it started in turn. Its lane comes from its environment. It is a
  problem once it has run longer than the limit and still used a tenth of a CPU since the last check, so the
  helpers that sit idle in a pane for days are not. It ends when the job's first process does, even if its
  agent ended first.
- **Events.** `health` when a problem starts (or turns urgent) and `health-cleared` when it ends, never more
  while it stays open. Each names the machine, and has `measure` (`load`, `io`, `disk` or `long`), `level`,
  `value` and `limit`; load and io events also have `top`, the three jobs or processes that used the most,
  with their lane, command, folder and share. The check keeps what it needs between runs in hopper's state
  folder, never in the events log.
- **Read-only.** It never stops a process and never deletes a file: what to do is the owner's call, and a
  lane stops only its own work. The package that measures runs no program and changes no file, and a test
  proves it.
- **Installing it.** On macOS, `install` sets up a launchd agent. On Linux it prints a systemd user service and
  timer, to save and enable as it says. The desk only hears the events of its own machine (#72).

### Failed tests run once more

A test that depends on time can fail because the machine is busy, and then a good car gets bumped. So
when a train's tests fail, hopper can have the failed ones run once more before it blames a car. Only the
script that runs the repo's tests knows which failed, so it has to help. One that ignores this keeps
today's behavior: a failure bumps the last car at once.

- **The first time**, `HOPPER_FAILED_TESTS` names an empty file. When nothing but tests went wrong, write
  each failed test there, one per line, in any form the script can read back. After any other problem,
  leave it empty.
- **The second time**, `HOPPER_RETRY_TESTS` names that list, and `HOPPER_FAILED_TESTS` isn't set. Run only
  those tests, one at a time, and fail when one of them is skipped. Run as usual whatever the first time didn't get to: hopper runs the same
  command again, so in `make check` the steps after the tests still have to pass.

With a test program of your own, whose options here are only examples:

```sh
if [ -n "${HOPPER_RETRY_TESTS:-}" ]; then
  bin/run-tests --one-at-a-time --only-those-in "$HOPPER_RETRY_TESTS"
else
  bin/run-tests --write-failed-to "${HOPPER_FAILED_TESTS:-/dev/null}"
fi
```

hopper's own is [`scripts/test`](../scripts/test).

Each command of `tests` gets one such retry for each set of cars, and none when over 20 tests failed. If it
passes, the train goes on, and the tests are listed as flaky in assemble's output (`flaky_tests`) and
in the train's report: fix them. If it fails, the last car is bumped. Only `tests` commands get these
names.

When the tests fail, hopper keeps their whole log, in `test-logs/` in the repo's trains folder (the newest 30), and
says where on stderr. The bump's comment names the tests that failed, from the first run's list (up to 30 of them),
then the log's last 40 lines, and says which file in `test-logs/` has the whole log: the comment is public, so it
gives no path of the conductor's machine. Without a list, it is the same without the names. When the tests fail
on the default branch without any car, stderr names them too. The names are published (the bump, and the flaky
tests in the release PR), so their local paths are taken out first: a path in the release folder becomes relative
to it, the home folder becomes `~`, and any other absolute path keeps only its last part (`.../one.bats`). When the
log can't be copied into `test-logs/`, assemble stops with exit 1 before it bumps anything, and the log stays in the
train's run folder.

## Lanes: which item next

A lane is a rex-pair greenlight session that keeps taking items in one repo
(holtonma/rex-pair#42). `hopper lane next OWNER/REPO [--claim [--lane NAME]] [--json]`
picks its next one.

Candidates are the repo's items in **Todo** (In progress means another lane or person has
it, and Waiting means it waits for another issue to ship), without the labels `needs-owner`, `owner-task`, `store-release` or `wontfix`. In order:

1. **bumped**: the newest comment's first line starts `Train bump:` (the queued ones first);
   hopper's `No longer waiting:` comments don't count as newer;
2. **the queue**, in queue order;
3. the label `ready-for-claude`;
4. everything else, in hopper priority.

`--json` gives the item (`ref`, `kind`, `title`, `labels`, `priority`, `status`, `queue`, ...)
and:

| Field | What it is |
|---|---|
| `why` | `bump`, `queue`, `ready-for-claude` or `priority` |
| `bump` | the `Train bump:` comment, `{at, body}`, or null |
| `prep` | the newest Duet prep, `{at, verdict, planned_at, supersedes}`, or null |
| `owner_answers` | `[{at, body}]`, oldest first |
| `pr` | for an issue, its open PR `{ref, number, url, head_branch, draft}`, or null |
| `claimed` | true with `--claim` |

A **Duet prep** is a comment whose first line is exactly `Duet prep:` or `Duet prep
(supersedes the one from YYYY-MM-DD):`; the newest wins. Its verdict is a `Verdict:` line
in it, else the `ready-for-claude` or `needs-owner` label. `planned_at` is the SHA on its
`Planned at:` line. A prep only orders and informs; an item without one is still taken.

Comments whose first line starts `Duet prep`, `Lane park:`, `Train bump:`, `Train
revert:` or `Train exclusion:`, and hopper's own `Implemented in`, `Shipped`, `Merged in <sha>.` and `No longer waiting:` notes, are
machine comments and never owner answers. An owner answer is a comment starting `Owner answer:`, or, when there
is a prep, any other comment after it. Comments are compared by their order, not their
times, and the newest 100 are read.

A lane that finds its item is a duplicate says so when it parks or finishes it: `hopper status REF
needs-you --duplicate-of REF2 --comment "..."`, or `done` in place of `needs-you`.

`hopper lane collisions [OWNER/REPO] [--days N] [--json]` reports how often lanes collide, from the
[events log](#why-the-reason-of-an-event) alone: how many cars went back because of a conflict for each time
an item went In review, the files that collide most and those that collide together, the merged PRs that others
collided with, the items, the duplicates and the trend by week. A car that went back though git merges it
cleanly is counted apart. Events from before there was a `conflict` count without files. The log is one
machine's, and the report decides nothing.

A lane that can't go on only because another issue must ship first runs `hopper hold REF --until
REF2 [REF3...]`, not `hopper status REF needs-you`: the owner has nothing to answer. The item is
Todo again by itself when the last of them ships, and `shipped` or the train comments on it.

`--claim` takes the repo's lock in `~/.local/state/hopper/lane-locks/` (or `$XDG_STATE_HOME`), reads the
board inside it, claims the item (In progress, assigned to you, as `hopper claim`) and lets
go. A second lane waits for the first (up to `HOPPER_LANE_LOCK_WAIT` seconds, default 60),
then sees its claim and takes another item. A lock whose holder has died is taken over. The
lock is per machine: run a repo's lanes on one machine. Nothing to take exits 3. To see which
lane held the lock when, set `HOPPER_LANE_TRACE` to a file: each step is appended to it.

Every read from GitHub is tried up to 3 times when the network fails, GitHub takes too long or it
answers with a 5xx error, after 2 and then 4 seconds (`HOPPER_RETRY_SECONDS` sets the first wait, up
to 9999; the second is twice that). A `gh` that hopper itself stops for taking too long (2 minutes; 5 for
a list of several pages) isn't asked again. When `lane next` still can't reach GitHub, or another lane holds the lock for too
long, it exits **4**: nothing is wrong with the item or the sign-in and nothing was claimed, so a lane
hands off and asks again at its next check. Exit 1 still means stop and look. That includes a claim
whose write failed: writes aren't tried again, since GitHub may have made the change, so the item can
be In progress with no lane on it.

A claim (here or with `hopper claim`) also records who has the item, in
`~/.local/state/hopper/lanes/<owner>/<repo>/<number>.json` (lower case):
`{"lane": "lane-2", "ref": "o/app#12", "claimed_at": "2026-12-12T15:04:05Z", "block": "block:..."}`.
`block` is the Rex pane (`REX_BLOCK`) that claimed it for itself, or null; `hopper desk brief` uses it
to say what the pane is doing. The lane's name
is the first of `--lane`, `lane-N` from `REX_PAIR_LANE`, `REX_BLOCK` and `HOPPER_LANE` that is
1 to 64 letters, digits, `.`, `_`, `:` or `-`; with none, `lane` is null. A lane's next claim in
the same repo replaces its record, and `done`, `shipped`, `hold --until` and `status` with anything but
`in-progress` remove it. An item finished outside hopper can leave its record behind, so
`hopper map` lists a record under `lanes` only while the board says In progress.

`hopper claim` takes the same lock as `lane next --claim`. It refuses an item that the board has In
progress and whose record names another lane, and says which; `--force` takes it over. With no
record, or one without a name, no lane is known to have the item, and it is claimed.

`status`, `done`, `shipped` and `hold --until` take that lock too, from before they write the Status
until the record is gone and the comment is posted. So a claim sees all of such a change or none of
it: a train's bump can't remove the record of a lane that claims the item right after it. `add` takes it
for each new item, from putting it on the board until it has its first Status: without one it counts
as Todo, so a lane could claim it and lose it again. The lock was in `lanes/` before. For a hopper
that was started then, its holder leaves a mark there as well.

`queue add`, `queue rm`, `queue clear` and `move` take a lock too, `~/.local/state/hopper/board.lock`,
and read the board inside it, so two of them at once (a train's bump and you, say) never give two
items the same place. The queue is the whole board, so this lock is one for the machine. They wait
as long as for the lane lock. A command that needs both takes the lane lock first.

### The order of reviewers

`lanes.reviewers` is one order for every review in the repo: the plan rounds and audits of lanes, and
those of trains. Each runs on the first reviewer that can run now.

- A usage limit of one reviewer never parks an item and never holds a train while another can run:
  the same round runs on the next in the order, also when the review used that one before. A
  reviewer whose reset has passed is back in its place.
- Only when all that can run are at their limits does the lane or the conductor wait, for the earliest
  reset. That is a wait, not a park: the item stays In progress, the train stays open, and nobody is
  asked. `hopper status REF needs-you` is never for a limit.
- A conductor gives up on a review only when a round fails twice for another reason, or when no
  reviewer can run and none of them is only at its limit.

rex-pair is to make this choice by itself (holtonma/rex-pair#53). Until then the sessions follow it.

## When a car is ready

`hopper train check [OWNER/REPO] [--json]` is the departure gate. A **car** is an open,
non-draft PR from the repo itself into its default branch, whose hopper item is the PR
itself or the one board issue it closes. A car is **ready** when all of these hold:

- Its hopper item is **In review**.
- **rex-pair approved it.** The review ID is `hopper review-id OWNER/REPO N K`, with N the
  issue number (or the PR number for a PR car), K from 1 to 20. The first ID has no suffix and the second ends
  in `-2`: a review saved with `-1` after the first ID doesn't count, and the reason names it. In the run's folder under
  `${REX_PAIR_PLANS:-~/.claude/plans}/rex-pair-reviews/*/runs/`:
  - the latest plan round is SHIP;
  - the latest diff audit is SHIP, of the PR's exact head commit, with nothing uncommitted;
  - the plan wasn't changed after its review;
  - the audit started at or before the commit the PR branched from, so it covered the
    whole PR. An audit that started partway along the branch doesn't count;
  - the run is for this repo (when its checkout still exists).
  
  These git checks run in the repo's main checkout (`hopper where`), fetched first. With no
  local checkout, no car is ready. When hopper couldn't look for it, that is a problem of its own.
- **CI is green:** every `ci.required` check ran and succeeded (skipped, neutral, stale or
  pending isn't green, except a [check that may be skipped](#checks-that-skip-themselves)), and no check failed. Only results of the PR's exact head commit count: while GitHub
  still has those of an older one, the car isn't ready, and `train next` looks again after 3 minutes.
- It **merges cleanly**, and has 100 files or fewer.
- It touches **no exclusion**:
  - built in, and the settings can't turn them off: `.hopper/`, `.claude/`,
    `.github/workflows/`, `.github/CODEOWNERS`, `CODEOWNERS`, `docs/CODEOWNERS`. A rename
    is matched by its old name too. So a car can't loosen its own rules, hooks or CI. This
    also parks Dependabot's GitHub Actions bumps;
  - `exclusions.paths` and `exclusions.labels`;
  - `exclusions.markers` in the PR's body or the closed issue's body;
  - migrations: changing an existing migration, or adding one whose added lines contain a
    `forbid` word;
  - a major Dependabot bump, or a Dependabot title hopper can't read.

  No train ever takes such a car: the owner reviews and merges it, or closes it. `check` only
  lists it; `train assemble` [parks it](#hopper-train-assemble) for the owner.

  When hopper can't read the car's files, or can't check its migrations, the car isn't ready, and
  the reason says so. That isn't an exclusion, so nothing is parked: the next check looks again.

The **gate** is ok when the repo is enabled, its settings are valid, neither kill switch is
set, and the deploy window is open. With `deploy.rerun_failed_ci` it also needs `perl` on this
machine. Exit codes: 0 ok with at least one car ready, 1 refused
(the reasons are listed), 3 ok but nothing ready. `train depart` will depart only on 0 and
take only the ready cars.

`check` also looks at what GitHub itself requires on the default branch, by its rulesets and its
classic branch protection. A check in `ci.required` that GitHub doesn't require is a **warning**
(`warnings` in the JSON): a PR could be merged without it, outside a train. A warning doesn't change
the gate or the exit code. `hopper doctor` gives the same warning for every enabled repo, and warns
when `perl` is missing and the repo's `deploy.rerun_failed_ci` needs it.

## The registry and the kill switch

hopper keeps its state in `${XDG_STATE_HOME:-~/.local/state}/hopper/trains/`:

| File | Meaning |
|---|---|
| `<owner>/<repo>/enabled` | the repo is a conductor repo; holds its default branch |
| `<owner>/<repo>/block` | the command texts the guard reserves for `train depart` |
| `<owner>/<repo>/stop` | departures stopped for this repo (reason, time) |
| `<owner>/<repo>/train.lock` | a process is making, departing or abandoning a train, or bumping a car of one ([the train lock](#the-train-lock)) |
| `stop-all` | departures stopped everywhere |

| Command | Who |
|---|---|
| `hopper train enable OWNER/REPO` | the owner: reads the committed settings, validates them, writes `block` then `enabled`, and prints the checkout and release folder |
| `hopper train disable OWNER/REPO` | the owner |
| `hopper train stop (OWNER/REPO \| --all) [--reason TEXT]` | anyone, any session |
| `hopper train start (OWNER/REPO \| --all)` | the owner |

The owner runs the owner-only commands in a terminal, or in Claude Code with `!`. The guard
blocks them in sessions. `train check` refreshes `block` from valid settings; it never
empties it.

`train stop` needs no network, `gh`, `jq` or Go, and writes its file before it does anything else, so it never
waits for hopper's Go program to be built.

## The guard

`hopper train guard` is a Claude Code `PreToolUse` hook. Add it to `~/.claude/settings.json`
with hopper's **absolute path**, so a session with a different `PATH` can't skip it:

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash|Write|Edit|MultiEdit|NotebookEdit",
        "hooks": [{"type": "command", "command": "/absolute/path/to/hopper train guard", "timeout": 120}]
      }
    ]
  }
}
```

It allows (exit 0) or blocks (exit 2, with one sentence for Claude). It is part of hopper's Go
program, and reads each command with a shell parser, as bash and as zsh: what runs inside `if`,
`for`, `{ }`, functions, `$(...)` or a here-document is checked like any other command.
A shell that reads a here-document or `<<<` text is checked against that text. When it isn't certain what
it reads (a block, a function, `exec` or another descriptor gives it), every such text in the command counts.

**It never fails open.** Claude Code goes ahead on every exit code but 2, so whatever goes wrong ends
in 2: no Go, a failed build, a crash, a check that takes too long, state in the trains folder that
can't be read. **Without a working build it blocks every command.** After an update the first command
builds it. If that takes longer than 45 seconds the command is blocked, the build goes on, and the same
command works a minute later. Claude Code also goes ahead when a hook runs out of time, so keep the
`timeout` of 120 seconds: a slow build and a slow check together take less. When sessions are stuck on a broken build, fix it in a terminal, or with `!`.

**What it can't tell**, it blocks where that decides something:

- a command that mentions a push, a merge, a deploy, the trains folder or the review records, and that
  no shell can parse, whose program is a bare variable (`$CMD push`, while a repo is enabled), or that
  gives a shell text it can't see (`bash -c "$CMD"`, `curl ... | sh`);
- `hopper train`, `git` or `gh` with a variable as the subcommand, and a push of a branch in a variable
  to an enabled repo: write the name out. (`git` and `gh` only while a repo is enabled.)

### Always, in any session

- `hopper train start`, `enable` and `disable` are blocked: they're the owner's.
- **The trains folder** can't be written or removed (Write/Edit, a command with a path
  into it, or removing or moving a folder that holds it, like `rm -rf ~/.local/state`). `hopper train stop`, `check` and `validate` are allowed. When a command changes
  folder in a way the guard can't follow and mentions hopper's state folder, it's blocked.
- **rex-pair's review records** (`rex-pair-reviews/`) can be read but not written: no
  redirection (but `2>/dev/null` and `2>&1` are fine), `tee`, `mv`, `cp`, `rm`, `sed -i`, interpreters and the like. rex-pair writes
  them itself, from the review pane.
- `git update-ref` and `git symbolic-ref` on `refs/remotes/` are blocked.
- **Text sent to another pane** (`rex send`, `tmux send-keys`) runs where no hook sees it,
  so it is checked by all of these rules as if it were the command, with its folder
  unknown. Text run by a shell (`bash -c`, `sh -c`) or `eval`, and `$(...)`, is checked
  the same way. Only a simple command that is the `rex-pair` binary itself may write
  rex-pair's review records.

### While at least one repo is enabled

Nothing may merge into an enabled repo, push to its default branch or run its deploy,
except `hopper train depart` run on its own. That means exactly `hopper train depart` with
plain flags: no variables, no `;`, `&&`, pipes, redirections or substitutions.

**The folder a command runs in** is `git -C DIR`, a single leading `cd DIR &&`, or the
session's folder. Any other change of folder (`cd` later on, `pushd`, `(`, `;`, a block or a loop) makes it
unknown, and an unknown target is treated as an enabled repo. The command is then also checked in the
session's folder, and in the one of a leading `cd DIR`, for links to protected files and git settings that
send a push elsewhere. That only blocks more.

**What the command itself changes first** counts too. After `git checkout main &&`, a bare `git push` or one of
`HEAD` is checked for `main` as well as for the branch that is checked out now; after a change of a remote or of
git's push settings, the target is unknown. Name the branch on both sides (`git push origin feature:feature`)
when it gets in the way.

**Merges.** `gh pr merge` (and `--auto`), a `gh api` write to a pull's `merge` endpoint or
the `merges` endpoint, and any `gh api graphql` mutation that mentions `merge`. Read-only
calls (reading `mergeable`, say) are fine.

**A pull request in a variable** can be an address in another repo, so `gh pr merge "$PR"` is blocked in
every folder, unless the same command certainly set the variable to plain text before
(`PR=5 && gh pr merge "$PR"`, `for n in 5 6`): then that text is checked. For a number that comes from
`$(...)`, `read`, `xargs` or the environment, write `gh pr merge "#$PR"`, with the quotes: `gh` takes
that only for a number or a branch here. This is so in repos without trains too, because a variable
that the command doesn't set itself is rare there, and the `#` is a simple way out.

**Other API writes to the default branch.** A `gh api` write that moves or deletes the
default branch (`git/refs/heads/<default>`, or creating that ref), or commits a file to it
through `contents/` (with `branch` the default, or no `branch`, which means the default),
and GraphQL `updateRef` and `createCommitOnBranch` mutations. The target repo is taken from `-R`/`--repo`, a
PR URL, or `repos/O/R/` in the API path. Otherwise it's the repo a bare `gh` would use:
`GH_REPO` on the command, the remote `gh repo set-default` chose, or origin when it's the
only GitHub remote; with several GitHub remotes and one of them enabled, it's unknown.
`{owner}/{repo}` placeholders and GraphQL mutations are unknown.

**Pushes.** The destination is the push's own remote (a URL, or a remote name looked up in
that folder), else the branch's push remote, else `origin`. When it's an enabled repo or
unknown, the push is blocked if any destination branch is the default branch: `main`,
`HEAD:main`, `+main`, `refs/heads/main`, `HEAD` or `@` while on main, `--delete main`, `-d
main`. Also blocked: `--all`, `--mirror`, globs, `:` and `+:`, and a push with no branch
named when it would update the default branch (its push target, `push.default=matching`,
or a `remote.<name>.push` with a wildcard or `:`).

**Deploys.** Any of the repo's `block` texts (`deploy.command`, `guard.block`), anywhere in
a command, in any folder.

**Running a deploy again** (`gh run rerun`, or the same through `gh api`) can publish an older commit. In a
repo with a `block` text that starts a workflow (`gh workflow run FILE`), the guard asks GitHub which
workflow the run belongs to. It blocks a run of that workflow, and one it can't tell: no number, `--job`, or
no answer within 8 seconds. Failed CI can be run again. Blocking every rerun would have stopped that too, and
the number alone says nothing.

**Aliases.** Defining a `gh` alias (`gh alias set`, `import`) or a git alias (`git config
alias.*`, `git -c alias.*`) whose text has `merge`, `push` or a `block` text. Aliases made
before the guard was installed aren't seen.

### Limits

The guard reads command text. It stops mistakes and casual workarounds, not a session set
on getting around it: a script file that pushes, or a Python one-liner, gets past it. So does a command behind a program that the guard doesn't know
to start others (`flock`, `watch`, `strace`, `parallel`, `ssh`) or behind a shell alias.
An alias of `gh` that was set before, a link in a folder that a `cd` later in the command goes to, and a `..`
after a pattern that matches a link (`proj*/../x`) get past it too. So does `gh run rerun` where the guard doesn't
know that the run deploys: in a repo whose `block` texts start no workflow, such as one that deploys on
every push, and for a workflow that calls the one that deploys.
Commands the owner types with `!` skip hooks by design. The API rules cover the usual
`gh api` endpoints, not every GitHub write (`curl` with a token, say). **Branch protection on the default
branch is the backstop**; turn it on for every conductor repo, with every check in `ci.required`.
`hopper doctor` and `hopper train check` say which ones it doesn't require yet. Administrators can
still get around classic protection, unless "Do not allow bypassing the above settings" is on.
Sessions are told to follow the rule, not to test the hook.

## Departures

The `/conductor` session (holtonma/hopper#17) loops on `hopper train next OWNER/REPO --json`
and does what it says. Everything that changes the default branch or production happens in
`hopper train depart`, a plain bash process that resumes where it stopped.

### The conductor session

The hopper plugin gives Claude Code the guard hook, a one-line summary of each enabled repo
at session start, and the `/hopper:conductor` skill. Install it once:

```text
/plugin marketplace add holtonma/hopper
/plugin install hopper@hopper
```

Its guard runs `hopper train guard`, finding hopper by `HOPPER_BIN`, then the `bin=` line in
hopper's config (written by `hopper install-skill`), then `PATH`. With no hopper it blocks
every command it checks, so it never lets one through unchecked; disable the plugin if hopper
isn't installed. A guard you added to `settings.json` by hand (below) can stay: two copies
do no harm.

Open one conductor per repo, in its [release folder](#the-release-folder), so rex-pair's audit
of a train reads the release branch:

```sh
rex-pair open "$(hopper train worktree o/app)" --name conductor-app -- "/hopper:conductor o/app"
```

The skill loops on `hopper train next`, reviews each train with rex-pair, runs `hopper train depart`
in the background (pushing its `merging` warning meanwhile), and stops when departures stop or
nothing is left. It pushes its repo's train outcomes to the owner's phone only when no `/desk`
session is running.

It reviews on the first reviewer of [the repo's order](#the-order-of-reviewers) that can run, and waits
only when all of them are at their limits.

A review HOLD sends back only the cars with a finding that holds the train
([which ones do](#what-holds-a-train)), with `hopper train bump`. The train is abandoned and the next one
goes without the bumped cars. A car whose findings all don't hold the train stays In review and may go on
the next train at the same head. Which car a finding belongs to:

- With one car on the train, every finding is that car's, also when it names no car.
- With several, a finding is the car's that it names. When it names two or more, it is the one's that the
  finding says should change. When the finding says that either or both could change, or it is unclear for
  another reason which car it belongs to, it is every car's that it names. Otherwise it is the first one's
  named: the train's plan asks the reviewer to name the car that should change first.
- Only when a finding names no car do its files decide: it is the car's that touched a file it names.
  When two or more did, the last of those goes back, and the reason says why; the others may go on
  the next train. A car that renamed a file touched both its names, and the train's plan lists both.
  The plan writes file names as JSON, so a name with a comma in it is still one file.

On a train with several cars, the conductor stops departures only when a finding is about the
default branch itself, or when it names no car and no car touched a file it names (or it names no
file), and only when that finding holds the train. Any other finding that names a car belongs to a car,
even when it names no file.

**A fresh context after each train.** A conductor that stays open for days reads more and more at each wake-up.
So after a train shipped, was abandoned or was reverted, the conductor runs `hopper wake refresh --repo OWNER/REPO` and
ends its turn. The next `hopper wake run` (at most 5 minutes later) types `/clear` in its pane and then
`/hopper:conductor OWNER/REPO`, with the event to go on from and the trains that are left of `--trains N`.

- It needs `hopper wake install`, and a conductor registered with `hopper wake`. Without them, or while a train is open or a
  command works on one, `wake refresh` exits 3 and the conductor goes on in its old context.
- Nothing is typed unless the pane is idle with an empty input box, on two reads, and no train is open. When a train is
  open after all, or three runs couldn't clear the pane, hopper types one line that tells the old context to go on. Time
  at a usage limit doesn't count.
- After `/clear` it tries until the prompt is in. If that takes over 15 minutes, or three runs in a row couldn't clear the pane, it
  records `refresh-failed`, which the desk pushes; without a desk, look at `hopper wake log` and `hopper wake list` (`refresh waiting`).
- `hopper events --wait` in that pane ends when the refresh is asked for, so it doesn't wake the new context.
- In quiet stretches without a train the conductor asks with `--if-large`: only when its last request had 120,000 tokens or
  more. `refresh_tokens=N` in hopper's config changes that (at least 60000). Hopper reads the size from Claude Code's transcript
  of the session; when it can't, a context counts as large after 6 hours. In its first 30 minutes it never does.
- When you write to the conductor while a refresh waits, it cancels it (`hopper wake refresh --cancel`) and answers first.

**Standing notes.** What you tell a conductor for later trains ("keep #12 with #14") survives the clear as a note, which each new
context reads: `hopper train note OWNER/REPO "TEXT"` adds one, `hopper train note OWNER/REPO` lists them, and `--done N` drops
one. You can also do that yourself, in any terminal.

For the status line, add to `~/.claude/settings.json`:

```json
"statusLine": {"type": "command", "command": "/absolute/path/to/hopper train statusline"}
```

In an enabled repo it prints, from local state only:
`trains o/app: 3 ready · next 14:00 · last ✓ 11:02 · 2/10 today · lanes 1.8/h` (lane speed
is `in-review` events over the last 24 hours).

### The owner's desk

One `/hopper:desk` session watches every repo, so a quiet repo costs nothing. It waits on
`hopper events --wait 3600 --as desk --kind ...`, naming the kinds it pushes so the others
don't wake it, pushes each new event to the owner's phone, and records the owner's answers.
While it runs, conductors leave the pushes to it.

| Event | Written by |
|---|---|
| `parked` | `hopper status REF needs-you` (the comment's first 200 characters), also when its comment couldn't be posted; `train assemble`, for a car the exclusions keep off every train (the text starts `Train exclusion:`) |
| `duplicate` | `hopper status REF needs-you\|done --duplicate-of REF2`, with `duplicate_of` (not pushed) |
| `in-review` | `hopper done` (lane speed in the status line; not pushed) |
| `claimed` | `hopper claim` and `hopper lane next --claim`, with the lane's name (not pushed) |
| `queued` | `hopper add`, `set`, `move`, and `queue add`, `rm` and `clear`: what changed (not pushed) |
| `started` | `hopper train start` (not pushed) |
| `push-refused` | `train depart`, when a train's revert couldn't be pushed from its session, so it wasn't merged; once until a check passes, and again when an origin that couldn't be reached turns into a refusal |
| `stopped` | `hopper train stop`, and depart when a train fails after it merged, or when a merge-only train's checks prove nothing |
| `merging` | `train depart`, just before it merges: don't merge by hand until the train ships |
| `assembled`, `shipped`, `bumped`, `abandoned`, `reverted`, `revert-failed`, `post-deploy-failed` | `train assemble`, `train depart`, `train bump` |
| `stop` | `train depart`, the first time a train comes to each stop (not pushed) |
| `reused` | `train assemble` and `train depart`, when a train skips its tests or the wait for its CI, with the reason (not pushed) |
| `busy`, `idle` | `train assemble` and `train depart`: what they start to work on, and that they stopped, however they ended, for the live map (not pushed) |
| `refresh-failed` | `hopper wake run`, when a conductor that asked for a fresh context can't be cleared, or not started again |
| `paused` | `hopper wake run`, when it notes a usage limit |
| `continued` | `hopper wake run`, when it typed `continue` after the reset (not pushed) |
| `resumed` | `hopper wake run`, when a session it sent `continue` to is working again |
| `ready` | any check of a repo (`train check`, `next`, `assemble`, `depart`) that finds another number of ready cars than the last one (not pushed) |
| `prunable` | `hopper worktree prune --report`, at most about once a day, when some worktrees can be removed |
| `health`, `health-cleared` | `hopper health check`, when a problem of the machine starts or turns urgent, and when it ends (see "Machine health") |

#### Why: the reason of an event

`bumped`, `parked`, `abandoned` and `stopped` events have a `reason`, so nobody has to guess it from the text.
Without one, hopper doesn't know, or the event is older than this.

| Event | `reason` |
|---|---|
| `bumped` | `conflict`; `ci`, the car's own checks; `train-tests`; `train-ci`; `review`, a `train bump` before the train's CI; `conductor`, a later one |
| `parked` | what `--reason` says: `question`, `audits` (none left), `limit` (a reviewer's, when the owner asked for a park; lanes wait), `owner-step`, `not-ready`; `duplicate`; `exclusion` |
| `abandoned` | `review`, `conductor`, `car-changed`, `base-moved`, `ci`; for a train that was never made also `no-cars`, `base-broken`, `settings-changed` |
| `stopped` | `manual`, `deploy`, `verification`, `checks`, `checks-unproven`, `by-hand` (the train was reverted by hand), `owner-revert`, `redeploy-refused`, `push-check-slow` |

A `bumped` event also has the car as `pr`, and for a car that conflicts with the default branch, whatever its
`reason`, a `conflict`:

| Field | |
|---|---|
| `real` | true: git finds the conflict too; false: git merges it cleanly, so only the default branch had moved; null: git couldn't try |
| `paths`, `path_count` | the files, 50 at most, and how many there are |
| `with` | the merged PRs that changed those files since the car's branch left the default branch, `[{pr, train}]`. Cars of a train are found by hopper's own merge message; other PRs by GitHub's default title for a merge or a squash |
| `base` | the default branch's commit |

An event that can't be written never fails the command; it is a note on stderr.
`notify.push: false` in a repo's settings keeps its train events off the phone (the desk still
lists them).

When the owner answers a parked item in the desk (from the phone, over Remote Control), the
desk runs `hopper status REF todo --comment "Owner answer: …"` and `hopper queue add REF`, so
the next lane that takes it reads the answer. It writes the answer down with `hopper desk note` first, and
drops that note only once the item is queued. So when the queue is busy, or the desk is cleared halfway, a
fresh desk looks at the item and does only what is left, without posting the answer twice: the note and
the comment, which ends with `(desk answer ID)`, share an ID that no other answer has.

The desk can be cleared or restarted at any time, because what it knows is on disk: `/clear`, then
`/hopper:desk`, is a full refresh. A fresh desk first catches up on the events since the saved cursor, and
sums up only those that are older than its brief and that the brief shows as settled. Everything newer, and a
failed revert that isn't settled, is pushed like any other event, unless the repo has `notify.push: false`. It starts from three commands:

- `hopper desk brief [--json]` says where everything stands, and changes nothing:
  - for each machine: every enabled repo's trains (running, or stopped and why, the open train and its
    phase, the last 3 trains, the budget), every lane and conductor with its item, its newest rex-pair
    round or audit, and its pane, the desk's open notes, and the event to go on from;
  - for each repo on the board: what needs you, with links, what is next, in the order that lanes take it
    (an item that a train sent back comes first), and what waits for other issues. When the comments on the
    items can't be read, that order can be wrong, and one line says so.

  A pane is `working`, `idle`, `waiting` (at a prompt), `gone` or `unknown` (also when Rex
  doesn't answer within 10 seconds, `HOPPER_DESK_REX_WAIT`), as Rex reports it; without
  Rex that part is left out, and so are the reviews without rex-pair. A lane shows its pane once it
  has claimed an item with this version, or is registered with `hopper wake`. Reviews are looked for among
  rex-pair's 50 newest; when one isn't there but can be older, the brief says "no review among the newest 50".
- `hopper desk note "TEXT"` keeps a line that no other command knows: a promise, a reason, an order of
  steps. `hopper desk note --done N` drops it. A number is never used twice.
- `hopper desk cursor N` saves how far in the events log the desk is; the next brief goes on from there.
  It refuses a number past the log's end. When the saved one is damaged, the brief says so and goes on from
  the log's beginning: a push may come twice, but none is lost. Without N it prints the saved one (exit 3 when there is none).

Notes and cursor are in `${XDG_STATE_HOME:-~/.local/state}/hopper/desk/`, on the desk's machine.

**Other machines.** The brief is of this machine, and of each one named in `~/.config/hopper/config`:

```ini
# what you would type after ssh; repeatable
machine=mini
```

They are asked all at once with `ssh` (it must work without a password prompt) for their local state;
hopper must be installed there, in the same version. One that can't be reached, or doesn't answer
within 30 seconds (`HOPPER_DESK_WAIT`), is one line in the brief, not an error. The board is read once,
here; if it can't be read, that is one line too. The desk's loop still hears only the events of its own
machine ([#72](https://github.com/holtonma/hopper/issues/72)).

### Resuming after usage limits

Lanes, conductors and the desk share one plan's usage limits. When a session stops at a
limit, `hopper wake` resumes it after the reset, so a night of trains doesn't stop at the
first limit. It needs Rex: each session runs in a Rex pane. This is about the sessions themselves; for
a reviewer at its limit, see [The order of reviewers](#the-order-of-reviewers).

- `hopper wake register --role lane|conductor|desk` (the conductor and desk skills run it)
  records the pane (`REX_BLOCK`, or `--block`). It refuses a block Rex can't find or read.
- `hopper wake install` sets up `hopper wake run` every 5 minutes, with `PATH` set to hopper's,
  jq's and rex's folders. `--dry-run` prints what it would write; `uninstall` removes it.
  - macOS: a launchd agent (`~/Library/LaunchAgents/com.github.holtonma.hopper.wake.plist`).
  - Linux: a systemd user timer (`hopper-wake.timer` and `hopper-wake.service`, in
    `~/.config/systemd/user`). It stops when you log out unless lingering is on (`loginctl
    enable-linger`); install says so when it's off. `hopper wake log` needs systemd 240 or
    later; on an older one, read `journalctl --user -u hopper-wake`.
  - Without a systemd user session it prints a cron line to add instead. When you install the
    timer later, remove that line; install says so when your crontab still has it.
- One `wake run` goes at a time, so that two never both send `continue`. A second one waits a
  few seconds for the first; if that isn't done by then, it does nothing and says so. When it
  can't write in hopper's wake folder, it fails with an error instead.
- Typing into a working session is worse than missing a limit, so `wake run` counts a pane as
  stopped only when all of this holds:
  - Claude Code's limit banner is the last message above the input box (within 5 lines of it; a
    hint such as `/upgrade ...` and a `Worked for 3m` line may follow), and it is the whole line:
    `You've hit your 5-hour limit · resets 3pm (America/New_York)`, or `Usage limit reached`
    alone. Limit words in a sentence or in quotes don't count;
  - the input box is there and empty: no draft, no menu;
  - nothing says that Claude is working or will go on by itself: not the footer, and not the
    program status Rex reports;
  - two runs, at least a minute apart, saw the same screen above the input box.

  So a limit is noted about 5 minutes after it appears. Limit words that don't pass are written
  to the log once ("left alone"): look there when a stopped session wasn't resumed.
- A pause is a `paused` event, once, with the reset time read from `resets 3pm`, `resets at
  3:30pm (America/New_York)`, `resets 15:00` or `resets Nov 20 at 11pm`. An unreadable time is
  tried 30 minutes after it was seen. `wake_pattern=` in the config replaces the words a banner
  starts with (a Go regular expression, so without backreferences; one that can't be read is named in
  the log, and no limit is noticed until it is fixed); the other rules still hold.
- Two minutes after the reset, if the pane still shows the same banner, it sends `continue` and
  Enter, once per limit, and records `continued`. Another banner is a new limit with its own reset.
- `resumed` is recorded by a later run, about 5 minutes after, once the session shows that it is
  working again: Rex reports it as working, or `esc to interrupt` is on screen, and the banner is no
  longer the last message. Without that there is only `continued`: look at the pane.
- It also gives conductors [a fresh context](#the-conductor-session) after a train.
- A pane Rex says doesn't exist is unregistered. After any other Rex error it stays registered.
- The session then carries on from hopper's state: the conductor starts again at
  `hopper train next`, and an interrupted depart resumes where it stopped.

`hopper worktree prune` counts a registered pane's folder as in use, and never removes a lane's folder
(`<checkout>-lane<N>`) or a release folder; see the README.

`hopper wake list` shows the registered panes, and `hopper wake log [-n N]` the last lines of the
log (20 by default), so a session never has to read it by its path.

### After a restart: `hopper up`

When this machine restarts, Rex brings its sessions back by name. It resumes Claude Code in its pane, in the same
conversation, only when its hook is installed (`rex skill setup`; `rex skill status` tells), and then with the
environment of a new terminal. rex-pair's settings are in the commands it starts its two panes with, so they don't come
back. `hopper up` brings each conductor and lane back on its task. Run `hopper up --dry-run` first to see what it would do.

- **The record.** `hopper wake register --role conductor` (the conductor skill runs it) and each `hopper lane next
  --claim` in a rex-pair lane write a small record of their session in hopper's state folder (`restart/`): repo,
  folder, the Rex session and its name, Claude's and the review pane's blocks, how rex-pair opened it (greenlight, lane,
  reviewer, fallback, the reviewers' models and efforts), Claude's model, effort and pid, the item, and the Claude
  conversation. Nothing is recorded outside a rex-pair pane. `wake unregister` drops it, and so does `up` once Rex no
  longer has the session.
- **Checks first.** Rex's hook: when it isn't installed, `up` says to run `rex skill setup --agent claude`, and never
  installs it. GitHub: a real call (`gh api user`, as `gh auth status` can pass while a locked keyring refuses every
  call). While GitHub can't be reached or refuses the login, `up` says so once and asks again every minute.
- **Each record**, conductors first, then lanes:
  - Rex no longer has the session: **closed**, and the record goes.
  - The session's name or Claude's block isn't the recorded one, or something other than Claude or a shell at its
    prompt runs in a pane: **left alone**.
  - Claude's pane is only a shell: Claude **didn't come back**. `up` ends that session and opens it again with
    `rex-pair open` as it was opened, in its folder, with `--resume` and the saved conversation, and the note below as
    its prompt.
  - Claude runs with the recorded pid: **running**, as before.
  - Rex started Claude again: `up` checks its rex-pair settings in Rex's resume record, and the review pane's (on Linux,
    from `/proc`; elsewhere they count as lost). With them, it waits until Claude is idle and types the note. Without
    them, it opens the session again the right way, but only while Claude is idle and the review pane at its prompt.
- **A lane** is opened with `rex-pair open DIR --greenlight --lane N`, which always sends "take the next item". With an
  item in progress it resumes its conversation, and `lane next --claim` refuses it a second item, so it stops; then `up`
  types the note. A lane between items starts fresh.
- **The note** says that the machine restarted, that nothing that ran before is running now, what to check (a
  conductor: `hopper train status` and the open train; a lane: `git status`, `hopper brief` of its item, `rex-pair
  status`), and to go on.
- **Never**: it answers no trust or permission question (it reports which session waits on one), types into no busy
  pane, runs no train command, and doesn't merge, deploy or change a stop or a hold. A train that was open when the
  machine stopped goes back to its conductor, which carries on from the state on disk; with no conductor recorded, `up`
  prints the command that starts one.
- **Twice** starts nothing twice: one `up` at a time, and each record is updated after it is opened again or told.
- It ends with one summary: what came back, what is waiting and on what, what was left alone and why. Exit 0; 1 when
  opening a session failed (the record stays, and the next `up` tries again); 3 when nothing is recorded.

#### Starting it at boot: `hopper up install`

```sh
hopper up install --dry-run   # what it would install, and the checks below
hopper up install             # install it (on Linux: print it to install by hand)
hopper up uninstall           # take it away
```

It runs `hopper up --wait` once after each boot or login, as `hopper health install` installs the health check:

- **macOS**: a launchd agent, `~/Library/LaunchAgents/com.github.holtonma.hopper.up.plist`, with `RunAtLoad` and no
  interval, so it runs once at each login. `install` writes it but doesn't load it, so it doesn't run now; its log is
  `up.log` in hopper's state folder. `--dry-run` prints it. `uninstall` removes it.
- **Linux**: `install` prints a systemd user service, `hopper-up.service`, for you to save in
  `~/.config/systemd/user/` and enable with `systemctl --user enable hopper-up.service` (not `--now`); hopper doesn't
  install it. It is `Type=simple`, so a long wait doesn't hold up the user's other services, and exit 3 (nothing
  recorded) counts as success. Its log: `journalctl --user -u hopper-up`. To take it away, disable it and delete the
  file; `uninstall` says how.
- The job gets the PATH of the shell that installs it, in its order, with hopper's folder first and `/usr/bin:/bin`
  last, and `XDG_STATE_HOME`, `XDG_CONFIG_HOME`, `TZ` and `GH_CONFIG_DIR` when they are set. Never a token.
- **`--wait`**: at boot Rex's server may not have started yet, and once it has, it resumes Claude in its panes only
  after a while; a pane that is still a bare shell would look as if Claude hadn't come back. So `up --wait` asks `rex
  server status` (never starting a server) every 10 seconds for at most 15 minutes, then waits until the server has
  run 2 minutes, and only then does what `up` does.

**What must be true first.** `install` checks each of these and says on one line whether it holds, and the fix when
it doesn't. It never fixes one itself, and installs either way, since `up` copes with each (it waits for GitHub, and
opens again what Rex couldn't resume):

- **Lingering (Linux)**: without it, systemd starts the user's services only once they log in. `loginctl show-user`
  tells; `loginctl enable-linger` turns it on. On a Mac the agent runs at login: a Mac that should come back by
  itself needs automatic login.
- **A GitHub login that works with nobody there.** A real call first (`gh api user`), then where gh keeps its login
  (`gh auth status`, the active account): gh's own file works at boot; the system keyring on Linux stays locked until
  someone signs in (`up` then waits until they do; `gh auth login --insecure-storage` keeps it in gh's own file
  instead); a `GH_TOKEN` or `GITHUB_TOKEN` of your shell isn't in the service. On a Mac the keychain opens at login,
  before the agent runs.
- **Rex's hook for Claude Code** (`rex skill status`), so that Rex resumes Claude itself; else `rex skill setup
  --agent claude`.
- Not checked: Rex's server must start by itself too (`rex server install` on Linux).

### `hopper train next`

One action, decided in this order:

1. **depart** when a train has merged but not finished (deploying, verifying or reverting),
   whatever else is true, so a revert is never left half done. Only a merge-only train whose checks
   proved nothing is **stopped** instead, until the owner starts departures again;
2. with no open train, **depart** when cars of a reverted train aren't back in their lanes yet, or **wait**
   until 2 minutes after the last try ([below](#handing-cars-back-to-lanes)). After 3 such tries they
   hold nothing up any more;
3. **stopped** when the repo is stopped, disabled or its settings are invalid, or when
   `deploy.rerun_failed_ci` is on and this machine has no `perl`;
4. for an open train that hasn't merged: **wait** while a `train depart` is still working on it.
   When the default branch has moved since it was assembled, the train could never merge, so
   **assemble** (which replaces it), or **wait** while the window is closed or the budget is spent.
   Else **review** until rex-pair has reviewed it, then
   **depart** when the window is open and today's budget isn't spent, else **wait**;
5. with no open train: **wait** while the window is closed or the budget is spent, and while the
   default branch [fails its own tests](#when-the-default-branch-moves-or-is-broken);
   **assemble** when `cars_per_train` cars are ready, or at least one is and `every_hours`
   has passed since the last train (or none left today), or a car must go back to its lane
   or be parked for the owner (below; a car that is ready then leaves with that train, before the
   timer); **done** when nothing is ready and
   no item of the repo is Todo, Waiting, In progress or In review; else **wait** (30 minutes when
   nothing is ready yet). While a car In review only waits for its CI, or for GitHub to
   work out whether it merges, the wait is at most 3 minutes, since no event says when that
   ends; `pending_ci` lists those PRs.

On a Mac, an assembled and reviewed train also **waits** while the Mac could sleep while
the train is out: on battery power, or with its lid closed and no display connected. The reason says what
to do; look again in 5 minutes.

After a [push check](#hopper-train-depart) that failed, an open train is **stopped** in the
session where it was refused (in any session after three refusals in a row), so a slow hook isn't
run in a loop. In a new session, `train next` says `depart` and the check runs again. When origin
couldn't be reached, the train **waits** 10 minutes first.

A `wait` carries `until`, the epoch time to look again (the next window opening, the timer,
or local midnight's first opening when the budget is spent).

### `hopper train assemble`

First it sends back to their lanes the cars no train can take (In review, not drafts):

- their CI failed: a failed, errored, cancelled or timed-out check. Bumped with `Train bump:
  ci-<date>`, naming the checks;
- GitHub says they conflict with the default branch, and the repo's [merge rules](#merge-rules)
  don't solve it. Bumped with `Train bump: conflict-<date>`.

`train next` says `assemble` when there is such a car, even with nothing ready. Pending
checks, and cars GitHub is still checking for conflicts, are left alone.

Next it parks for the owner the items In review that only the [exclusions](#when-a-car-is-ready)
keep off every train: Needs you, with a comment that starts `Train exclusion:`, gives the reasons
and says to merge or close the PR, and a `parked` event. It happens once, since the item isn't In
review afterwards.

- A car with something left for its lane (failed or running CI, a conflict, a draft, no review of
  its head) isn't parked until that is done. Being from a fork or having over 100 files doesn't
  hold it up. A fork's review can only be checked when the main checkout has its head commit.
- An item with several open PRs is parked once, when all of them are excluded.
- `train next` says `assemble` for such an item too. When its status can't be set (say, the board has
  no Needs you option), assemble says so, and `next` asks again after 30 minutes.

`ci_failed`, `conflicts` and `parked` in the output list the PRs. With no ready car there is no
output, only the lines on stderr.

Then it goes through the ready cars in `train check`'s order (`--skip N,N` left out), in a
[release folder](#the-release-folder) (`<checkout>-train`), until the train has
`cars_per_train` cars or none are left:

1. merges each car onto the default branch with its own merge commit. Conflicts that the
   [merge rules](#merge-rules) solve are merged (`merged_by_rule` in the output). A car that conflicts
   with the default branch is **bumped** (below). One that conflicts only with a car already
   in this train is **left out** (`left_out` in the output): it stays In review, since
   merging the default branch in couldn't help yet. Once this train has shipped, it rides
   the next one or, if it now conflicts with the default branch, is bumped;
2. runs `setup` and `tests`, or only `setup` when [the car's checks count for the tests](#when-a-cars-checks-are-reused).
   If they fail, [the failed tests run once more](#failed-tests-run-once-more) when the
   repo's test script supports it. If they still fail, and they pass on the default branch without any
   car, the last car merged is bumped. The rest must pass on their own before the train is filled
   again, so a new car isn't blamed for an older one's fault;
3. looks whether the default branch [moved](#when-the-default-branch-moves-or-is-broken) meanwhile;
4. pushes `release/<date>-<n>` and opens its PR, `Train <id>`. The number is the first above every
   train of that day in this machine's records and on GitHub (release branches, and release PRs in
   any state), so assemble needs GitHub's answer before it starts. The push only ever creates the
   branch. When another train has taken the name by then, this one gets the next number, without
   running the tests again, and its PR says which number it had. After the push it looks at the
   release PRs once more. If another train used the number and its branch is already gone, or GitHub
   doesn't answer, assemble stops without opening a PR. The branch it pushed stays and can be deleted;
   run assemble again. Numbers go up to 999999;
5. with `trains.review`, writes the train's plan for rex-pair:
   `~/.claude/plans/train-<owner>-<repo>-<id>.md`, with review ID
   `train-<owner>-<repo>-<id>`. The plan round reviews the cars together (overlaps,
   behavior); then a diff audit of the release branch (`--base` the default branch commit
   it was built on) reviews the whole train.

**In any repo with trains, keep one changelog file per change.** When every PR adds its entry at the same
spot of one `CHANGELOG.md`, every car conflicts with every other, and trains leave with one car each. Let
each PR add its own small file, and gather the files into the changelog at a release. hopper does so
with [`changes/`](../changes/README.md) and `scripts/changelog`.

#### When a car's checks are reused

A train of one car often has exactly the code that the car's own CI has tested. Such a train doesn't test it
again when all of this is true:

- the train has exactly one car;
- the car's branch contains the default branch's commit that the train is built on, so that its CI ran on these very files;
- the release branch has the same git tree as the car's head: not one file differs;
- no tests failed while this train was assembled;
- `trains.reuse_checks` isn't `false`.

Then it skips:

- **the train's `tests`**, only in a repo whose settings have `setup`. `tests` often prepare the release folder
  too, for the git hooks or the deploy, and hopper can't tell which of them do. Move those commands to `setup`, or
  write `"setup": []` when there are none. `setup` always runs;
- **the wait for the release PR's checks**, only where GitHub itself doesn't require any on the default branch. GitHub
  counts them for each commit, and the release branch ends in a new merge commit, so it refuses the merge until they
  ran there. Depart then waits for them as usual, and says so. It also waits when it can't read what GitHub
  requires, and after GitHub refused the merge.

Every gate stays. The car must be ready, with every `ci.required` check green at its exact head, when the train
is assembled, when it departs, and once more right before the merge. The train's review, the deploy and its
verification are the same.

A `reused` event and the train's report say what was skipped and why: `reused the car's checks: same tree as
o/app#12 at 1a2b3c4`. `checks_reused` in assemble's output has the car, the tree and what was skipped.

Set `"reuse_checks": false` in `trains` when the car's checks don't say enough:

- the `tests` cover more than `ci.required` does, also when a check in `ci.optional_when_skipped` was skipped;
- a workflow runs only on release branches: nobody would wait for it, or see it fail;
- PRs often change their base. A PR that was made onto another branch, and moved to the default branch without
  running CI again, shows checks of other code.

#### When the default branch moves, or is broken

A train can merge only onto the commit it was tested on (its `base`).

- **It moves during the tests.** assemble fetches it again before it opens the PR. New commits are
  merged into the release branch, the tests run again, and they become the `base`. When they
  conflict with a car, or the branch was force-pushed, the train is built again on them, and the car
  that conflicts is bumped, unless the [merge rules](#merge-rules) solve it. A car that was merged by
  hand meanwhile is dropped, not bumped. This happens at most twice; if the branch moves once more, no
  train is made (exit 3).
- **Its settings changed.** When `.hopper/conductor.json` is another one at the new commit, no train
  is made (exit 3): run assemble again, with the new settings.
- **It moves once the train is assembled.** `train next` says `assemble`, and assemble abandons the
  train (its PR is closed, its cars return to the pool) and builds a new one. An open train that is
  up to date, or that a `train depart` is working on, is never replaced.
- **It fails the tests without any car.** Then no car is to blame: none is bumped, and no train is made
  (exit 3). `train next` says `wait` until the branch moves or the ready cars change, since a new
  one may hold the fix. Cars that must go back to their lanes, or be parked for the owner, still
  are. If the failure was a fluke, run `hopper train assemble` by hand. Do that with `--skip`, too,
  when the car with the fix doesn't fit within `cars_per_train`.

### The train lock

`train assemble`, `train depart`, `train abandon` and `train bump` hold one lock per repo from start to
end, so two conductors, or you and the conductor, never make two trains at once, deploy one twice or
overwrite each other's record of a train. The second
command changes nothing and exits 1, saying who has the lock: `train 20261214-1 of o/app is departing
in process 123; wait until it ends.` A lock whose holder has died is taken over. When hopper is killed
while a command from the settings runs (a deploy, say), that command goes on, and the lock is held
until it ends: the process named is then the command's. Like the train records, the lock is per machine.

### Move a repo's trains to another machine

Train records are local, so only one machine should run a repo's trains at a time.

1. On the old machine, end the repo's conductor session and run `hopper train stop OWNER/REPO`.
2. Wait for an open train to finish there: its records, and what a revert needs, are only there.
   `hopper train status OWNER/REPO` shows it. Run `hopper train depart OWNER/REPO` first: a train that
   was interrupted while merging may have merged, and only depart asks GitHub. It finishes one that has
   merged, also after the stop. One that hasn't merged can't leave any more, and depart says so: then
   close it with `hopper train abandon OWNER/REPO ID`.
3. With no train open there, run `hopper train disable OWNER/REPO` on the old machine, so that it no
   longer counts as a conductor repo there. That also ends the [guard](#the-guard) for the repo on
   that machine. The stop stays, in case it is enabled there again.
4. On the new machine, clone the repo and run `hopper train enable OWNER/REPO`.
5. Start the [conductor session](#the-conductor-session) there.

Train numbers go on from those on GitHub, but the rest starts fresh on
the new machine:

- the daily count, so up to `per_day` more trains can leave that day (`hopper train budget` lowers
  it), and the `every_hours` timer;
- rex-pair's review records, which `train check` reads from the machine it runs on. A PR that was
  reviewed only on the old machine isn't ready until it is reviewed again on the new one.

### The release folder

Trains are built, reviewed and deployed from `<checkout>-train`, beside the repo's checkout.
`hopper train worktree` and `train assemble` make it when it isn't there. It is a **clone** with
its own `.git` folder and its own copy of every object, not a git worktree: a worktree keeps its
git data in the main checkout, and a reviewer that may read only the folder it was opened in (agy)
can't see it there. A clone also can't break when the main checkout prunes objects.

- **Settings.** These come from the checkout's local git config, as a worktree would have them: URL
  rewrites, `core.sshCommand`, the commit identity and signing, line-ending and ignore settings,
  and `.git/info/exclude`. They are copied once, when the clone is made. Credential settings and
  hooks are not copied: set them globally if the release folder needs them, or let the repo's
  `setup` install its hooks there, as husky and lefthook do. Hopper's pushes, the push check's
  too, run the hooks git finds for the release folder: global ones, or those installed there.
- **Reuse.** It must be clean. A broken one (a missing object, a damaged `.git`) is renamed to
  `<checkout>-train.broken-<time>` and made again; with a train open, hopper stops and says to
  abandon the train first.
- **From a worktree.** A release worktree made by an older hopper becomes a clone the next time no
  train is open. It must be clean. The folder and its ignored files stay, so sessions open in it
  go on working.
- **One per repo.** hopper refuses to build in another folder than the repo's last train used,
  for as long as that one exists. To change it for good, rename the old folder.

**Which checkout counts.** Lanes can work in clones of their own beside the checkout, like
`app-lane1` and `app-lane2` beside `app`. Of several clones, hopper uses the one named like the
repo, else the first by name; never a release folder. To choose another, set
`checkout.OWNER/REPO=<dir>` in hopper's config. `hopper train enable` prints the checkout and the
release folder it will use.

### What holds a train

Every car has passed its own reviews before it is ready, and lanes still fix every valid finding
there. The review of the train stops it only for real danger. The rule is in the plan that assemble
writes, so the plan round and the diff audit both judge by it. They say HOLD for:

- any High finding;
- any finding, of any severity, that touches security, sign-in, permissions, secrets, people's data,
  data loss or money;
- any finding caused by combining the cars (an overlap, a conflict in behavior, a broken order);
- anything that could break the deploy, the checks after it, or the revert.

Otherwise they say SHIP and still list every finding. When the reviewer can't tell which side a finding
is on, it says HOLD. With `"hold_on": "any"` in `trains`, every finding holds the train.

The plan also asks the reviewer to mark each finding with `Holds the train: yes` or `Holds the train: no`, so
that a HOLD sends back only the cars it is about. A finding without the mark holds the train, and a High one
always does. When a HOLD marks every finding `no`, it contradicts itself, and they all hold, also when one
is High. With `"any"` the plan doesn't ask for the mark, and one that a reviewer writes anyway doesn't count:
every finding holds. The conductor reads the marks; hopper doesn't.

A conductor never overrules a HOLD, whatever the severity, and `train depart` still needs a SHIP of both
at the exact head. A SHIP that lists a High finding, or one marked `Holds the train: yes`, broke the rule, so
the conductor treats it as a HOLD. `train next` sees only the verdicts, so before a train departs the
conductor makes sure that it has read both reviews, also after a restart.

**Follow-ups.** When depart accepts the reviews, it keeps their findings in the train's state. After the
train has shipped, the conductor runs `hopper train followups OWNER/REPO [ID]`:

- Each finding becomes one issue: the reviewer's text, the file and line, the car it came from and the
  train. One that both reviews list under the same headline becomes one issue.
- The issues go on the board as Todo, first in the queue, the most severe first.
- It is safe to run again. The state keeps what was filed, and an issue that an interrupted run filed is
  found by the mark at its end, when the account that `gh` uses wrote it. Without an ID it goes
  through every shipped train that has some left. Exit 3 means there was nothing to file.
- The text is quoted in a code block, so nothing in it notifies anyone, links to another issue or is
  an instruction. In a public repo the issue is public too, as the PR is.
- The [report](#other-commands) lists them, also the ones not filed yet.

Trains that departed before hopper kept the findings have none to file. Neither has a train that was held:
its findings that didn't hold it aren't kept, and the next train's review lists those that are still true.

### `hopper train depart`

1. **gate**: `train check` must pass, every car must still be ready at the same head, and
   today's budget not spent. A refused gate leaves the train open for later; a car that
   changed abandons it (its PR is closed; the cars return to the pool).

   Then the **push check**: could this train be reverted from this session? depart makes the
   revert commit on a temporary branch in the release folder (so signing and commit hooks are
   tried) and does a `git push --dry-run` there, which runs the `pre-push` hook and connects to
   origin. The hook sees the train's own files as changed. If the check fails, depart exits 1 with the
   last lines, nothing is merged and the train stays open. A git of the push check may take 24 hours, since hooks
   can be slow. One that takes longer may leave a hook at work in the release folder, so depart records nothing,
   does nothing more there, and stops the repo's departures (a `stopped` event, `push-check-slow`): once the hook
   has stopped, the owner runs `hopper train start`. It runs once per train and session:
   only another environment, or an earlier failure, makes it run again. If the fix is a change
   to the settings, abandon the train and assemble a new one;
2. **review** (with `trains.review`): the train's rex-pair records must show plan SHIP and a
   clean diff audit SHIP of the release head that covers the whole branch;
3. **ci**: the release PR's required checks green, unless [the car's count for them](#when-a-cars-checks-are-reused). A failure abandons the train and counts
   against each car; a car in `bump_after_failed` failed trains is bumped;
4. **gate again**, right before merging, then **merge** with a merge commit, only if the
   default branch hasn't moved since assembly and the release head is unchanged. If it moved during
   the review or CI, the train is abandoned; assemble a new one. GitHub marks each car's
   PR merged. A `merging` event goes out first: don't merge by hand until the train ships;
5. **deploy** (`deploy.command` with `{sha}`, or wait for the `deploy.on_merge` run), with one more
   try when it fails and production hasn't changed;

   With `deploy.rerun_failed_ci`, depart also watches the `ci.required` checks of the commit while
   the on-merge run waits. When one ran and failed, depart re-runs the failed jobs of its workflow
   run **once** for each workflow and commit, as soon as that run has finished. The report's `CI
   re-runs` section names the failed checks and says what became of them, so an unreliable test gets
   fixed instead of hidden. Nothing else changes: the deploy run and its timeout still decide, and a
   second failure reverts the train as usual. This never re-runs a workflow that deploys, nor CI once
   the deploy has failed or is being verified; a failed deploy has its own single retry (below).

   - **Once** also holds when GitHub's answer to the request gets lost: depart doesn't ask again
     unless GitHub clearly refused (3 times at most), and the report says when it isn't known.
   - It does nothing for a deploy workflow that `workflow_run` (CI that finishes) can start: a re-run
     could then deploy the train again after its rollback. Depart reads the `deploy.on_merge` file on
     the default branch and at the commit before the train, and re-runs nothing if either has the
     word `workflow_run`, even in a comment, or can't be read. The train's log says so. Only that
     file is read: don't turn this on when another workflow that deploys starts when CI finishes.
   - It helps only a deploy that keeps waiting while CI is red. Keep `deploy.timeout_minutes` longer
     than the deploy workflow's own wait for CI, so that depart doesn't give up first. The time spent
     watching CI counts towards it, also when GitHub is slow.
   - When depart gives up while the deploy run still waits and CI of the commit was re-run, it
     cancels that run (and the re-run, if it hasn't finished) before the rollback: a re-run that
     passed later would let it deploy the train after the rollback. A cancelled step can take
     minutes to stop, so depart first waits up to 6 minutes for the run to be over. A request that
     fails, as in a short GitHub outage, is made again during those minutes. The report says whether
     the run was cancelled, ended some other way, or wasn't seen to stop; in the last case, or when
     no cancel was accepted, check the run by hand.
   - It needs `perl`, which limits how long each `gh` call may take. Without it the gate refuses, so
     nothing is merged, and `--redeploy` is refused too. A train that has already merged goes on
     without those limits, so a `gh` call that hangs can make `deploy.timeout_minutes`, and the wait
     for a cancelled run, run late.
   - `gh` needs permission to re-run workflows (write access to Actions);
6. **verify**: `version_url` shows the merge commit, or a newer commit of the default branch
   that contains it, within `grace_minutes`; `health_url` and every page answer 2xx;
   A [merge-only train](#merge-only-trains) has one stop, **checks**, instead of these two;
7. **finish**: `hopper shipped` for each car's item, `post_deploy` (from a checkout of the
   live commit, which is also its `{sha}`), the car and release
   branches deleted, a report (`hopper train report OWNER/REPO`), a `shipped` event.

**When the train was where.** The first time a train comes to a stop (`gate`, `review`, `ci`,
`merge`, `deploy`, `verify` (or `checks`), `finish`, or `revert` after a failure), depart keeps the time under
`stops` in the train's `state.json`, writes a `stop` event (never pushed), and the report says how
long each stop took. Going back to a stop, or resuming, changes neither. So `gate` runs from the
first try, however often it refuses; `ci` includes the second gate; `merge` runs from the first try
until the train merged, with any wait after GitHub refused it; and `verify` includes deploying a
newer head. `--redeploy` starts `deploy`, `verify`, `revert` and `finish` over.

**When someone merges by hand during a deploy**, the deploy of the train may give way to the
newer push's. So when a deploy fails, or the version never shows, and the default branch has
moved on but still contains the train, depart deploys the newer head (or waits for its
`on_merge` run) and verifies that. It reverts only when the branch hasn't moved since the last
try. `hopper train status` says `don't merge by hand now` while a train is merging, deploying,
verifying or reverting.

**A failed command isn't a failed deploy.** The command may only have lost sight of the deploy
(the Mac slept, the network dropped). So when `deploy.command` or the rollback command fails,
depart looks at what really happened before it acts. It reads the repo's workflow runs (those of
the train's commit, and those on the default branch since the command started; never scheduled or
PR runs) and waits while one is unfinished, up to `timeout_minutes`. Then `version_url` must show
the commit within `grace_minutes`. A failed run counts as proof only when hopper can match it to the
command: `gh workflow run FILE.yml` (or `.yaml`) in this repo, on the default branch. After a script,
or a workflow's name or ID, only production decides. So a deploy that really failed is rolled back
after the grace, not at once.

**Keeping the Mac awake.** depart runs `caffeinate` while it works, and won't merge a train while
the Mac could sleep anyway (see `train next`). A train that has merged always goes on. Waits try
again after network errors, with longer pauses. The time spent on reads and their retries counts
towards a timeout; time spent asleep doesn't, except up to 5 minutes when the Mac sleeps in the middle
of a check.

**A failed deploy gets one more try** when production still shows the commit from before the train:
the host may only have had a bad moment. With `deploy.on_merge`, depart re-runs the failed jobs of
that workflow run; otherwise it runs `deploy.command` again, after waiting for every unfinished
workflow run that could be deploying. The second try has the whole `timeout_minutes` too. There is one
such try per train, and the report's `Deploy retry` section names the failed jobs and says how it ended.
There is none, and the train is reverted, when `version_url` shows anything else or doesn't answer; when
the run was cancelled, never started, was re-run already or is still going at the timeout; when the other
runs haven't finished within `timeout_minutes`; for a failed verification; and for `--redeploy` or the
deploy of a revert. `gh` needs permission to re-run workflows; without it the train is reverted as before.

**When deploy or verify fails** for good, depart reverts on its own, with no one present:
`hopper train stop` for the repo, the rollback deploy of the commit before the train
(checked on `version_url`), a revert PR merged once its CI is green (with no rollback, the
revert is deployed instead), and the cars sent back. The event is `reverted` when
production is shown back on a good commit, else `revert-failed`: the owner must act. Only
the owner restarts departures, with `hopper train start`.

**Finishing a failed train.** These work on the last train that left:

- `hopper train depart OWNER/REPO --train ID` on a `revert-failed` train checks production
  again, and deploys nothing. If the rollback worked after all, the train becomes `reverted`.
  On a merge-only train it looks whether the revert is merged by now.
- `... --train ID --revert` makes (or finds) the revert PR and merges it once its CI is green. If
  its CI failed, push a fix to the PR and run this again; if it was closed, this opens a new one. It
  rolls back first if production isn't on a good commit. Like every revert, it exits 1 and leaves
  departures stopped.
- `... --train ID --redeploy` (not for a merge-only train) puts the train back: it runs `deploy.command`, verifies and ships
  as usual, and closes the revert PR. The owner runs `hopper train start` first. It doesn't work
  once the revert is merged. Its cars went back to their lanes when the train failed, so check
  that no lane is redoing them.

  Production may still show the train from the first time, so what proves the new deploy depends on
  `deploy.command`:
  - `gh workflow run FILE.yml` (or `.yaml`): a new run of that workflow that succeeds, or production
    changing to the train.
  - `gh workflow run` with a workflow's name or ID, with `--ref` another branch, or in another repo:
    hopper can't match its run, so only production changing to the train counts, within
    `timeout_minutes`. An unfinished run of another workflow can delay the answer. When production
    already shows the train, or hopper can't tell, it deploys nothing, stops departures again and
    says what to do.
  - a script: its success is trusted. One that fails while production already showed the train is
    handled like any failed deploy: rolled back when the settings say how, and the revert PR merged
    once its CI is green.

All three refuse while a workflow run that could be deploying is unfinished, or when the runs
can't be read: an old rollback would change production afterwards. Hopper can't see deploys
outside GitHub Actions; make sure those have ended.

### Handing cars back to lanes

These are the contract with rex-pair lanes (holtonma/rex-pair#42):

- **Bumped** (`hopper train bump`, also used by assemble and depart): a comment whose first
  line is `Train bump: <train id>` (`ci-<date>` or `conflict-<date>`
  for a car sent back before any train), with the reason and what to do; the item goes to Todo
  and first in the queue (`hopper queue add --front`). The PR stays open: the lane brings
  its branch up to date by merging the default branch in (never a rebase or force-push),
  fixes it, audits again at the new head (an audit from the new merge base counts), and
  marks it In review again.
- **Reverted**: a comment whose first line is `Train revert: <train id>`. An issue car goes
  back to Todo, reopened if the merge closed it; its PR is merged and reverted, so the lane makes a new branch and a new PR.
  A PR car (Dependabot) is set Done, and Dependabot or the owner makes a new PR.
  When that fails (another command held the repo's lane lock for too long, say), the train is reverted
  all the same and keeps the car under `unreturned` in its `state.json`; its report names it. The next
  `hopper train depart`, with no train open, sends back only those cars: it deploys, rolls back and
  merges nothing for them. An issue that a lane or you have by then (In progress or
  Needs you) only gets the comment.
- **Excluded** (assemble): a comment whose first line starts `Train exclusion:`; the item is Needs
  you. Nothing comes back to a lane unless the owner makes the item Todo, and then it is parked again
  once it is In review, as long as the PR is excluded.
- **Machine comments**: `Lane park:`, `Train bump:`, `Train revert:` and `Train exclusion:` are
  written by lanes and the conductor, never by the owner. `Owner answer:` is the owner's, recorded by the
  desk.

### Other commands

| Command | What |
|---|---|
| `hopper train status [OWNER/REPO \| --all] [--json]` | each repo's state from local files only: stopped, the window now (by the settings last read), ready cars at the last check, the open train, the last train, trains today out of the budget |
| `hopper train report OWNER/REPO [ID]` | a train's report, with how long each stop took and each car PR's verification steps |
| `hopper train followups OWNER/REPO [ID]` | file the findings a shipped train left with as issues, first in the queue (see [What holds a train](#what-holds-a-train)) |
| `hopper train abandon OWNER/REPO ID` | close a train that hasn't merged |
| `hopper train worktree [OWNER/REPO]` | the release folder, `<checkout>-train` (a clone), made if needed; prints its path |
| `hopper train statusline` | one line for Claude Code's status line (reads its JSON on stdin) |
| `hopper train budget OWNER/REPO (N \| --clear)` | fewer trains today than `per_day` (it can only go down); it ends at local midnight |
| `hopper desk brief [--json]`, `desk note`, `desk cursor` | what a new desk session starts from; see [The owner's desk](#the-owners-desk) |
| `hopper events [--since N] [--wait SECS] [--repo O/R] [--kind K,K] [--as desk] [--json]` | the events log; `--end` prints the current cursor, `--desk-alive` says whether a desk is running |
| `hopper report slow [OWNER/REPO] [--days N \| --from DATE] [--to DATE] [--periods N] [--json [--issues]]` | what slowed things down, by time lost; see [What slows things down](#what-slows-things-down) |

Train state lives in the trains folder (`runs/<id>/state.json`, `train.log`, `report.md`),
so sessions read it through these commands. The events log is
`${XDG_STATE_HOME:-~/.local/state}/hopper/events.jsonl`: anyone may append to it, so it
only ever causes a notification. `hopper events`, and the part of other commands that writes to the
log, are a Go program that hopper builds on first use and after an update, which takes some seconds.
Without Go, `hopper events` says what to install, and other commands do their work and say on stderr
that the event wasn't recorded, so nobody is notified.

### What slows things down

`hopper report slow` adds up, from the events log, how long items waited and for what. It only reads the log:
no GitHub (but for `--issues`), no writes, and nothing may decide anything from it. It covers the last 28 days, or `--days N`, or
`--from` and `--to`: days in UTC, `--to` included, at most 366. For one week, give its Monday and its Sunday:
`--from 2026-12-07 --to 2026-12-13`. A wait that ended after the period counts up to the period's end.

The Reports tab of [`hopper map`](map.md#reports) shows the same, and makes an issue from a cause.

Any past period is worked out from the log, which nothing trims, so no report is saved. Whoever makes hopper trim
the log must first keep a summary of each finished week, or the earlier weeks are lost.

| Cause | An item waits from | to |
|---|---|---|
| `train` | In review, or its train was abandoned | a train is assembled with it |
| `stopped` | any part of `train`, `review` or `ci` while departures were stopped | they start again |
| `review` | its train is assembled | the train gets to its CI |
| `ci` | the train gets to its CI | it merges |
| `deploy` | the train merges | it ships, or its revert ends |
| `rework` | a bump or a revert | it is In review again |
| `owner` | parked | claimed, queued or In review again |
| `limit` | a usage limit paused its session (a session counts as an item), or it was parked for one | the session works again, or as `owner` |

- **Item-hours** count every item that waits; **clock hours** count time once, however many waited. For `stopped`, clock
  hours are those of the stop itself, also when nothing waited.
- A wait without an end in the log (say, the PR was merged by hand) is **still open**: listed, but in no hours.
- A closed deploy window and a spent budget have no event, so they count under `review` or `ci`. Limits that
  rex-pair waits out itself aren't in the log.
- Reasons come from an event's `reason`. Older events have none: then hopper's own wording gives it, and the report says
  how many it worked out that way. `not recorded` means that neither said. The names it works out:
  - bumped: `conflict`, `ci` (the car's own checks), `train-ci`, `train-tests`, `review`
  - reverted: `reverted`, `reverted by hand`
  - parked: `exclusion`
  - abandoned: `review`, `conductor`, `base-moved`, `car-changed`, `ci`, `no-cars`, `settings-changed`, `base-broken`
  - stopped: `deploy`, `train-failed`, `checks-unproven`, `manual`
- Beside it is the period before, equally long. A period that isn't over is compared with as much of the one before:
  Monday to Wednesday noon with Monday to Wednesday noon. `previous.covered` is false when the log began later than that.

`--json` is for other programs, such as the map. Every key is always there, hours have one decimal, and lists are empty, never
null. `version` is 1. It goes up when a field goes away or changes its meaning, and stays when one is added, so ignore fields you don't know.

| Field | What it is |
|---|---|
| `from`, `to`, `repo` | the period (`to` isn't included), and the repo, or null for all |
| `causes[]` | `cause`, `item_hours`, `clock_hours`, `times`, `open`, `reasons[]` and `items[]`, always all causes in the table's order |
| `causes[].items[]` | every item behind the cause, the most hours first: `item`, `item_hours`, `times`, `reasons`, `open` |
| `causes[].reasons[]` | `reason`, `item_hours`, `times`, and `from_text`: how many were worked out from the text |
| `biggest` | the names of up to three causes with the most item-hours |
| `previous` | the period before: `from`, `to`, `covered`, `causes[]` without reasons and items, `trains`, `collisions` |
| `causes[].repos[]` | the cause's hours by repo, the most first: `repo`, `item_hours` |
| `causes[].trains[]` | the trains behind it, the most hours first: `repo`, `train`, `pr` (its release PR, like `o/app#12`, or empty), `item_hours`. A train is behind a wait aboard it, behind the rework or the new wait after it, and behind a stop that its failure caused |
| `repos` | every repo the log names, whatever the report is for |
| `periods[]` | with `--periods N` (at most 52) the N periods of this length up to this one, the oldest first, else empty: `from`, `to`, `partial` (not over yet), `covered` (false when the log began later than its start), `events`, `item_hours` by cause, `collisions` |
| `issues` | null, or with `--issues` the repo's open issues that were made from a report: `open[]` with `cause`, `number` and `url`, and `error`, null or why GitHub didn't answer |
| `weeks[]` | by week from Monday, in UTC: `week`, `partial`, `item_hours` by cause, `collisions` |
| `trains` | `assembled`, `shipped`, `reverted`, `revert_failed`, `abandoned`, `no_train`, `cars_held_up`, and why: `abandoned_reasons[]`, `no_train_reasons[]` |
| `collisions` | `bumps` for a conflict with the default branch, `in_review`, and `rate`: bumps for each time an item went In review, or null |
| `events`, `skipped`, `reasons_from_text` | how many events the period has, how many lines of the log couldn't be used, and how many reasons came from text. `skipped` counts damaged lines and events without a readable time in the whole log, whatever the period and repo, and events from the future that the report would be about |

With no events in the period it exits 3, and `--json` still prints the document.

`--issues` needs a repo and `--json`. It is the only part that asks GitHub: one search for open issues with a line like
`Made from hopper report slow, cause train, week of 2026-12-07.` (or `day 2026-12-07.`), which the Reports tab puts in each issue. Only
those of the repo's owner, members and collaborators count, since anyone can open an issue in a public repo. Keep that line when you edit
the issue. GitHub's search can lag a minute behind a new issue. When GitHub fails, the report is still complete.

### Example: a repo that deploys on merge

golfmajors deploys when `main` moves (its `deploy-production.yml`), and rolls back by running
the same workflow with an earlier commit:

```json
"deploy": {
  "on_merge": "deploy-production.yml",
  "command": ["gh", "workflow", "run", "deploy-production.yml", "-R", "holtonma/golfmajors", "-f", "sha={sha}"],
  "rollback": ["gh", "workflow", "run", "deploy-production.yml", "-R", "holtonma/golfmajors", "-f", "sha={sha}"],
  "verify": {"version_url": "https://eyeonmajors.com/version", "health_url": "https://eyeonmajors.com/up"}
}
```

With windows open every day from `00:00` to `24:00`, trains depart around the clock, and a
failed check is handled with no one present.
