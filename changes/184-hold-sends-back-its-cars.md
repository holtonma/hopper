### Changed

- A train's review HOLD sends back only the cars with a finding that holds the train (#184). Before, a car
  with only a small note went back too. The train's plan asks the reviewer to write `Holds the train: yes` or
  `Holds the train: no` under each finding, and the conductor reads it. Without it a finding holds the
  train, and a High one always does. The other cars stay In review for the next train.
- A finding about several cars goes back to the one it says should change, else to the first one it names
  (#184). When that is unclear, every car it names goes back.
