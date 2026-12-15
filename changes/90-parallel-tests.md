### Added

- For contributors: `make test` runs the tests several at a time (#90), about a minute instead of
  eleven on 16 threads. `JOBS=N` sets how many; `JOBS=1` is one by one. It needs no new tool.
