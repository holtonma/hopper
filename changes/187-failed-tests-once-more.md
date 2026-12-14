### Added

- When a train's tests fail, the failed ones run once more, one at a time, before a car is bumped. If
  they pass, nothing is sent back, and assemble's output and the train's report name them as flaky
  (#187). The repo's test script has to support it, with `HOPPER_FAILED_TESTS` and `HOPPER_RETRY_TESTS`;
  without that, a failure bumps the last car at once, as before.

### Fixed

- hopper's own tests of a departure's timeouts no longer depend on how fast the machine is (#187).
