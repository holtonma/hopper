### Fixed

- `hopper map` says whose site and which train the text under a repo's name is about (#157): `Live:
  3ea3f82 at you.github.io/hopper`, with the path, and on its own line `Last train: sent back in review,
  17:47. Nothing merged.` A train called off before its merge is grey instead of amber, and its time is
  when it was called off. The zone "On your Mac" now has the name of the machine the map runs on.
  `last_train` in `hopper map --json` and `hopper train status --json` gains `cause`. Restart a running
  `hopper map`, and reload its open tabs.
