### Fixed

- A train's tests, and the git hooks and filters that `hopper train assemble` runs, no longer get the `HOPPER_HOME`
  that hopper sets for its own program, so they see what they saw before assemble moved to Go. hopper's own test
  suite now gives the same result under a train as by hand (#355).
