### Added

- `ci.optional_when_skipped` in `.hopper/conductor.json` names required checks that also pass when GitHub reports them
  as skipped, so trains work with CI jobs that skip themselves when their files didn't change (#330). A listed check
  that failed, was cancelled or never started still blocks, and `hopper train check` says what to do when a workflow's
  `paths:` filter keeps it from starting. Update hopper on the machine that runs the trains before using it.
