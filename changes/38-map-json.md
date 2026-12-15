### Added

- `hopper map --json [--repo O/R]` (#38): one JSON snapshot of every repo's hopper and release
  trains, from one board read and local state, including how many Todo items a lane could take
  and which labels hold the rest. See `docs/map.md`.

### Changed

- `train status` works out the deploy window now, from the settings last read, instead of
  repeating the last check's answer (#38).
