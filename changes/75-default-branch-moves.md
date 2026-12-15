### Added

- Trains notice that the default branch moved before the review, not at departure (#75):
  - `train assemble` looks again after its tests. New commits are merged into the release branch and
    tested, at most twice; a car that was merged by hand meanwhile is dropped.
  - `train next` says `assemble` as soon as an open train is out of date, and `assemble` replaces it.
  - When the tests fail on the default branch without any car, no car is bumped. `train next` waits
    until the branch moves or the ready cars change.
