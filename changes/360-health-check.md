### Added

- `hopper health` shows the machine that lanes share: its load, how long it waits on the disk, its free
  space, the problems that are open and the build slots (#360). `hopper health check` measures once, and
  records a `health` event when a problem starts and a `health-cleared` event when it ends: the load or the
  waiting on the disk over a limit for some minutes, a disk running out of space, or a job an agent started
  that is still busy after 2 hours. The events name the machine, and the lane or job behind it, and the desk
  pushes them. `hopper health install` runs the check every minute. The limits are `health.*` keys in the
  machine's own config (`docs/conductor.md`, "Machine health"). It never stops a process or deletes a file.
