### Fixed

- `hopper worktree prune` says so when it leaves out a clone that git can't open, such as one with a broken
  `.git/config`. It left the clone out without a word (#314).
