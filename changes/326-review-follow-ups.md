### Fixed

- `hopper train check` searches an added migration for the forbidden words also when its name has a space, a quote or
  a character beyond ASCII, such as `2_café.rb`, and when an added line starts with `++ ` (#326).
- `hopper train check` names a review that was saved with `-1` after the item's first review ID, which has no suffix.
  It still doesn't count. The skill and the docs now say how the IDs are numbered (#326).
- `hopper worktree prune OWNER/REPO`, run inside a clone where git hangs, waits for it once, not twice (#326).
