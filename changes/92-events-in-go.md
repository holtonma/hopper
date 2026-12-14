### Added

- The move from shell to Go starts (#92, part of #56): `hopper events` and the writing of the
  events log are now in a Go program in `cli/`. hopper builds it on first use and again after an
  update, into the checkout's own `.build/`, so an update is still a `git pull`. **Go is now needed
  for `hopper events` and for the notifications of the conductor and the desk**; without it the
  other commands work and say that the event wasn't recorded. `hopper doctor` says whether it can
  be built. The options, output, exit codes and the log stay the same, but `--since` and `--wait`
  now take numbers with leading zeros as decimal, and a log that can't be read is an error.
