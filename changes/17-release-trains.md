### Added

- Release trains, departures (#17): `hopper train assemble` (a tested release branch of the
  ready cars, as a PR, with a plan for rex-pair to review the train), `train depart` (gate,
  review, CI, merge, deploy, verify; on a failed check it rolls back, reverts, stops
  departures and sends the cars back), `train next` (what the conductor should do now),
  `train status|report|abandon|bump|budget`, and `hopper events` (the log the conductor and
  desk push to the owner's phone). Settings gain `deploy.on_merge`, `deploy.rollback` (with
  `{sha}`), `deploy.timeout_minutes`, `ci.timeout_minutes`, `trains.review` and
  `trains.bump_after_failed`.
  `train assemble` also sends back to their lanes the cars whose required CI failed, so
  they don't sit In review forever.
- The hopper plugin and the conductor (#17): `/plugin marketplace add holtonma/hopper` gives
  the guard hook (it never fails open), a session-start line per enabled repo, and the
  `/hopper:conductor` skill, which runs one repo's trains unattended. `hopper train worktree`
  prints the release worktree to open it in, and `hopper train statusline` is a status line.
  `install-skill` records hopper's path in the config for the plugin.
- The owner's desk (#17): the `/hopper:desk` skill pushes hopper events to the owner's phone
  for every repo and records the owner's answers. `hopper status REF needs-you` records a
  `parked` event, `done` an `in-review` event, and `train stop` a `stopped` event; a log that
  can't be written never fails the command.
- `hopper wake` (#17): sessions stopped at a usage limit are resumed after the reset.
  `wake register` records a Rex pane, `wake run` (every 5 minutes from a launchd agent that
  `wake install` writes) notes the limit and sends `continue` once it has reset, with
  `paused` and `resumed` events for the desk.
- `hopper queue add --front REF...` puts items first in the queue (#17).

### Fixed

- `exclusions.dependabot_major: false` in `.hopper/conductor.json` was ignored, so major
  Dependabot bumps always parked (#17).
- On macOS, a deploy window's next opening could be off by up to a minute: the time was
  read with the current second filled in (#17).
