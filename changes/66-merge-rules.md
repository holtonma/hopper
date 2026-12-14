### Added

- Merge rules for trains (#66): `trains.merge_rules` in `.hopper/conductor.json` lists files whose simple
  conflicts no longer send a car back. `union` keeps the entries both sides added at the same spot of a
  changelog; `rails-schema` keeps the higher version in `db/schema.rb`. Any other conflict goes back to
  the lane as before. It needs `trains.review`, since the train's review is the first to read the merged
  lines, and git 2.38 or newer for cars GitHub says conflict. Off unless a repo sets it.
