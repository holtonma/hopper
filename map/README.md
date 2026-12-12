# hopper map

This folder will hold the server behind `hopper map`, a live, read-only map of every repo's
hopper and release trains. For now it's a skeleton that prints its version. It's its own Go
module (Go 1.24 or newer, standard library only). Build it with `go build -C map` from the
repo root, or `go build` in this folder; both write the binary to `map/map`, which git
ignores. `make test-map` runs its checks.
The data it will draw is what `hopper map --json` prints; see [docs/map.md](../docs/map.md).
