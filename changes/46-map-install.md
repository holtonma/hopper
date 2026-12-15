### Added

- `hopper map install [--lan] [--port N]` keeps the map running without a terminal (#46): a launchd agent on
  macOS that starts it when you log in and again when it stops. On Linux it prints a systemd user unit to
  install by hand. `--dry-run` shows the agent, and `hopper map uninstall` removes it. After an update, run
  the same install command again.
