### Fixed

- With `deploy.rerun_failed_ci`, `hopper train depart` asked GitHub only once to cancel a deploy run that it gave
  up on, so a short GitHub outage at that moment left the run alive, and it could deploy the train after the
  rollback (#269). Depart now repeats a request that failed while it waits for the run to stop, within the same
  6 minutes.
