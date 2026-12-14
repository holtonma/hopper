### Added

- `hopper shipped REF [--commit SHA] [--comment TEXT]`: it's live. Done, off the queue,
  "Shipped in SHA" on the issue, issue closed. Each step is skipped when already done, so
  it is safe to run again (#10).

### Changed

- `status REF done` closes the issue as completed (`--no-close` keeps it open); moving a
  closed issue back to todo, in-progress or needs-you, or `claim`ing it, reopens it. `done
  --pr` says the issue stays open until the PR merges (#10).

### Fixed

- `done` on an unqueued item no longer renumbers the rest of the queue (#10).

### Verified live

- `status done` closes the issue as completed; `status in-progress` reopens it, and the
  board still said In progress 12 s later (this board's "Item reopened" workflow didn't
  override it); `gh issue close` on a closed issue exits 0; `shipped --commit` posts the
  SHA and closes, and a second run says "already shipped" and changes nothing (#10).
