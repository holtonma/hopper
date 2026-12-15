### Fixed

- A repo with `deploy.rerun_failed_ci` on no longer has a good deploy reverted when the machine that
  departs has no `perl` (#230). `hopper train check`, `assemble` and `depart` now refuse before
  anything is merged and say that `perl` is missing, and `hopper doctor` warns about it. A train that
  has already merged goes on without it.
