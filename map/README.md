# hopper map

This folder holds the server behind `hopper map`, a live, read-only map of every repo's hopper and
release trains. It's its own Go module, standard library only, and one binary: the page is
embedded. `hopper map` builds and starts it; see [docs/map.md](../docs/map.md) for that and for the
snapshot's format.

To work on it without touching the real board, start it with any script that answers like hopper:

```sh
go run . --hopper /full/path/to/a/script --port 7899
```

## What it serves

Only on 127.0.0.1, and only GET and HEAD.

| Route | What |
|---|---|
| `/`, `/map.css`, `/layout.js`, `/map.js` | the page. `layout.js` holds the geometry and the wording as pure functions, which `test/unit/map_page.bats` runs in Node; `map.js` reads the data and draws |
| `/snapshot.json` | `hopper map --json` with the live commits, refreshed when it is asked for and 5 seconds have passed. 502 and `{"error": ...}` when there has been none yet |
| `/events.json` | `{"end": 153, "events": [...], "reset": false}`: the newest 50 events, oldest first |
| `/events.json?since=N` | the events after line N; ask again with `since` set to the last `end`. When the log is shorter than N, the newest 50 and `"reset": true` |

## Rules it keeps

- It changes nothing. `internal/hopper` is the only package that starts a process, and it can run
  only `hopper map --json --board-max-age 60`, `hopper events --json --since N` and `hopper events
  --end`. Tests (`readonly_test.go` and the package's own) fail on anything else. A new command
  must be read-only, and goes into both the package and its test.
- When the map stops, or a command takes too long, the command's whole process group is killed, so
  no `gh` is left running.
- The snapshot can hold titles of private issues. So a request must name this machine in its Host
  header (or any web page could read the map through DNS rebinding), and the page may load and
  send nothing elsewhere. Both are in `secure` in `internal/server`.
- Text from the board and the events log is data: the page sets it with `textContent`. Its only
  outside addresses are links to GitHub and the footer's two links.

## Go version

`go.mod` names Go 1.27.5. An older installed Go, 1.21 or later, downloads that version by
itself the first time you build or test here. If `GOTOOLCHAIN=local` is set it can't, and go
stops with "go.mod requires go >= 1.27.5": unset it, or install Go 1.27.5 or newer.

## Checks

`make test-map`, from the repo root, runs `scripts/go-checks`. `make check` and the `go` CI
job run it too. In order, stopping at the first failure:

1. `gofmt -l`: no file needs formatting.
2. `go vet ./...`
3. `go test -race ./...`, which includes a test that `go.mod` has no dependencies.
4. `staticcheck ./...`
5. `govulncheck ./...`: no known security hole in the code or the standard library it uses.

`scripts/go-checks` pins the versions of staticcheck and govulncheck and builds them into
`.deps/go/`, so they're never dependencies of this module.

On your machine, a check that can't run is skipped with one sentence: all of them without Go,
the race detector without cgo, a tool that can't be downloaded, and govulncheck offline. CI
never skips one.

govulncheck reads the current list of known holes on every run. When a new one in the
standard library affects this code, the `go` jobs fail for every pull request, and release
trains wait, until the fix: raise the version in `go.mod` to the release that closes it.
