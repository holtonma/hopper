### Changed

- `hopper wake` is part of hopper's Go program now, and needs Go (#98). Installed timers keep working
  without a new install. `hopper desk brief` reads the panes with it, so it needs Go for this machine's part.
- After a usage limit, the `resumed` event means that the session is working again. When `hopper wake run`
  has only typed `continue`, it records the new event `continued` (#98).
- `wake_pattern=` in the config is read as a Go regular expression (RE2), no longer by `grep -E` (#98).
  Backreferences, `\<` and `{,3}` don't work in it: check yours if you set one. A pattern that can't be
  read is named in the wake log.

### Fixed

- `hopper wake run` gives up on a Rex command that hangs after 30 seconds, and goes on with the other
  panes (#98).
