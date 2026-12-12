# hopper map

`hopper map` is a live, read-only picture of every repo's hopper and release trains, on this
machine, drawn as a transit map.

```sh
hopper map                       # build and start it, and open http://127.0.0.1:7811/
hopper map --port 8080 --no-open # another port, and no browser
```

It runs until Ctrl-C. It needs Go the first time, and again after `map/` changed, to build its
server into hopper's state folder (`~/.local/state/hopper/map/`). `hopper doctor` says whether it
can run. The server is described in [map/README.md](../map/README.md).

## The page

- **The map**: your desk in the middle and one line per repo that has
  something going on, dashed when its trains are off. A line
  runs from the hopper (its queued items) past the platform, review, CI, merge, deploy and verify to
  the live site. Trains slide to their station as their phase changes. Ready cars wait at the
  platform; parked ones stand on the siding, with the reason in their tooltip. "N need you" in red
  counts the items whose status is Needs you. A car bumped while you watch rolls back to the hopper.
- **The selected line**: click a line or its button. The card shows its next items, what waits for
  you (counts only: the snapshot doesn't list those items), its train and what is live. Each parked
  car shows its first reason in plain words; tap it for the rest. After five cars, the others are
  behind one more tap.
- **Departures**: the open train or the ready cars, and the last train, of every repo with trains on.
- **Events**: the newest 8. The frequent kinds that are never pushed (`stop`, `ready`, `claimed`,
  `queued`, `started`, `in-review`) are left out.

### Which repos come first

The busiest repo is first: nearest the desk, and first among the buttons and departures.

1. A train is out.
2. Work is moving: items in progress or in review, or ready cars. More of them ranks higher. A ready
   car's item is in review, so the two count once.
3. Something is queued, or needs you: an item with the status Needs you, a Todo item labelled
   `needs-owner` or `owner-task`, a parked car, or a revert that failed.
4. Nothing is going on. Todo items that aren't queued don't count, even if a lane could take them.

Within a group (in 2, at the same count) the repo with the newest event is first, then it goes by
name. Only the newest 50 events from when the page opened, and those since, count.

Repos in group 4 get no line, only a button in the row "Quiet". Stopped departures don't change a
repo's place, but its button says so. The first six lines always have colours of their own.

The order changes only when a repo changes group, or when you reload the page. A line you clicked
holds it: nothing moves until you click that line again or press Escape.

### Links and the light

Item, pull request and train numbers link to GitHub. The page loads nothing from outside.

The light by the clock is green while the data is fresh. It turns amber, with the reason, when a
refresh or the last board read failed, or when the snapshot is more than 30 seconds old. "Merged
today" counts trains, also one that was reverted later.

## The snapshot

`hopper map --json` prints what the map draws: one JSON document, a snapshot of every repo.

```sh
hopper map --json                    # every repo
hopper map --json --repo o/app       # just one
hopper map --json --board-max-age 60 # ask GitHub for the board at most once a minute
```

It reads the board once and otherwise only local train state and lane records (see
[conductor.md](conductor.md)), and it writes nothing, except with `--board-max-age`.

```json
{"v": 1, "generated_at": "2026-12-12T03:55:00Z",
 "repos": [{"repo": "o/app", "enabled": true, "signal": "go",
   "window": {"open": true, "reason": null}, "budget": {"today": 3, "per_day": 5},
   "hopper": {"queued": 12, "in_progress": 1, "in_review": 5, "needs_you": 22,
              "todo": {"takeable": 12, "held": {"needs-owner": 23, "owner-task": 9,
                                               "store-release": 1, "wontfix": 0}},
              "next": [{"ref": "o/app#285", "title": "...", "why": "queue", "url": "..."}]},
   "lanes": [{"lane": "lane-2", "ref": "o/app#12", "claimed_at": "2026-12-12T03:40:00Z"}],
   "platform": {"checked_at": "2026-12-12T03:50:00Z",
                "ready": [{"pr": 256, "item": "o/app#167", "url": "..."}],
                "parked": [{"pr": 260, "reasons": ["touches nginx/*"], "url": "..."}]},
   "train": {"id": "20261211-8", "phase": "ci", "cars": [256, 265], "release_pr": 290},
   "last_train": {"id": "20261211-7", "status": "shipped", "when": "2026-12-11T22:10:00Z"},
   "destination": {"host": "app.example.com", "version_url": "https://app.example.com/version",
                   "commit": null}}]}
```

`v` is the format's version. Times are UTC. The repos are those with an item on the board
(archived items don't count) and those with release trains on, sorted by name. `--repo` always
gives one entry, even for a repo hopper knows nothing about.

| Field | What it is |
|---|---|
| `enabled` | release trains are on for the repo (`hopper train enable`) |
| `signal` | `off`: trains aren't on. `stop`: departures are stopped, for the repo or for all. `go`: the window is open and today's budget isn't spent. `wait`: anything else, also a repo that was never checked |
| `window` | the deploy window now, by the settings last read from GitHub: `{open, reason}`. Null when off or unknown |
| `budget` | trains that merged today, and how many may (`train budget` can lower it). Null when off or unknown |
| `hopper.queued` | Todo items in the queue. A claimed item no longer counts, though it keeps its place |
| `hopper.in_progress`, `in_review`, `needs_you` | items with that status |
| `hopper.todo.takeable` | Todo items a lane may take, by the same rule as `hopper lane next` |
| `hopper.todo.held` | Todo items a lane may not take, by the label that holds them. An item with several counts once, under the first of `owner-task`, `needs-owner`, `store-release`, `wontfix`. `takeable` plus these is every Todo item |
| `hopper.next` | the first 5 takeable items, in lane order; `why` is `queue`, `ready-for-claude` or `priority` |
| `lanes` | who has what: the In progress items claimed on this machine (`hopper claim`, `hopper lane next --claim`), oldest claim first. `lane` is null for an unnamed claim, and names are per repo: `lane-1` can be in several. An item set to In progress without a claim here isn't listed, unless an earlier claim left its record behind: then that one shows |
| `platform` | the cars at the last `train check`, made at `checked_at` (null: never): `ready` to depart, or `parked` with the reasons. Empty when off. A car that has since boarded or shipped stays listed until the next check |
| `train` | the open train: its phase, its cars' PR numbers and its release PR. Null when there is none |
| `last_train` | the latest finished train: `shipped`, `reverted`, `abandoned`, or `revert-failed` (production may be broken, and the owner must act). Null when there is none |
| `destination` | where the repo deploys, from its settings. `host` is null when the URL has none, and `commit` is always null here. Null when no settings are known |

### `--board-max-age SECS`

The map asks for a snapshot every few seconds, and each board read costs API budget that the lanes
and conductors share. With this option hopper keeps the board in
`~/.local/state/hopper/map/board.json` (readable only by you) and asks GitHub again only when the
last try is more than SECS old. A failed read counts as a try, and the last good board is used, so
a GitHub that fails isn't asked more often. Train state and lane records are always read fresh,
but a new claim shows under `lanes` only once the board is read again. The snapshot then has one
more field: `"board": {"read_at": "2026-12-12T03:55:00Z", "error": null}`, where `error` says why
the last read failed. With no good board yet, the command fails.

### What the server adds

`/snapshot.json` is the same document with:

- `destination.commit`: the commit the live site's `version_url` names, asked at most once a
  minute. It is the first whole 40-character commit on that page, else the first shorter one that
  has both letters and digits and no `-` beside it, so a date or a part of a UUID isn't taken for
  one (nor is the short commit in `main-abc1234`). Null when there is none or the site doesn't
  answer within 5 seconds.
- `age_seconds`, `stale` and `error`: how old the snapshot is, and whether and why the last refresh
  failed. The last good one is served until a refresh works.

A `gh` that hangs instead of failing holds up the whole refresh: after 60 seconds it is stopped, and
the map shows the last snapshot as stale.

### Limits

Comments aren't read, so `hopper.next` can't tell a bumped car (`why` is never `bump`). A bump
puts the car first in the queue, but if the queue is edited after that, `hopper lane next` still
takes the bumped car first while the map lists it by its new place.

If a train's state file is damaged, the command fails and names the repo.
