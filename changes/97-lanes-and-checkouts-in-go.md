### Changed

- `hopper lane next`, `checkout-state` and `worktree` are now in hopper's Go program, so they need Go: without it a lane
  claims nothing. What they do and print is the same, and `worktree prune` hasn't moved (#97).
- `hopper worktree` stops a git that hangs: after 10 minutes for a fetch, and 30 for making the worktree (#97).

### Fixed

- `hopper checkout-state` counted a file that is renamed only in the work tree (after `git add -N`) more than once (#97).
