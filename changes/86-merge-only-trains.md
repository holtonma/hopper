### Added

- Merge-only trains (#86), for a repo with nowhere to deploy yet: `"deploy": {"none": true}`. After
  the merge the train waits for the `ci.required` checks on the default branch instead of deploying.
  Green ships it; red reverts it and stops departures; checks that never ran stop departures and
  revert nothing, and the train goes on once they are green (or `train depart --train ID --revert`
  takes it out). A train or car that someone reverted by hand isn't shipped. `train check` refuses
  when a required check doesn't run on pushes to the default branch. `hopper shipped REF --commit SHA
  --merged` notes `Merged in SHA.` `hopper map --json` gains `merge_only`.
