### Added

- `hopper lane next` exits 4 when GitHub can't be reached, or another lane holds the lock for too long:
  nothing is wrong, so a lane can ask again later instead of stopping (#149).

### Fixed

- A short network problem no longer fails a command: reads from GitHub are tried up to 3 times after a
  connection error, a timeout or a 5xx answer. Writes are still sent once (#149).
- The waits of `hopper train depart` count the time their reads take, so a slow or failing network can't
  stretch a train's timeouts (#149).
- `hopper lane next` and `hopper worktree` show GitHub's own error when they can't read an item's comments
  or pull requests, instead of only pointing at `gh auth status` (#149).
