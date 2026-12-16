### Fixed

- `hopper report slow` counts the damaged lines of the events log, such as one that a full disk cut off, in `skipped`
  and in its note on what it left out (#287). It used to drop them without a word, so its hours looked complete.
