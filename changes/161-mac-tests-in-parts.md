### Changed

- For contributors: CI runs the Mac tests in 4 parts at the same time (#161), because they took about 20
  minutes in one job. `test (macos-latest)` passes only when every part passed and together they ran every
  test once, and it lists the 10 slowest files. Locally: `make PART=2/4 test`, `RESULTS=FILE` and `scripts/test-parts`.
