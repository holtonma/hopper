### Changed

- The release folder, `<checkout>-train`, is a clone with its own `.git` folder instead of a git
  worktree, so every rex-pair reviewer can review trains in it (#28). An existing one becomes a
  clone in place when no train is open, and a broken one is moved aside and made again.
- `where`, and everything that looks for a repo's checkout, prefers the clone named like the repo
  over others beside it, such as `app-lane1`, and never picks a release folder (#28).
- A repo keeps one release folder: `train assemble` and `train worktree` refuse to use another
  while the one its last train used exists. `train enable` prints the checkout and the release
  folder it will use (#28).
