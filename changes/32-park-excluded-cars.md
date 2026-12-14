### Added

- A car that a repo's exclusions keep off every train is parked for the owner, instead of staying
  In review unnoticed (#32): `hopper train assemble` sets its item to Needs you once, with a `Train
  exclusion:` comment and a `parked` event, when no work is left for its lane. `train next` says
  `assemble` for it, and assemble's JSON gains `parked`. With no desk running, the conductor pushes it.

### Fixed

- `hopper status REF needs-you --comment` wrote no `parked` event when the comment couldn't be posted,
  so the desk never told the owner about an item that had already left the queue (#32).
