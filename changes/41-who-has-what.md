### Added

- Who has what, and queue changes, for `hopper map` (#41): `claimed`, `queued` and
  `started` events, never pushed to the owner's phone, and a record of each claimed item's lane.
  `hopper claim` and `hopper lane next --claim` take `--lane NAME` (default: the rex-pair lane or
  the Rex pane). `hopper map --json` lists the claimed items that are still In progress under
  `lanes`. The desk waits only for the events it pushes.
