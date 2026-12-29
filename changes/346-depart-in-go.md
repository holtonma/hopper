### Changed

- All of `hopper train depart` is in the Go program: the deploy, its checks, the rollback and the revert, a train's
  `--revert` and `--redeploy`, merge-only trains, and the cars that go back (#346, closes #100). Options, output, exit
  codes, events and the files a train leaves stay the same, and a departure that an older hopper started is finished
  by the new one. One process holds the train lock for the whole departure, and depart no longer needs jq.
- The train lock no longer gets a second mark from the Go program while depart merges, which #345 added: the one
  process that holds it is the Go program, and a depart that is killed is taken over at once, as before #345.
