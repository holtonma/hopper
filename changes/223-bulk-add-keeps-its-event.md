### Fixed

- `hopper add --repo --open` (or `--dependabot`) that stops partway, because a lane holds the repo's lock
  or an add fails, still prints how many it added and records that on the map (#223).
