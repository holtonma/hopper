### Added

- Merge rules for trains (#66): `trains.merge_rules` in `.hopper/conductor.json` lists files whose simple
  conflicts no longer send a car back. The one rule, `rails-schema`, keeps the higher version when two
  migrations both changed it in `db/schema.rb`. Any other conflict goes back to the lane as before. It
  needs `trains.review`, since the train's review is the first to read the merged file, and git 2.38 or
  newer. Off unless a repo sets it.
