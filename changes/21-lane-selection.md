### Added

- Lane selection (#21): `hopper lane next OWNER/REPO [--claim]` picks a lane's next item
  (bumped cars, the queue, `ready-for-claude`, then priority; skips `needs-owner`,
  `owner-task`, `store-release`, `wontfix` and anything not in Todo), with its Duet prep,
  owner answers and open PR, and claims it under a lock so two lanes never take the same
  item. `hopper train settings` prints the validated settings from the default branch.
  `worktree` on an issue with an open PR checks out that PR's branch.
