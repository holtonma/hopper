### Fixed

- `hopper worktree prune` asks git once about a folder that the config names and that is under a root too. When git
  hung there, it waited a minute and printed the same note each time (#320).
