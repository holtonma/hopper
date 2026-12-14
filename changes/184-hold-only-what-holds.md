### Added

- `hopper train findings OWNER/REPO ID [--json]` (#184): what a train's reviews found, which findings hold
  the train, and the car that each of those sends back.
- `hopper train bump --finding KEY` (#184): which of those findings the car goes back for.

### Fixed

- A train's review HOLD sent back every car it had a finding about, also one with only a small note (#184).
  The reviewer now marks each finding with `Holds the train: yes` or `no`, and only cars with a finding that
  holds go back. A finding without the mark counts as holding. The other cars stay In review and go on the
  next train as they are.
- The small findings of a held train were lost with it (#184). A car that is sent back now gets its own in
  the bump's comment. Those of the other cars are kept, and filed as issues once, when the car ships.
