### Added

- Trains run the repo's commands and git hooks with `HOPPER_SLOT=train` (#58), so a repo can give
  its train and each of its lanes their own test database or port. `docs/conductor.md` has
  examples, under "Tests that run at the same time".
