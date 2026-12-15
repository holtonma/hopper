### Added

- `hopper train enable`, `disable`, `stop` and `start` are in the Go program (#243, part of #99 and #56). **Go is now
  needed for `disable` and `start` too.** `train stop`, the kill switch, works without it: when the program isn't
  built, must be built again or breaks off, hopper's shell stops the departures, before it builds anything. Options,
  output, exit codes and files stay the same, except that `stop`, `start` and `disable` no longer ask for `gh` and
  `jq`, which they don't use, nor `enable` for `jq`. Without Go, `enable` says that it needs it, instead of "the
  settings couldn't be checked".

### Fixed

- With a `..` after a link in `XDG_STATE_HOME`, the Go program kept the events log in another folder than
  hopper's shell commands, and the train guard looked for the enabled repos in another folder, so it refused
  nothing (#243).
