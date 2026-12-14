### Added

- The shared core of the Go program, and the first train commands on it (#93, part of #56):
  `hopper train validate`, `train window` and `train settings`. **Go is now needed for these, and for
  `train enable`, `check`, `next`, `assemble` and `depart`**, which check the settings with the same
  rules; without it the settings count as broken and no train departs. `train status`, the status line and
  `hopper map --json` work without it. Output and exit codes stay the same, but settings with two JSON
  values or a NUL byte, with a list inside a window's `days`, or with a time zone file that isn't a
  zone or that counts leap seconds (`right/UTC`) are now refused. So are numbers that aren't plain whole
  numbers of at most 9 digits (`3.0`, `3e0`, `03`; **`trains.every_hours` can't be a fraction any more**), and
  settings nested more than 16 levels deep, and commands with a newline, a tab or another control character
  in a word: `["bash", "-c", "true\nfalse"]` ran as `bash -c true false`, so a failing test passed.
  A default branch with a `#`, `+` or `&` in its name now works.
