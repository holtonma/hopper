### Changed

- For contributors: each change writes its entry to its own file in `changes/`, so pull requests no
  longer conflict in `CHANGELOG.md` (#128). `make lint` checks the files and refuses entries written
  under Unreleased by hand, and `make changelog VERSION=X.Y.Z` gathers them for a release.
