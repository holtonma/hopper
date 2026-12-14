### Added

- For contributors: `map/`, the Go module behind `hopper map`. `make check` runs its checks through `make test-map` when Go is installed,
  and a `go` CI job runs them on macOS and Linux (#37). The checks are gofmt, `go vet`, race
  tests, staticcheck, govulncheck and a test that keeps the module free of dependencies, and
  the module needs Go 1.27.5, which Go 1.21 or later downloads by itself (#55).
