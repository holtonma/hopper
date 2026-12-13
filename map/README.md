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

Only on 127.0.0.1, and only GET and HEAD.

| Route | What |
|---|---|
| `/`, `/map.css`, `/layout.js`, `/live.js`, `/map.js` | the page. `layout.js` holds the geometry, the wording and what an event does to the map, and `live.js` when to read what; `test/unit/map_page.bats` runs both in Node. `map.js` draws |
| `/snapshot.json` | `hopper map --json` with the live commits, refreshed when it is asked for and 5 seconds have passed, or an event came since the last refresh began (then at least 2 seconds after that one ended). 502 and `{"error": ...}` when there has been none yet |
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

## Rules it keeps

- It changes nothing. `internal/hopper` is the only package that starts a process, and it can run
  only `hopper map --json --board-max-age 55`, `hopper events --json --since N` and `hopper events
  --end`. Tests (`readonly_test.go` and the package's own) fail on anything else, and on any function that writes a file. A new command
  must be read-only, and goes into both the package and its test.
- When the map stops, or a command takes too long, the command's whole process group is killed, so
  no `gh` is left running.
- The snapshot can hold titles of private issues. So a request must name this machine in its Host
  header (or any web page could read the map through DNS rebinding), and the page may load and
  send nothing elsewhere. Both are in `secure` in `internal/server`.
- Anyone can append to the events log. So each line is decoded and encoded again before it is sent:
  a raw line break in it could otherwise add fields to the stream.
- Text from the board and the events log is data: the page sets it with `textContent`. Its only
  outside addresses are links to GitHub and the footer's two links.

## Go version

`go.mod` names Go 1.27.5. An older installed Go, 1.21 or later, downloads that version by
itself the first time you build or test here. If `GOTOOLCHAIN=local` is set it can't, and go
stops with "go.mod requires go >= 1.27.5": unset it, or install Go 1.27.5 or newer.

## Checks

`make test-map`, from the repo root, runs `scripts/go-checks`. `make check` and the `go` CI
job run it too. For this module and then `cli/`, in order, stopping at the first failure:

1. `gofmt -l`: no file needs formatting.
2. `go vet ./...`
3. `go test -race ./...`, which includes a test that `go.mod` has no dependencies.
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
