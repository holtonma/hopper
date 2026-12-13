### Added

- `hopper map [--port N] [--no-open]` (#39): builds and starts a small read-only server on this
  machine and opens it in the browser: a transit map with a line per repo, its hopper, cars, train
  and live commit, with departures and the newest events (#67). It needs Go, and `hopper
  doctor` says whether it can run. `hopper map --json --board-max-age SECS` asks GitHub for the
  board at most once every SECS, also while GitHub fails.
