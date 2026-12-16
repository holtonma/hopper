# hopper map

This folder holds the server behind `hopper map`, a live, read-only map of every repo's hopper and
release trains. It's its own Go module, standard library only, and one binary: the page is
embedded. `hopper map` builds and starts it; see [docs/map.md](../docs/map.md) for that and for the
snapshot's format.

To work on it without touching the real board, start it with any script that answers like hopper:

```sh
go run . --hopper /full/path/to/a/script --events /path/to/events.jsonl --port 7899
```

## What it serves

Only GET and HEAD, and only on 127.0.0.1 unless `--lan` is given (see "On the local network").

| Route | What |
|---|---|
| `/`, `/map.css`, `/dom.js`, `/layout.js`, `/live.js`, `/map.js` | the map's page. `layout.js` holds the geometry, the wording and what an event does to the map, and `live.js` when to read what; `test/unit/map_page.bats` runs both in Node. `map.js` draws, and `dom.js` is what it shares with the reports page |
| `/reports`, `/report.js`, `/reports.js` | the [reports page](../docs/map.md#reports), with `map.css` and `dom.js`. `report.js` holds the periods, the words and the issue's text, and `reports.js` draws; `test/unit/reports_page.bats` runs both |
| `/report.json?from=2026-12-07&to=2026-12-13` | `hopper report slow --json` for one day, or one week from a Monday, with the 8 periods up to it. `&repo=o/app` is for one repo, and then `&issues=1` adds its issues made from a report. 400 for anything else, and 502 when hopper fails. `internal/reports` runs one at a time and keeps each answer for a minute |
| `/manifest.webmanifest`, `/icon.svg`, `/icon-180.png`, `/icon-192.png`, `/icon-512.png` | what a phone needs for its home screen. `internal/install` makes them; the PNGs are drawn when first asked for |
| `/snapshot.json` | `hopper map --json` with the live commits, refreshed when it is asked for and 5 seconds have passed, or an event came since the last refresh began (then at least 2 seconds after that one ended). 502 and `{"error": ...}` when there has been none yet. `hopper events --end` runs first, as it has the time to build hopper's Go program after an update |
| `/events.json` | `{"end": 153, "events": [...], "reset": false}`: the newest 50 events, oldest first |
| `/events.json?since=N` | the events after line N; ask again with `since` set to the last `end`. When the log is shorter than N, the newest 50 and `"reset": true` |
| `/events` | the live stream, as Server-Sent Events, from the log's end on. `/events?since=N`, or a `Last-Event-ID` header, starts after line N. 503 when the log can't be read |

The stream's messages:

| Event | Id | Data |
|---|---|---|
| `event` | its line number in the log | the event, with its `text` cut to 1,000 characters |
| `reset` | 0 | `{}`: the log was cut short or replaced, or is shorter than N, and starts again from its first line |
| `heartbeat` | none | `{}`, every 15 seconds |

`internal/follow` reads the log once a second for all streams, and keeps its newest 10,000 lines. A
line that isn't a JSON object is left out, but keeps its number.

## On the local network

`hopper map --lan` listens on every network address of the machine, IPv4 and IPv6. The map stays
read-only, and every request needs the private link or the cookie it was swapped for:

- The token is 32 random bytes in the file `token` beside the built server, for this user only (mode
  600). `hopper map` makes and replaces it; the server only reads it, on every request, and refuses
  everyone when other users could read it, or when it isn't a regular file (a named pipe doesn't hold
  it up). It compares in constant time, and logs no requests.
- `/?t=TOKEN` sets a cookie (HttpOnly, SameSite=Strict, 90 days) and redirects to `/`, so the
  token leaves the address bar. Only `/` takes a token.
- The cookie is its expiry and a signature of that, made with the token, which can't be turned back into the
  token. The server checks both, so a copied cookie ends after 90 days too, as does a stream it opened.
  Using the map doesn't renew it; opening the link again does.
- The cookie's name ends in the map's port (`hopper_map_7811`), so two maps on one host don't replace each
  other's cookies. But browsers send it to every port of the host, so other web programs on the same hostname
  can receive it, and read the map with it. Where that matters, use a hostname only the map has.
- Everything else without the cookie, unknown paths too, gets the same 401 page.
- `hopper map --new-token` ends the old link and every cookie at once. An answer under way becomes a
  401, and an open `/events` stream ends before it sends anything more.

It is plain HTTP, so anyone who can watch the network's traffic can read the titles, the link and the cookie.
Use it only on a network you trust. Where the network gives machines public IPv6 addresses and filters
nothing, the port can be reached from outside too, though nothing answers there without the token.

`--lan` and `--link` need `--token-file`; `--name` is the machine's name for the link, and `--show-link`
prints the link at the start.

## Always on

`hopper map install [--lan] [--port N]` keeps the map running without a terminal. On macOS it builds the
server, writes a launchd agent (`~/Library/LaunchAgents/com.github.holtonma.hopper.map.plist`) and starts it.
The agent runs `hopper map --no-open` when you log in, and again when it stops, at most once every 30
seconds. `--dry-run` prints the plist and changes nothing; `hopper map uninstall` stops and removes the agent.

- **After an update**, run the same install command again, with the same options: the running server stays the
  old one until then. That is also how to change the options.
- **The link** of `--lan` is never in the output or the log. Print it with `hopper map --link`, and the same
  `--port`.
- **What it gets**: a `PATH` with the folders of hopper, jq, gh and go (go to build the server again after an
  update), and `XDG_STATE_HOME`, `XDG_CONFIG_HOME`, `GH_CONFIG_DIR`, `HOPPER_OWNER` and `HOPPER_PROJECT` when they
  are set as you install it. The folders must be absolute paths: the map doesn't start in the folder you are in.
  A `GH_TOKEN` isn't passed on, so log in with `gh auth login`.
- **The log** is `map.log` in hopper's state folder (`~/.local/state/hopper/`). When it is over 1 MB as the
  map starts, it is copied to `map.log.1` and emptied.
- **The macOS firewall**, when it is on, may ask with `--lan` whether the server may accept connections, and
  again after each build.

On Linux, `hopper map install` prints a systemd user unit instead, with the commands to enable it, and writes
nothing. Its output goes to the journal: `journalctl --user -u hopper-map`.

## Rules it keeps

- It changes nothing. `internal/hopper` is the only package that starts a process, and it can run
  only `hopper map --json --board-max-age 55`, `hopper events --json --since N`, `hopper events
  --end` and `hopper report slow [OWNER/REPO] --from DATE --to DATE --periods 8 --json [--issues]`. Tests (`readonly_test.go` and the package's own) fail on anything else, and on any function that writes a file;
  `internal/door` may use `os.OpenFile`, but only with the flags that read without waiting. A new command
  must be read-only, and goes into both the package and its test.
- When the map stops, or a command takes too long, the command's whole process group is killed, so
  no `gh` is left running.
- The snapshot can hold titles of private issues. So a request must name this machine in its Host
  header (or any web page could read the map through DNS rebinding), or with `--lan` have the cookie,
  and the page may load and send nothing elsewhere. These are `onlyHere`, `onlyInvited` and `headers` in
  `internal/server`; `internal/door` checks the token and the cookie.
- Anyone can append to the events log. So each line is decoded and encoded again before it is sent:
  a raw line break in it could otherwise add fields to the stream.
- Text from the board and the events log is data: the pages set it with `textContent`. Their only
  outside addresses are links to GitHub and the footer's two links.
- "Create issue" is such a link, to GitHub's new-issue page: the person submits the issue there, not the map. The repo may be public, so
  the text names nothing of another repo (`issueAddress` in `report.js`).

## Go version

`go.mod` names Go 1.27.5. An older installed Go, 1.21 or later, downloads that version by
itself the first time you build or test here. If `GOTOOLCHAIN=local` is set it can't, and go
stops with "go.mod requires go >= 1.27.5": unset it, or install Go 1.27.5 or newer.

## Checks

`make test-map`, from the repo root, runs `scripts/go-checks`. `make check` and the `go` CI
job run it too. For this module and then `cli/`, in order, stopping at the first failure:

1. `gofmt -l`: no file needs formatting.
2. `go vet ./...`, for this machine and then for 32-bit Linux (`GOOS=linux GOARCH=arm`).
3. `go test -count=1 -race ./...`, which includes a test that `go.mod` has no dependencies.
4. Every package but `package main` has at least 90% of its statements run by the tests.
5. `staticcheck ./...`
6. `govulncheck ./...`: no known security hole in the code or the standard library it uses.

`scripts/go-checks` pins the versions of staticcheck and govulncheck and builds them into
`.deps/go/`, so they're never dependencies of this module.

On your machine, a check that can't run is skipped with one sentence: all of them without Go,
the race detector without cgo, a tool that can't be downloaded, and govulncheck offline. CI
never skips one.

govulncheck reads the current list of known holes on every run. When a new one in the
standard library affects this code, the `go` jobs fail for every pull request, and release
trains wait, until the fix: raise the version in both `go.mod` files to the release that closes it.
