### Changed

- For contributors: an ordinary pull request no longer runs the whole test suite on GitHub's Mac runners (#362).
  There it runs the Go tests, a parse of every script with the Mac's `/bin/bash` (bash 3.2), and the shell tests
  listed in `test/macos-tests`, the ones about launchd, install, bash 3.2, BSD tools and paths; Linux still runs
  everything. A train's release PR runs the whole Mac suite before anything merges, as do a pull request that changes
  CI, the test runner or that list, and one with the label `full-mac-tests` (add it, then re-run all jobs). After a
  merge without a train, `main` runs the whole Mac suite unless it already passed in full on the same files. The
  required check `test (macos-latest)` keeps its name, and its summary says which run it was.
