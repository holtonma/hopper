### Added

- `hopper worktree prune` (#31) lists the worktrees that are merged, clean, idle and not in use, and says
  why the others stay. `--yes` removes them, never with `--force`, and `--from` only those in a list
  you saved and looked at, if nothing changed since, ignored files included. `--install` adds a
  daily run that only lists and records a `prunable` event, which the desk pushes.
