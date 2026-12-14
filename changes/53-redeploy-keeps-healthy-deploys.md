### Fixed

- `train depart --redeploy` no longer rolls back a healthy deploy when `deploy.command` is `gh
  workflow run` with a workflow's name or ID, or with `--ref`: production changing to the train
  proves it. When production already shows the train, it refuses such a command and stops departures
  again. A redeploy script that fails is no longer taken for a success because another workflow's
  run succeeded (#53).
