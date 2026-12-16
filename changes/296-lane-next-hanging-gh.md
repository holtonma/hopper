### Fixed

- `hopper lane next` exits 4, not 1, when `gh` hangs and hopper stops it after 2 minutes: nothing was claimed, so
  a lane can ask again later. It also says that `gh` didn't answer, instead of only pointing at
  `gh auth status`, and the other commands say that GitHub can't be reached to read the project (#296).
