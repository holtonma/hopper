### Added

- `hopper up install [--dry-run]` and `hopper up uninstall`: run `hopper up --wait` by itself once after each boot or
  login (#369). On macOS it writes a launchd agent that runs at the next login, not now; on Linux it prints a systemd
  user service to install by hand, as `hopper health install` does. It says what must be true for that to work, and
  checks each: lingering on Linux, a GitHub login that works with nobody there to sign in (not one in a locked
  keyring, nor in a variable of your shell), and Rex's hook for Claude Code. It never fixes one itself.
- `hopper up --wait` waits up to 15 minutes for Rex's server, then until it has run 2 minutes, so that Rex resumes
  Claude in its panes before `up` looks at them.
