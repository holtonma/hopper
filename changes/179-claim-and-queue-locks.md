### Added

- `hopper claim --force` takes over an item that another lane has In progress (#179).

### Changed

- `hopper claim` refuses an item that another lane has In progress, and says which lane (#179).
- `hopper claim`, `queue add`, `queue rm`, `queue clear` and `move` need the state folder
  (`~/.local/state/hopper`) to be writable, as `hopper lane next --claim` does (#179).

### Fixed

- `hopper claim` takes the same lock as `hopper lane next --claim`, so the two can't take the same
  item at once. `hopper queue add`, `queue rm`, `queue clear` and `move` take a lock and read the
  board inside it, so two at once no longer give two items the same place (#179).
