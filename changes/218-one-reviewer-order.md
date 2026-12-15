### Added

- `lanes.reviewers` in `.hopper/conductor.json` (#218): one order of reviewers for lanes and trains, such as
  `["agy", "codex", "claude"]`. `lanes.reviewer` with `lanes.fallback` still works and means the same list.
  `hopper train validate` refuses a list, written either way, with a repeated or unknown name.

### Changed

- `hopper train settings` gives the one resolved order, whichever way it was written (#218). With `--json`,
  `lanes` always has `reviewers`, and `reviewer` and `fallback` too, for a rex-pair that reads those.
- A reviewer's usage limit no longer ends a train's review (#218): the conductor runs the round on the next
  reviewer in the order, and only waits, for the earliest reset, when all of them are limited. `needs-you` is
  never for a limit.
