### Added

- `hopper checkout-state [DIR]` (is a folder a clean place to start: default branch,
  nothing uncommitted or unpushed) and `hopper worktree REF` (a fresh worktree for an issue,
  on its own untracked branch from origin's default, the issue recorded). The skill checks
  the folder before claiming and offers a worktree instead of working on top of someone
  else's changes (#13).
