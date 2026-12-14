### Fixed

- The conductor stopped a repo's departures when a train's review HOLD named no car, even with one
  car on the train (#137). A finding now goes back to the car it is about: the only one, the one it
  names, or the one whose files it names. With two possible cars only one is sent back, the one that
  should change, else the later one. Departures stop only when a finding is no car's.
- A train's plan left out the old name of a renamed file, so a finding about it matched no car (#137).
  It now lists both names, also for overlaps and for the car that another one conflicts with.
  File names in the plan are JSON now, so one with a comma in it can't be read as two.
  A car waits when GitHub doesn't give the old name of a file it renamed.
- A train's messages about many files in conflict, or many reasons against a car, name the first 5 and
  how many more there are (#137). `hopper train check` still lists every reason.
