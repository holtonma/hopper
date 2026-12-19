### Added

- A release train with one car whose release branch has exactly the car's files no longer waits for the same
  checks on the release PR, where GitHub doesn't require them there. With the new `setup` setting it skips the
  train's `tests` too. A `reused` event and the train's report say why. Every gate and review stays, and any
  other train is tested as before (#329).
- `setup` in `.hopper/conductor.json`: commands that prepare the release folder. They run before `tests`, also when
  those are skipped (#329).
- `trains.reuse_checks: false` turns the reuse off (#329).
