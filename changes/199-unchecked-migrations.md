### Fixed

- On Linux, `hopper train check` took a pull request's migrations for clean when its diff was over 128 KB, so a train
  could ship one with a forbidden word (#199). It now reads a diff of any size.
- A car is no longer ready when hopper couldn't read its files, check its migrations or look at its review (#199). The
  reason says which. `train assemble` and `train depart` stop when they can't read whether a train needs a review.
- `hopper train check` works with a project of more than about 2,000 items, and no command stops at a project page of
  over 128 KB (#199).
