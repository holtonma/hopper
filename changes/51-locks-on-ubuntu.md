### Fixed

- On Ubuntu 26.04, two lanes claiming at once could take the same item, and two event writers
  could write at once: its `mkdir` can report success to both, so hopper's locks no longer rely
  on that. With three or more lanes, clearing a dead lane's lock could let two in. A writer
  killed while appending an event no longer blocks every later event. `HOPPER_LANE_TRACE=<file>`
  records each step of the lane lock (#51, #27).
