### Fixed

- `hopper train bump` holds the repo's train lock too, so a bump beside a departure can't undo what the
  departure just recorded, such as its merge. While another command has the train, it changes nothing
  and says which process that is (#193).
