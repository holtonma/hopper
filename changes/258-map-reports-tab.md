### Added

- `hopper map` has a second tab, Reports: what slowed the lanes and trains down, one week or day at a time, with the
  three biggest causes beside the period before, the items and trains behind every cause, and the last 8 periods (#258).
  Each period has its own address. "Create issue" opens GitHub's new-issue page filled in with a cause's numbers, or links
  to the open issue that was made for it before. The map itself still writes nothing.
- `hopper report slow` takes `--periods N`, for a trend, and `--issues`, for the open issues made from a report. Its JSON
  also has the repos and trains behind each cause (#258).
