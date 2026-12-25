### Changed

- `hopper train assemble` and `hopper train worktree` are in the Go program, and so are the merge rules (#343, part of
  #100). Options, output, exit codes, the events and the files a train leaves stay the same, and depart takes a train
  that Go assembled as before.
- When a train's tests fail, their whole log is kept in `test-logs/` in the repo's trains folder, and the bump's
  comment names the tests that failed and the log's file there (#343). Local paths in the tests' names are taken
  out before they are published, and a log that can't be copied there stops assemble before the bump.
- A command of the train's `tests` has 24 hours to finish, and gets nothing on stdin (#343).
