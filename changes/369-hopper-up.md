### Added

- `hopper up [--dry-run]`: after this machine restarted, it brings each recorded conductor and lane back on its
  task (#369). Rex resumes Claude Code by itself when its hook is installed (`rex skill setup`); hopper says when it
  isn't, opens again with `rex-pair open` and the saved conversation only the sessions that didn't come back, or came
  back without their rex-pair settings, and tells each resumed one that the machine restarted. It checks GitHub with a
  real call first and waits while the login is locked, never answers a trust or permission question, never touches a
  pane that runs something, and never runs a train command. Installing it at boot comes later.
  - Conductors record themselves with `hopper wake register --role conductor`, and lanes when they claim an item.

### Changed

- `hopper lane next --claim` in a rex-pair lane exits 1 when that lane already has an item In progress, so that a lane
  opened again after a restart doesn't take a second one (#369).
