# Changelog

## Unreleased

### Added

- `hopper` CLI: `init`, `doctor`, `install-skill`, `list`, `next`, `queue` (show, add,
  rm, clear), `brief`, `where`, `add`, `set`, `move`, `claim`, `status`, `done`.
- `/hopper` skill for Claude Code: backlog and queue views, picking, reprioritizing,
  working an issue (checkout check, claim, plan, rex-pair review ID), parking an issue
  that needs a human, and chaining to the next one.
- `install.sh`, bats test suite with a mock `gh`, CI on macOS (bash 3.2) and Ubuntu.

### Fixed

- `where` prefers a repo's main checkout over its linked worktrees (#6).

### Verified live

- Adding Status options keeps existing values; position order follows moves; the full
  CLI flow works against a real project (see README, "GitHub API notes").
