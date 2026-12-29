### Fixed

- `hopper train assemble` no longer bumps a car for failed checks of a commit its lane has already replaced: just
  before the bump it reads the PR's head again, and a car whose head moved waits for the next round. The bump
  names the commit whose checks failed (#368).
