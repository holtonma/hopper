### Added

- The environment a train needs, and a revert that can be pushed (#54):
  - `env` in `.hopper/conductor.json` names folders to put first on `PATH` (`path_prepend`) and
    variables (`set`). `train assemble` and `train depart` use it for the tests, the deploy,
    rollback and post-deploy commands, and git and its hooks. Names that look like secrets are
    refused, since the file is committed.
  - `train depart` checks before the merge that a revert could be committed and pushed from this
    session, hooks included. If not, nothing is merged, the train stays open, and a new
    `push-refused` event tells the owner.
