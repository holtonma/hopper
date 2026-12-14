### Added

- `hopper train check` and `hopper doctor` warn when GitHub doesn't require a check that is in a repo's
  `ci.required`, by its rulesets or its classic branch protection. `train check --json` has the warning
  in `warnings`. It never stops a train (#106).

### Fixed

- `hopper train assemble`, `train depart` and `train abandon` hold a lock per repo, so two at once can't
  make two trains, share a number or deploy a train twice. The second one changes nothing and says
  which process has the train. A deploy that is still running after its hopper was killed holds the lock
  too (#106).
