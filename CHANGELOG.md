# Changelog

## Unreleased

### Added

- `hopper` CLI: `init`, `doctor`, `install-skill`, `list`, `next`, `queue` (show, add,
  rm, clear), `brief`, `where`, `add`, `set`, `move`, `claim`, `status`, `done`.
- `/hopper` skill for Claude Code: backlog and queue views, picking, reprioritizing,
  working an issue (checkout check, claim, plan, rex-pair review ID), parking an issue
  that needs a human, and chaining to the next one.
- `install.sh`, bats test suite with a mock `gh`, CI on macOS (bash 3.2) and Ubuntu.

### Not yet verified

- Against the live GitHub API: keeping existing values when adding Status/Priority
  options, and position ordering (see README, "GitHub API notes").
