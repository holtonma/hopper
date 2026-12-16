### Fixed

- `hopper status REF needs-you --duplicate-of REF2` takes one place in the map's list of events, not two:
  the list leaves out the `duplicate` event and shows the `parked` one (#292).
