### Added

- `deploy.rerun_failed_ci` (#110), off by default: when required CI fails on the merge commit while the
  `deploy.on_merge` workflow waits for it, `hopper train depart` re-runs the failed jobs once. One
  unreliable test no longer has to revert a whole train, and the train's report names it under `CI
  re-runs`. A second failure, a failed deploy or a failed verification is handled as before.
  Nothing is re-run when the deploy workflow's file mentions `workflow_run` or can't be read.
  When depart gives up while the deploy run still waits for re-run CI, it cancels that run before the
  rollback, so it can't deploy the train afterwards.
