### Fixed

- A train's number is now above every train of that day on GitHub (release branches, and release PRs
  in any state), not only those in this machine's records. So a repo's trains can move to another
  machine, where the first train failed before, or reused another train's number. When another train
  takes the number before the push, `hopper train assemble` takes the next one without running the
  tests again, and it never pushes onto a release branch that exists. When that other train is
  already done and its branch gone, assemble stops before it opens a PR. `docs/conductor.md` says
  how to move (#113).
