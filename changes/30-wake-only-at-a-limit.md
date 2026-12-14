### Fixed

- `hopper wake` no longer types `continue` into a session that only mentions a usage limit, or that
  is working (#30). It wants Claude Code's limit banner right above an empty input box, unchanged on
  two runs, so a limit is noted about 5 minutes later than before. `wake_pattern` now replaces only
  the words a banner starts with. Limit words passed over are written to the log once.
- `hopper wake run` started inside a Rex session no longer unregisters panes of other sessions, and
  a Rex error no longer unregisters a pane. `wake register` refuses a block that doesn't exist, a
  reset with a date (`resets Nov 20 at 11pm`) is read, and `hopper wake log [-n N]` shows the log (#30).
