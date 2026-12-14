### Changed

- `hopper wake` is part of hopper's Go program now, and needs Go (#98). Installed timers keep working
  without a new install.
- After a usage limit, the `resumed` event means that the session is working again. When `hopper wake run`
  has only typed `continue`, it records the new event `continued` (#98).

### Fixed

- `hopper wake list` shows the other panes when one pane's file can't be read (#98).
- `hopper wake run` gives up on a Rex command that hangs after 30 seconds, and goes on with the other
  panes (#98).
