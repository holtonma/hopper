### Changed

- `hopper train bump`, `hopper train abandon` and `hopper train followups`, and the train's report that depart and
  followups write, are in the Go program (#344, part of #100). Options, output, exit codes, events and files stay the
  same.

### Fixed

- `gh` no longer gets the `HOPPER_HOME` that hopper sets for its own program, as before the commands that run it
  moved to Go (#344).
