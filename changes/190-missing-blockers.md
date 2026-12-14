### Fixed

- `hopper list`, `next`, `queue` and `brief` stop with an error when GitHub leaves out what blocks an issue (#190).
  `next` used to offer such an issue as ready, though it could be blocked.
