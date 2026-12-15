### Added

- `hopper report slow [OWNER/REPO] [--days N | --from DATE] [--to DATE] [--json]` says what slows the lanes and
  trains down, by time lost, from the events log (#257): waiting for a train, stopped departures, the train's review,
  CI, deploys, rework after a bump, the owner and usage limits. It shows the three biggest causes with the items behind
  them, the period before, each week, what became of the trains, and how often cars conflict. The JSON is described in
  `docs/conductor.md`. For older events the reasons are worked out from their text, and the report says how many.
