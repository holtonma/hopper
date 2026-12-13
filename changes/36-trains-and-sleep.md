### Added

- Release trains and a Mac that sleeps (#36):
  - When the deploy or rollback command fails, `train depart` first checks the workflow runs and
    `version_url`, and reverts only when the deploy really failed.
  - Waits try again after network errors, and time spent asleep doesn't count.
  - `train depart` keeps the Mac awake. `train next` waits, and `depart` refuses to merge, on
    battery power or with the lid closed and no display connected.
  - `train depart --train ID` checks a `revert-failed` train again; `--revert` merges its revert
    PR and `--redeploy` deploys it again.
