### Changed

- `hopper worktree prune` is now in Go, and needs it. What it prints and which worktrees can go stay the same (#282).
  - `--remove` asks GitHub and reads the board again right before it removes a worktree, not only the checks on this
    computer, and so takes about a second longer.
  - More that it can't find out keeps a worktree: a git that fails or hangs, a panes folder that it can't read, and
    an issue in the branch's settings that isn't one.
- `hopper checkout-state` and `hopper worktree` stop with an error when git can't read a repo's default branch,
  where they guessed `main` (#282).
