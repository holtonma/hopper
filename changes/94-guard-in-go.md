### Added

- The train guard is in Go and reads commands with a real shell parser (#94, part of #56), instead of
  matching text. **It now needs Go, and without a working build it blocks every command** where its hook
  is installed; `hopper doctor` says so.
  - It also sees commands inside `if`, `for`, `{ }`, functions and here-documents, behind `sudo -u`,
    `timeout`, `xargs` and `find -exec`, and more ways to name a repo, a remote or a branch.
  - A `git push` to an enabled repo, a `git`, `gh` or `hopper train` subcommand, or the program of a
    command about pushing or merging, must be written out: one in a variable is blocked.
  - `git checkout main && git push` is blocked from any branch: what a command changes first counts.
  - Comments no longer count, and reading rex-pair's review records with `2>/dev/null` or `2>&1` is fine.
  - A crash, a kill, a hang or trains state that can't be read now blocks. Before, an empty `enabled`
    file, or `hopper train depart` with another command on the next line, let commands through.
