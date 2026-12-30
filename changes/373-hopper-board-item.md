### Added

- `hopper board` opens an item: Enter on an issue or a pull request shows its text, its newest comments,
  its pull requests with their checks and review, and the lane that holds it; Esc goes back to the same
  line. `o` opens it in the browser, or shows the address to copy when there is no browser. Home's Needs
  you list can be entered, and opens in full (#373).

### Changed

- `hopper board` starts at once with the board it kept last time, says how old that is, and reads it again
  behind it; only the first run waits for GitHub. Its items now come from the board the map kept, so the
  board reads GitHub once a minute at most instead of twice (#373).
