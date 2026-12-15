### Fixed

- With `deploy.rerun_failed_ci`, `hopper train depart` said that a deploy run it cancelled "can't deploy
  after the rollback" as soon as GitHub accepted the request, though a running step could still finish and
  put the train live (#233). It now waits up to 6 minutes for the run to be over before it rolls back. When it
  doesn't see the run stop, its message and the train's report say so and ask you to check the run.
