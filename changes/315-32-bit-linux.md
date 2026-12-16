### Fixed

- hopper's Go program compiles on 32-bit Linux again, such as a 32-bit Raspberry Pi OS, where every command that has
  moved to Go failed (#315).
  - `hopper worktree prune` shows the right size there for worktrees of 2 GB and more.
