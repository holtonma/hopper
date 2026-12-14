### Added

- `hopper hold REF --until REF2 [REF3...]` (#74): an item that only waits for other issues is
  listed as `Waiting for #N` instead of Needs you. Lanes and `next` pass it by, and it is Todo
  again, in its old place, when the last of them ships; `shipped` and trains comment on it then.
  It is kept as GitHub's own "blocked by" links, so it works on existing boards, and a Todo item
  that already has such a link to an open issue now waits too. `hold REF --clear` ends it. `--json`
  output gains `waiting_for`, and `hopper map --json` gains `waiting` and `waiting_items`, which
  the map shows in grey.
