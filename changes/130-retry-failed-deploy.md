### Added

- `hopper train depart` tries a failed deploy once more before it rolls back, when `version_url` still
  shows the commit from before the train (#130). It re-runs the failed jobs of the `deploy.on_merge` run,
  or runs `deploy.command` again, and the train's report names the failed jobs. A second failure, a live
  version that changed or can't be read, and a failed verification still revert the train as before.
