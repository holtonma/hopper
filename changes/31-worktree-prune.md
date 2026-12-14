### Added

- `hopper worktree prune` (#31) lists the worktrees that are merged, clean, idle and not in use, and says
  why the others stay. `--remove PATH` removes one, after checking it again, and never with `--force`. A
  worktree with ignored files that can't be rebuilt, such as `.env`, always stays. `--install` adds a
  daily run that only lists and records a `prunable` event, which the desk pushes.
