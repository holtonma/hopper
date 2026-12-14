### Added

- The commands that read the board and the checkouts are in the Go program (#95, part of #56): `hopper
  list`, `next`, `queue` (showing it), `brief`, `name` and `where`. **Go is now needed for these, and for
  `hopper worktree` and `train worktree`**, which use them. Options, output, order and exit codes stay the
  same, except that a board GitHub didn't give whole, and an issue that `gh` didn't print as JSON, are now
  errors instead of a shorter list or an empty answer. When the program can't run, or the
  checkout set in the config is gone, `train check`, `train enable` and `train worktree` say so instead of "no
  local checkout", and `train check` counts it as a problem, so no train departs.
- `hopper worktree` and the train commands refuse a checkout with a line end in its path (#95). Cut short, it
  could be the folder of another repo.
