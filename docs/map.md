# hopper map

`hopper map` will be a live, read-only picture of every repo's hopper and release trains. So
far it has its data: `hopper map --json` prints one JSON document, a snapshot of every repo.

```sh
hopper map --json                # every repo
hopper map --json --repo o/app   # just one
```

It reads the board once and otherwise only local train state (see
[conductor.md](conductor.md)), and it writes nothing. Without `--json` it exits 2 for now.

```json
{"v": 1, "generated_at": "2026-12-12T03:55:00Z",
 "repos": [{"repo": "o/app", "enabled": true, "signal": "go",
   "window": {"open": true, "reason": null}, "budget": {"today": 3, "per_day": 5},
   "hopper": {"queued": 12, "in_progress": 1, "in_review": 5, "needs_you": 22,
              "todo": {"takeable": 12, "held": {"needs-owner": 23, "owner-task": 9,
                                               "store-release": 1, "wontfix": 0}},
              "next": [{"ref": "o/app#285", "title": "...", "why": "queue", "url": "..."}]},
   "lanes": [],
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
| `lanes` | always empty for now |
| `platform` | the cars at the last `train check`, made at `checked_at` (null: never): `ready` to depart, or `parked` with the reasons. Empty when off. A car that has since boarded or shipped stays listed until the next check |
| `train` | the open train: its phase, its cars' PR numbers and its release PR. Null when there is none |
| `last_train` | the latest finished train: `shipped`, `reverted`, `abandoned`, or `revert-failed` (production may be broken, and the owner must act). Null when there is none |
| `destination` | where the repo deploys, from its settings. `host` is null when the URL has none, and `commit` is always null here. Null when no settings are known |

Comments aren't read, so `hopper.next` can't tell a bumped car (`why` is never `bump`). A bump
puts the car first in the queue, but if the queue is edited after that, `hopper lane next` still
takes the bumped car first while the map lists it by its new place.

If a train's state file is damaged, the command fails and names the repo.
