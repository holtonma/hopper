# Changes since the last release

One file per change, so that no two pull requests touch the same file. Name it
`<issue or PR number>-<slug>.md`, such as `128-one-file-per-change.md`:

```markdown
### Added

- What changed, for someone who uses hopper (#128). Further lines of an entry
  are indented by two spaces.
  - So are its sub-points.
```

- The headings are `### Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`, `Security` and `Verified live`.
  A file can have more than one.
- Blank lines go only around headings: not between entries, and not at the end.
- `make lint` checks the files. `make changelog VERSION=X.Y.Z` gathers them into
  [CHANGELOG.md](../CHANGELOG.md) for a release and removes them.
