### Added

- Where a train is, for the coming `hopper map` (#42): `train depart` keeps the time it came to
  each stop, writes a `stop` event for it, and the report says how long each stop took. A `ready`
  event says when a repo's number of ready cars changed. Neither is pushed to the owner's phone,
  and the desk waits only for the events it pushes.
