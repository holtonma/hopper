### Added

- `hopper map --lan` opens the map to your phone or another laptop on the network, read-only and behind a
  private link (#40). `hopper map --link` prints the link again, and `hopper map --new-token` replaces it
  and shuts out every device that used the old one. It is plain HTTP, for a network you trust. Without
  `--lan`, the map is on this machine only, as before.
