# hopper map

This folder will hold the server behind `hopper map`, a live, read-only map of every repo's
hopper and release trains. For now it's a skeleton that prints its version. It's its own Go
module, standard library only. Build it with `go build -C map` from the repo root, or
`go build` in this folder; both write the binary to `map/map`, which git ignores.

The data it will draw is what `hopper map --json` prints; see [docs/map.md](../docs/map.md).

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
