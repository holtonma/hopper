### Added

- `hopper lane collisions [OWNER/REPO] [--days N] [--json]`: how often cars go back to their lanes because of a
  conflict, in which files and with which merged PRs, and the trend by week (#256).
- Events say why: `bumped`, `parked`, `abandoned` and `stopped` have a `reason`. A car that conflicts also has the
  files, the PRs that changed them, and whether git finds the conflict too (#256).
- `hopper status REF needs-you --reason CODE` says why an item is parked, and `--duplicate-of REF2`, also with
  `done`, which item it repeats (#256).
