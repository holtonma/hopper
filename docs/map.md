# hopper map

`hopper map` is a live, read-only picture of every repo's hopper and release trains, on this
machine or [your other devices](#on-your-phone), drawn as a transit map.

```sh
hopper map                       # build and start it, and open http://127.0.0.1:7811/
hopper map --port 8080 --no-open # another port, and no browser
```

It runs until Ctrl-C. It needs Go the first time, and again after `map/` changed, to build its
server into hopper's state folder (`~/.local/state/hopper/map/`). `hopper doctor` says whether it
can run. The server is described in [map/README.md](../map/README.md).

## On your phone

```sh
hopper map --lan       # serve the map to this network, and print its private link
hopper map --link      # print the link again
hopper map --new-token # make a new link, and shut out the old one and every device that used it
```

Open the printed link on the phone or the other laptop. It lets that browser in for 90 days; after that,
open the link again. Anyone with the link can read the map, private issue titles included, but change
nothing. This machine needs the link too while `--lan` runs. With `--port N`, give `--link` the same port.

- Use it only on a network you trust: it is plain HTTP, so whoever can watch the traffic can read it.
  Where the network gives machines public IPv6 addresses and filters nothing, the port can be reached from
  the internet too, though nothing answers there without the link.
- Other web programs on the same hostname can receive the map's cookie, since browsers send it to every port
  of a host. Whoever has it can read the map until its 90 days are over or you make a new link. If the
  machine runs web programs that shouldn't see the map, use a hostname only the map has: add one to your
  network's DNS, and put it in the link in place of the name there.
- `--lan` prints the link only on a terminal. Don't run `--link` where the output is kept, such as in a
  log or a Claude session.
- `.local` names need Bonjour, which macOS has and Linux gets from Avahi. If the name isn't found, use the
  second link, with the address.
- macOS may ask whether the map may accept connections, again after each build. Allow it.
- If you follow the link from another website, such as web mail, the first page may say the map is
  private. Choose "Go to the map" there.
- To have the map on the home screen, open it and choose "Add to Home Screen" in the browser's menu. Over
  plain HTTP, Android may add only a shortcut that opens the browser. Links to GitHub open in the browser.
- A map added to the phone's home screen can have its own cookies, and then starts at that page too. When
  its 90 days are over, or after `--new-token`, open the new link in the browser, remove the icon and add
  it again.

In a window narrower than 700 pixels the map is upright: one line below another, each from its hopper down
to its terminus, with no desk. Tap a line to see its card, which has the links to its cars. On a wider touch
screen a tap on the map does the same.

## Always on

```sh
hopper map install --lan # keep it running, also after you log in again (with --port N, if you like)
hopper map uninstall     # stop that
```

On macOS this sets up a launchd agent; on Linux it prints a systemd user unit to install by hand. After an
update, run the same install command again. See [map/README.md](../map/README.md#always-on) for the log and
the rest.

## The page

- **The map**: your desk in the middle and one line per repo that has something going on, dashed when its
  trains are off. A line runs from the hopper (its queued items) past the platform, review, CI, merge, deploy and verify to
  the live site. The grey zones say where that happens: on GitHub, or on the machine the map runs on, by its name.
  Trains slide to their station the moment hopper moves them. Ready cars wait at the
  platform; parked ones stand on the siding. "N need you" in red
  counts the items whose status is Needs you. A car bumped while you watch rolls back to the hopper.
- **Under a repo's name**: what is live and where, `Live: 3ea3f82 at you.github.io/hopper`, and how its last
  train ended, `Last train: sent back in review, 17:47. Nothing merged.` A train that was called off before its
  merge is grey: production is as it was, and nothing needs you. Red means it was reverted, or the revert failed.
- **What a car is**: point at a car, or go to it with Tab, for its title, its PR and issue, and its state:
  ready, parked and why, being tested, or on which train and where. Escape closes it. A click opens the PR.
- **What moves**: only what a hopper process works on now. While `train depart` runs, the track towards the
  train's station flows and the station pulses; while `train assemble` runs, the Platform pulses and says
  `assembling` and for how long. A train that no process works on (it waits for its review, say, or for the
  deploy window) stands still and says `waiting`. Beside every train is its station and the time there:
  `CI · 6 min`. A new train's cars slide from the platform onto the track, and a shipped train runs to the
  terminus. When the light is amber because the snapshot is old or couldn't be read, nobody knows what is
  worked on, so nothing moves. With reduced motion set in your system nothing moves at all; the words
  say the same.
- **The selected line**: click a line or its button. The card shows its next items, what waits for
  you (counts only: the snapshot doesn't list those items), its train, the titles of all its travelling,
  ready and parked cars, and what is live. Each parked car shows its first reason in plain words; tap it for the rest. After five cars, the others are
  behind one more tap.
- **Departures**: the open train or the ready cars, and the last train, of every repo with trains on.
- **Events**: the newest 8. The frequent kinds that are never pushed (`stop`, `ready`, `claimed`,
  `queued`, `started`, `in-review`, `busy`, `idle`) are left out. So is `duplicate`: one that needs you
  comes with a `parked` event, and one that is done needs nobody.

### Which repos come first

The busiest repo is first: nearest the desk, and first among the buttons and departures.

1. A train is out, or being put together.
2. Work is moving: ready cars, or items in progress or in review. The repo with more ready cars is first;
   at the same number, the one with more of those items; then it goes by name. The two are never added
   up. A ready car counts for the repo whose PR it is, also when its issue is in another repo.
3. Something is queued, or needs you: an item with the status Needs you, a Todo item labelled
   `needs-owner` or `owner-task`, a parked car, or a revert that failed.
4. Nothing is going on. Todo items that aren't queued don't count, even if a lane could take them.

Within the other groups the repo with the newest event is first, then it goes by name. Only the
newest 50 events from when the page opened, and those since, count.

Repos in group 4 get no line, only a button in the row "Quiet". Stopped departures don't change a
repo's place, but its button says so. The first six lines always have colours of their own.

The order changes only when a repo changes group, or when you reload the page. A line you clicked
holds it: nothing moves until you click that line again or press Escape. (While a car's tooltip is open,
the first Escape only closes that.) A new order also waits until a shipped train has reached the terminus.

### Links and the light

Item, pull request and train numbers link to GitHub. The page loads nothing from outside.

After an update, stop and start `hopper map` (or, if it is [always on](#always-on), install it again), and
reload its open tabs. A tab that was open since before
the snapshot's format 2 can't tell by itself that it is too old; later ones say so.

The page is live: the server follows hopper's events log and sends each new line to the open pages, so
a train moves within about a second of the event. The rest of the page comes from the snapshot, which
is read again after each event and once a minute. The counts from the board can lag by about a
minute more, since the board is kept that long (see `--board-max-age`). Background tabs read nothing
until you look at them.

The light by the clock is green while the data is fresh. It turns amber, with the reason, when the
live stream is down (the page then asks once a minute, and keeps trying to open it), when a refresh
or the last board read failed, or when the snapshot is more than 200 seconds old. "Merged today"
counts trains, also one that was reverted later.

## Reports

The tab **Reports** (`/reports`) is a page of its own: what slowed the lanes and trains down, from
[`hopper report slow`](conductor.md#what-slows-things-down), one week or day at a time. Nothing of it is drawn on the map.

- **Previous**, **Next**, **Week**, **Day** and the repos are plain links. Each period has its own address, so you can bookmark it, and Back
  works. `/reports` is always this week. Days and weeks are in UTC, and weeks begin on Monday.
- **The biggest**: the three causes that took the most item-hours, each beside the period before. A period that isn't over says so, and is
  compared with the same part of the one before.
- **Every cause**: tap one for its reasons, and the items and trains behind it.
- **The last 8 periods**: the item-hours lost, and how many cars were sent back for a conflict for each time an item went In review. "Nothing
  recorded" means the log has no event of that period, and "before the log" that it began later.

### From a cause to an issue

An open cause has **Create issue**. It opens GitHub's new-issue page in that repo, filled in with the numbers, the period and links to what
waited. Edit it and submit it there: the map writes nothing. The issue isn't on the board until you run `hopper add` and then
`hopper queue add`, as its text says.

- The issue is made from that one repo's report, also when the page shows all repos; then the three repos with the most hours have a button.
- It names only that repo's own issues, PRs and trains. Those of other repos, and sessions, are only counted, and so are reasons
  that hopper's documents don't name: the repo may be public.
- When an open issue was made for the cause before, the page links to that one instead. It knows it by the line "Made from hopper report
  slow, …", so keep that line. A new issue can take some minutes to show.

The page reads a report when you open it, and keeps each one for a minute. Reload for newer numbers.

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
{"v": 2, "generated_at": "2026-12-12T03:55:00Z",
 "repos": [{"repo": "o/app", "enabled": true, "signal": "go",
   "window": {"open": true, "reason": null}, "budget": {"today": 3, "per_day": 5},
   "hopper": {"queued": 12, "in_progress": 1, "in_review": 5, "needs_you": 22,
              "waiting": 1,
              "waiting_items": [{"ref": "o/app#43", "title": "...", "for": ["o/app#67"], "url": "..."}],
              "todo": {"takeable": 12, "held": {"needs-owner": 23, "owner-task": 9,
                                               "store-release": 1, "wontfix": 0}},
              "next": [{"ref": "o/app#285", "title": "...", "why": "queue", "url": "..."}]},
   "lanes": [{"lane": "lane-2", "ref": "o/app#12", "claimed_at": "2026-12-12T03:40:00Z"}],
   "platform": {"checked_at": "2026-12-12T03:50:00Z",
                "ready": [{"pr": 256, "title": "...", "item": "o/app#167", "url": "..."}],
                "parked": [{"pr": 260, "title": "...", "item": null, "reasons": ["touches nginx/*"], "url": "..."}]},
   "train": {"id": "20261211-8", "phase": "ci", "since": "2026-12-12T03:49:00Z", "working": true,
             "cars": [{"pr": 255, "title": "...", "item": "o/app#166", "url": "..."}], "release_pr": 290},
   "assembling": null,
   "last_train": {"id": "20261211-7", "status": "shipped", "when": "2026-12-11T22:10:00Z", "merge_only": false,
                  "cars": [250, 251], "cause": null},
   "merge_only": false,
   "destination": {"host": "app.example.com", "version_url": "https://app.example.com/version",
                   "commit": null}}]}
```

`v` is the format's version; it was 1 while a train's `cars` were only numbers. Times are UTC.
`generated_at` is from just before the train state was read, so the snapshot knows every event of an earlier
second. The repos are those with an item on the board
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
| `hopper.waiting` | items that wait for other issues to ship (`hopper hold`). They need nobody, so they aren't in `needs_you`, and they aren't in `queued` or `todo` either |
| `hopper.waiting_items` | those items; `for` lists the open issues each one waits for |
| `hopper.todo.takeable` | Todo items a lane may take, by the same rule as `hopper lane next` |
| `hopper.todo.held` | Todo items a lane may not take, by the label that holds them. An item with several counts once, under the first of `owner-task`, `needs-owner`, `store-release`, `wontfix`. `takeable` plus these is every Todo item |
| `hopper.next` | the first 5 takeable items, in lane order; `why` is `queue`, `ready-for-claude` or `priority` |
| `lanes` | who has what: the In progress items claimed on this machine (`hopper claim`, `hopper lane next --claim`), oldest claim first. `lane` is null for an unnamed claim, and names are per repo: `lane-1` can be in several. An item set to In progress without a claim here isn't listed, unless an earlier claim left its record behind: then that one shows |
| `platform` | the cars at the last `train check`, made at `checked_at` (null: never): `ready` to depart, or `parked` with the reasons. `title` is the PR's, null when unknown, and `item` its hopper item, null when it has none. Empty when off. A car that has since boarded or shipped stays listed until the next check |
| `train` | the open train: its phase, `since` when it is there (null: unknown), its cars and its release PR. `working`: a `train depart` process works on it now, on this machine. Null when there is none |
| `assembling` | the train that a `train assemble` process puts together now: `{id, since, testing}`, where `testing` has the numbers of the PRs whose tests run at this moment. Null when there is none, or a train is open |
| `last_train` | the latest finished train: `shipped`, `reverted`, `abandoned`, or `revert-failed` (production may be broken, and the owner must act). `merge_only`: it deployed nothing. `when`: when it shipped or was called off; for a `reverted` or `revert-failed` train, when it merged. `cars`: the numbers of its PRs. `cause`: why an abandoned train was called off: `review` (a car of it was bumped before CI), `ci`, `car-changed`, `base-moved` (the default branch moved) or `conductor` (by hand); null for other trains, and for those abandoned before hopper kept it. `last_train` is null when there is none |
| `merge_only` | the repo has nowhere to deploy (`deploy.none`), so its trains end when they merge |
| `destination` | where the repo deploys, from its settings. `host` is null when the URL has none, and `commit` is always null here. Null when no settings are known, and for a merge-only repo |

### `--board-max-age SECS`

The map asks for a snapshot after every event and once a minute, and each board read costs API budget that the lanes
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
- `machine`: the name of the machine the server runs on, empty when it has none.
- `age_seconds`, `stale` and `error`: how old the snapshot is, and whether and why the last refresh
  failed. The last good one is served until a refresh works.

A `gh` that hangs instead of failing holds up the whole refresh: after 60 seconds it is stopped, and
the map shows the last snapshot as stale. After an update, a refresh first waits for hopper's own Go
program to be built, at most 5 minutes. A page that is open keeps its last snapshot meanwhile; one
opened during the build waits for it. `hopper map --json` needs that program too.

### Limits

Comments aren't read, so `hopper.next` can't tell a bumped car (`why` is never `bump`). A bump
puts the car first in the queue, but if the queue is edited after that, `hopper lane next` still
takes the bumped car first while the map lists it by its new place.

If a train's state file is damaged, the command fails and names the repo.
