### Added

- `hopper train followups OWNER/REPO [ID]` (#171): files each finding that a train's review let through as
  an issue, with the file and line, the car and the train, first in the queue. It is safe to run again, and
  the conductor runs it after every train that ships. The train's report lists the issues.
- `trains.hold_on` in `.hopper/conductor.json` (#171): `"any"` holds a train for every finding, as before.

### Changed

- A train's review now holds it only for real danger (#171): a High finding, anything about security,
  permissions, secrets, people's data, data loss or money, a finding caused by combining the cars, or one
  that could break the deploy, its checks or the revert. It lists the rest and lets the train leave. The
  rule is in the plan that `hopper train assemble` writes; `train depart` still needs the same two SHIPs.
