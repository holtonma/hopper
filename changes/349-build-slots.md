### Added

- Build slots: `hopper slot run -- COMMAND` runs a heavy command (a whole test suite, a release build) in one
  of the machine's build slots, and waits in line when none is free; `hopper slot status [--json]` says who
  holds each slot, for how long, and who waits (#349). The machine's own config sets how many with `slots=N`
  (3 when unset). A train's tests take a slot too, ahead of every lane that waits, and a holder that dies
  frees its slot. The guard checks the command inside `hopper slot run` as it checks any other.
