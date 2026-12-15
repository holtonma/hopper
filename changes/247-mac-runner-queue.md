### Changed

- For contributors: hopper's own trains wait up to 90 minutes for CI instead of 40 (#247), so a queue for
  GitHub's Mac runners doesn't end a good train. CI no longer repeats the Mac tests on `main` after a train's
  merge when they passed on the same files in its release PR, and a newer push never cancels the run of a
  `release/*` branch.
