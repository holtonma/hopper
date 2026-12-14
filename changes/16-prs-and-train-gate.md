### Added

- Pull requests as hopper items (#16): `add` takes a PR, `add --dependabot` adds the open
  Dependabot PRs, `list` shows `PR` and `kind`, `claim`/`status`/`done`/`shipped` work on
  PRs without closing or reopening them, `brief` shows a PR's branches and files, and
  `worktree` checks out a PR's own head branch.
- Release trains, the safety floor (#16): `hopper train validate` (`.hopper/conductor.json`),
  `train check` (the departure gate: which PRs are ready, from rex-pair's review records,
  CI, mergeability and exclusions), `train enable|disable|stop|start` (the registry and kill
  switch), `train window`, and `train guard`, a Claude Code PreToolUse hook. See
  `docs/conductor.md`.
