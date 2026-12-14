### Added

- Release trains, from the first real runs (#29):
  - A train whose finished deploy never shows its commit fails after
    `deploy.verify.grace_minutes` (new, default 3), not the whole `deploy.timeout_minutes`.
  - A merge by hand during a train's deploy no longer makes the train fail: depart deploys
    and verifies the newer commit that contains it. `train status` and a new `merging` event
    say when not to merge by hand.
  - `train assemble` fills the train from all ready cars, leaves out (instead of bumping) a
    car that conflicts only with another car of the same train, and sends back cars that
    conflict with the default branch, even when none is ready.
  - A reverted train's issues are reopened, so lanes can take them again.
  - `train next` looks again in 3 minutes while a car's CI is running (`pending_ci`).
