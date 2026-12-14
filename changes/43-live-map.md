### Added

- `hopper map` is live (#43): the server follows the events log and sends each new event to the open
  pages, so trains move within about a second. The page reads the rest once a minute and after
  events instead of every 5 seconds, and background tabs read nothing. Its light turns amber when
  the live stream is down.
