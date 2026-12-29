### Changed

- `hopper train depart` runs its steps up to the merge in hopper's Go program (#345). What it does and says
  is the same, with these exceptions:
  - A git of the push check that takes more than 24 hours stops the repo's departures, with a `stopped`
    event whose reason is `push-check-slow`, since a hook may still be at work in the release folder. Once
    it has stopped, `hopper train start` lets trains depart again.
  - While depart writes the train's files, and for the whole push check and merge, the train lock also has a
    mark of the Go program's own, so a depart that is killed then is taken over only once that is done.
