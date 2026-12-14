### Added

- `hopper map` says what each car is, and shows what is moving (#111):
  - A car's tooltip opens at once, by pointer or keyboard, with the PR's title, its numbers and its state
    in words. The selected repo's card lists its travelling, ready and parked cars with their titles.
  - Only what hopper works on now moves: the track towards a train that departs, and the Platform while a
    train is assembled. Each train says its station and the time there, and `waiting` when no process
    works on it. Cars slide onto their train, and a shipped train runs to the terminus.
  - `hopper map --json` is format 2: cars have a `title`, a train's `cars` are objects instead of numbers,
    and `train.since`, `train.working`, `assembling` and `last_train.cars` are new. Restart a running
    `hopper map`, and reload its open tabs once.
  - New quiet events `busy` and `idle`: `train assemble` and `train depart` start and stop working.
