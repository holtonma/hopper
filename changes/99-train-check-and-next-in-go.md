### Changed

- `hopper train check` and `hopper train next`, and the gate that assemble and depart use too, are in the Go program
  (#99, part of #56). **Go is now needed for both.** Without it they say so and exit 1, and no train departs, as before.
  Options, output, exit codes and files stay the same.
- They stop when GitHub gives only a part of the board, instead of deciding from that part (#99).

### Fixed

- Green CI of an older commit made a car ready when GitHub hadn't caught up with the pull request's head yet. Only
  the results of the exact head count now; `hopper train next` looks again after 3 minutes (#99).
- A car whose file names GitHub gave only in part isn't ready: one that is missing could be an excluded one (#99).
- `hopper train depart` stops when it can't tell which session it runs in, instead of taking an old push check
  for this session's (#99).
- `hopper train next` gave a time that had passed when departures open again on the day that clocks go back, and a
  later one than it should when the window opens in the hour that clocks skip (#99).
