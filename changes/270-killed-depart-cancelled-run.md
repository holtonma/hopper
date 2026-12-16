### Fixed

- When `hopper train depart` was killed while it waited for a deploy run it had cancelled, and another run of
  that workflow for the same commit had failed or been skipped earlier, the next depart noted that the run
  "ended by itself or before the cancel took effect" (#270). The train's state now keeps which runs were
  cancelled, so the report says that depart cancelled it.
