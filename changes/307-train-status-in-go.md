### Changed

- `hopper train status`, `report`, `budget` and `statusline` are in the Go program (#307, part of #99 and #56). **Go is
  now needed for `train status`, `report` and `budget`, and for `hopper map --json`.** What they do and print is the
  same, but they no longer need `jq`, and `train status --all` lists the repos in the same order whatever the locale.
- The status line and the plugin's summary at the start of a session never wait for a build. After an update they use
  the program that is there until another hopper command has built the new one, and show nothing without one.
- The live map builds hopper's program before it reads a snapshot, so that its limit of 60 seconds doesn't cut off a
  build (#307). Restart a map that is running to get this.

### Fixed

- `hopper train status` said nothing but errors of `jq` about all repos, and exited 0, when the state of one train was
  damaged. It names the repo and its folder, shows the others, and exits 1 (#307).
