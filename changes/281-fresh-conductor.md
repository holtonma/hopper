### Added

- A conductor starts with a fresh context after each train (#281), so its wake-ups stay small. When a train
  shipped, was abandoned or was reverted, it runs `hopper wake refresh`, and the next `hopper wake run` types
  `/clear` and starts it again. Never while a train is open or the pane is busy. In long quiet stretches it
  does the same once its context is large: 120,000 tokens, or `refresh_tokens=N` in the config. It
  needs `hopper wake install`. The new `refresh-failed` event says when a cleared conductor couldn't be started.
- `hopper train note OWNER/REPO "TEXT"` keeps a standing note for the repo's conductor that outlives its
  context (#281). Without a text it lists the notes, and `--done N` drops one.
- `hopper train status --json` has `working`: the process that works on the repo's trains now, or null (#281).
