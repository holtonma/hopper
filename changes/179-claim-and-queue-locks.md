### Added

- `hopper claim --force` takes over an item that another lane has In progress (#179).

### Changed

- `hopper claim` refuses an item that another lane has In progress, and says which lane (#179).
- `hopper claim`, `queue add`, `queue rm`, `queue clear` and `move` need the state folder
  (`~/.local/state/hopper`) to be writable, as `hopper lane next --claim` does (#179).
- `hopper status`, `done`, `shipped` and `hold --until` take the same lock as a claim: they wait
  for a claim in the same repo to end, and need the state folder to be writable too. So does `add`, for
  each new item (#179).

### Fixed

- `hopper claim` takes the same lock as `hopper lane next --claim`, so the two can't take the same
  item at once. `hopper queue add`, `queue rm`, `queue clear` and `move` take a lock and read the
  board inside it, so two at once no longer give two items the same place (#179).
- A status change, such as a train's bump, no longer removes the record of a lane that claims the
  item at that moment, which let a second lane claim it too (#179).
- The claims of a repo named `app.lock` no longer block those of the same owner's `app`: the lanes'
  locks have a folder of their own, `~/.local/state/hopper/lane-locks` (#179).
- `hopper add` no longer lets a lane claim a new item before its first Status is written, which then
  put the claimed item back to Todo (#179).
- When a train is reverted and a car can't go back to its lane, for example because another command
  holds the lane lock, hopper no longer records it as returned. `hopper train next` asks for another
  `hopper train depart`, which sends back only the cars that are left (#179).
